package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
)

// useClock 让分发器使用固定时钟，返回推进时钟的函数。
func (f *refundRequestFixture) useClock(start time.Time) func(time.Duration) {
	// current 是当前测试时间；只在没有在途协程时推进。
	current := start
	f.dispatcher.now = func() time.Time { return current }
	return func(step time.Duration) { current = current.Add(step) }
}

// sweep 等待在途协程结束后同步执行一次补发检查。
func (f *refundRequestFixture) sweep() {
	f.dispatcher.wg.Wait()
	f.dispatcher.sweepPending(context.Background())
}

// restart 用同一数据库重建分发器，模拟程序重启后内存登记丢失。
func (f *refundRequestFixture) restart() {
	f.dispatcher.wg.Wait()
	// clock 是重启前后共用的测试时钟。
	clock := f.dispatcher.now
	f.dispatcher = NewOrderRefundDispatcher(f.store, f.recorder, nil)
	f.dispatcher.retryDelays, f.dispatcher.now = nil, clock
}

// sentCard 构造带平台发送时间的退款申请事件。
func (f *refundRequestFixture) sentCard(messageID string, sentAt time.Time) automation.Task {
	// task 是基础退款卡片。
	task := f.card("cid", "order-1", "", messageID)
	task.Raw["1"].(map[string]any)["5"] = sentAt.UnixMilli()
	return task
}

// upsertStatus 写入订单状态，变更经已注册的观察者进入分发器。
func (f *refundRequestFixture) upsertStatus(orderID, status string) {
	f.t.Helper()
	// err 是订单写入错误。
	if err := f.store.Orders.Upsert(context.Background(), orderID, db.OrderUpsertOpts{CookieID: "cid", OrderStatus: status, PlatformSnapshot: true}); err != nil {
		f.t.Fatal(err)
	}
}

// TestOrderRefundStatusKeyDiffersPerOccurrence 验证同一订单先后两次进入退款中使用不同幂等键，旧投递记录不会吞掉第二次提醒。
func TestOrderRefundStatusKeyDiffersPerOccurrence(t *testing.T) {
	// f 是用例夹具，订单写入直接驱动分发器。
	f := newRefundRequestFixture(t)
	f.store.Orders.SetStatusObserver(f.dispatcher.Observe)
	f.upsertStatus("order-1", "refunding")
	// first 是第一次退款的通知。
	first := f.expect("第一次退款", 1)[0]
	f.upsertStatus("order-1", "shipped")
	f.expect("撤销退款", 0)
	f.upsertStatus("order-1", "refunding")
	// second 是第二次退款的通知。
	second := f.expect("第二次退款", 1)[0]
	if first.IdempotencyKey == second.IdempotencyKey {
		t.Fatalf("两次退款不应共用幂等键：%s", first.IdempotencyKey)
	}
	f.upsertStatus("order-1", "cancelled")
	// notice 是退款完成的通知。
	if notice := f.expect("退款后取消", 1)[0]; notice.Title != "已付款订单取消" {
		t.Fatalf("取消通知错误：%+v", notice)
	}
}

// TestOrderRefundLateCardAfterStatusNotice 验证同步先提醒后，迟到的同一次退款卡片不重复提醒，新的申请仍提醒。
func TestOrderRefundLateCardAfterStatusNotice(t *testing.T) {
	// start 是同步提醒的时间。
	start := time.Unix(1_800_000_000, 0)
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	// advance 推进测试时钟。
	advance := f.useClock(start)
	f.dispatcher.Observe(refunding)
	f.expect("同步先到", 1)
	advance(3 * time.Hour)
	f.dispatcher.ObserveRequest(f.sentCard("m1", start.Add(-time.Minute)))
	f.expect("迟到的卡片", 0)
	f.dispatcher.ObserveRequest(f.sentCard("m2", start.Add(2*time.Hour)))
	f.expect("提醒之后的新申请", 1)

	// 卡片没有发送时间时，以订单仍在退款中判断是同一次，且只合并一张。
	f = newRefundRequestFixture(t)
	advance = f.useClock(start)
	f.upsertStatus("order-1", "refunding")
	f.dispatcher.Observe(refunding)
	f.expect("同步先到", 1)
	advance(50 * time.Minute)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("无时间的迟到卡片", 0)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m2"))
	f.expect("无时间的下一张卡片", 1)

	// 超过合并时限后无法判断新旧，按新的申请提醒。
	f = newRefundRequestFixture(t)
	advance = f.useClock(start)
	f.upsertStatus("order-1", "refunding")
	f.dispatcher.Observe(refunding)
	f.expect("同步先到", 1)
	advance(refundUntimedCardMerge)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("超过时限的无时间卡片", 1)
}

// TestOrderRefundRestartKeepsRegistry 验证重启后重推的旧卡片不误报、不吞掉以后的退款，且重启前后的两次报告仍合并。
func TestOrderRefundRestartKeepsRegistry(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	// advance 推进测试时钟。
	advance := f.useClock(time.Unix(1_800_000_000, 0))
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("首次申请", 1)
	f.restart()
	f.dispatcher.Observe(refunding)
	f.expect("重启后的同步", 0)
	advance(48 * time.Hour)
	f.restart()
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("重启后重推旧卡片", 0)
	f.dispatcher.Observe(refunding)
	f.expect("旧卡片之后的真实退款", 1)

	// 入队失败的卡片没有登记，重启后重推仍要补发。
	f.recorder.refundErr = errors.New("入队失败")
	advance(time.Hour)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m2"))
	f.expect("入队失败", 1)
	f.recorder.refundErr = nil
	f.restart()
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m2"))
	f.expect("重启后补发", 1)
}

// TestOrderRefundPendingRequestNotifiedAfterImport 验证暂时无法确认的卡片在订单同步后补发一次，退款已完成时同样补发，没有卡片的历史退款不提醒。
func TestOrderRefundPendingRequestNotifiedAfterImport(t *testing.T) {
	// f 是用例夹具，订单写入直接驱动分发器。
	f := newRefundRequestFixture(t)
	// logs 收集日志，用于确认写明了未提醒的原因。
	var logs bytes.Buffer
	f.dispatcher.logger = slog.New(slog.NewTextHandler(&logs, nil))
	f.dispatcher.ObserveRequest(f.card("cid", "order-new", "item-new", "m1"))
	f.dispatcher.ObserveRequest(f.card("cid", "order-new", "item-new", "m1"))
	f.expect("无法确认的卡片", 0)
	if !strings.Contains(logs.String(), "订单和商品均未同步到本地") {
		t.Fatalf("应记录未提醒的原因：%s", logs.String())
	}
	f.restart()
	f.store.Orders.SetStatusObserver(f.dispatcher.Observe)
	f.sweep()
	f.expect("订单仍未同步", 0)
	f.upsertStatus("order-new", "refunding")
	f.upsertStatus("order-history", "refunding")
	f.sweep()
	// notice 是补发的通知。
	if notice := f.expect("订单首次同步", 1)[0]; notice.OrderID != "order-new" || notice.Title != "订单退款中" {
		t.Fatalf("补发通知错误：%+v", notice)
	}
	f.dispatcher.ObserveRequest(f.card("cid", "order-new", "item-new", "m1"))
	f.expect("补发后重推卡片", 0)
	f.sweep()
	f.expect("补发只发一次", 0)
	f.dispatcher.now = func() time.Time { return time.Now().Add(48 * time.Hour) }
	f.restart()
	f.dispatcher.ObserveRequest(f.card("cid", "order-new", "item-new", "m1"))
	f.expect("两天后重推已补发的卡片", 0)

	f.dispatcher.ObserveRequest(f.card("cid", "order-done", "", "d1"))
	f.expect("无法确认的第二张卡片", 0)
	f.upsertStatus("order-done", "cancelled")
	f.sweep()
	// notice 是同步前已完成退款的补发通知。
	if notice := f.expect("同步时已取消", 1)[0]; notice.Title != "已付款订单取消" {
		t.Fatalf("补发通知错误：%+v", notice)
	}
}

// TestOrderRefundSurvivesDatabaseErrors 验证读取订单临时失败会重试，持续失败时写明卖家身份的卡片仍提醒。
func TestOrderRefundSurvivesDatabaseErrors(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	// rename 临时改名订单表，制造并恢复读取错误。
	rename := func(from, to string) {
		// err 是改名错误。
		if _, err := f.store.DB.Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
			t.Error(err)
		}
	}
	rename("orders", "orders_offline")
	// task 是写明卖家身份的卡片。
	task := f.card("cid", "order-1", "item-1", "m1")
	task.OrderRole = automation.OrderRoleSeller
	f.dispatcher.ObserveRequest(task)
	// notice 是只用卡片内容发出的通知。
	if notice := f.expect("持续失败的卖家卡片", 1)[0]; notice.ItemID != "item-1" {
		t.Fatalf("应使用卡片内容：%+v", notice)
	}
	f.dispatcher.retryDelays = []time.Duration{400 * time.Millisecond, 2 * time.Second}
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m9"))
	time.Sleep(100 * time.Millisecond)
	rename("orders_offline", "orders")
	f.dispatcher.wg.Wait()
	// state 证明重试读到了订单：卡片被并入 10 分钟内的上次提醒，而不是登记为无法确认。
	state := f.dispatcher.loadNotice(context.Background(), refundNoticeKey{accountID: "cid", orderID: "order-1"})
	if len(state.messageIDs) != 2 || !state.pendingAt.IsZero() {
		t.Fatalf("重试后应读到订单：%+v", state)
	}
	f.expect("恢复后的同一次申请", 0)
}

// renameTable 临时改名数据表，用于制造并恢复读写错误。
func (f *refundRequestFixture) renameTable(from, to string) {
	f.t.Helper()
	// err 是改名错误。
	if _, err := f.store.DB.Exec("ALTER TABLE " + from + " RENAME TO " + to); err != nil {
		f.t.Fatal(err)
	}
}

// TestOrderRefundRegistryReadFailure 验证登记读不出时待补发的提醒不丢失，恢复后也不覆盖已保存的消息 ID。
func TestOrderRefundRegistryReadFailure(t *testing.T) {
	// f 是用例夹具，订单写入直接驱动分发器。
	f := newRefundRequestFixture(t)
	// advance 推进测试时钟。
	advance := f.useClock(time.Unix(1_800_000_000, 0))
	f.dispatcher.ObserveRequest(f.card("cid", "order-new", "", "p1"))
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("一张待确认、一张已提醒", 1)
	f.restart()
	f.store.Orders.SetStatusObserver(f.dispatcher.Observe)
	advance(time.Hour)
	f.renameTable("order_refund_notices", "notices_offline")
	f.upsertStatus("order-new", "refunding")
	f.sweep()
	f.expect("登记读不出时不猜测", 0)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m2"))
	f.expect("登记读不出时的新申请", 1)
	f.renameTable("notices_offline", "order_refund_notices")
	f.sweep()
	f.expect("登记恢复后补发", 1)
	advance(time.Hour)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("恢复后重推最早的卡片", 0)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m3"))
	f.expect("恢复后的新申请", 1)
	// stored、err 是合并后写回数据库的登记与读取错误。
	stored, err := f.store.RefundNotices.Get(context.Background(), "cid", "order-1")
	if err != nil || strings.Join(stored.MessageKeys, ",") != "m1,m2,m3" {
		t.Fatalf("登记应保留全部消息 ID：%+v err=%v", stored, err)
	}

	// 上下文已取消时读取失败，写回仍须先合并已保存的内容。
	f.restart()
	// ctx、cancel 是已取消的上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.dispatcher.recordNotice(ctx, refundNoticeKey{accountID: "cid", orderID: "order-1"}, "m4", time.Time{}, 0)
	stored, err = f.store.RefundNotices.Get(context.Background(), "cid", "order-1")
	if err != nil || strings.Join(stored.MessageKeys, ",") != "m1,m2,m3,m4" {
		t.Fatalf("取消后写回应保留全部消息 ID：%+v err=%v", stored, err)
	}
}

// TestOrderRefundEnqueueFailureRecoveredBySweep 验证卡片或状态变化的通知入队失败后，不依赖重推或再次同步也会补发一次。
func TestOrderRefundEnqueueFailureRecoveredBySweep(t *testing.T) {
	// f 是用例夹具，订单写入直接驱动分发器。
	f := newRefundRequestFixture(t)
	f.store.Orders.SetStatusObserver(f.dispatcher.Observe)
	f.recorder.refundErr = errors.New("入队失败")
	// task 是写明卖家身份的未同步订单卡片。
	task := f.card("cid", "order-new", "", "m1")
	task.OrderRole = automation.OrderRoleSeller
	f.dispatcher.ObserveRequest(task)
	f.expect("入队失败", 1)
	f.recorder.refundErr = nil
	f.upsertStatus("order-new", "refunding")
	f.sweep()
	f.expect("未同步订单的补发", 1)

	// 订单状态已写入后入队失败，后续同步不再触发。
	f.recorder.refundErr = errors.New("入队失败")
	f.upsertStatus("order-1", "refunding")
	f.expect("状态变化入队失败", 1)
	f.sweep()
	f.expect("补发仍失败", 1)
	f.recorder.refundErr = nil
	f.sweep()
	f.expect("状态变化的补发", 1)
	f.sweep()
	f.expect("已补发", 0)
}

// TestOrderRefundPendingSurvivesSaveFailure 验证待补发登记写库失败时仍留在内存，数据库恢复后补发。
func TestOrderRefundPendingSurvivesSaveFailure(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	f.renameTable("order_refund_notices", "notices_offline")
	f.dispatcher.ObserveRequest(f.card("cid", "order-new", "", "m1"))
	f.sweep()
	f.expect("登记表不可用", 0)
	f.renameTable("notices_offline", "order_refund_notices")
	f.upsertStatus("order-new", "refunding")
	f.sweep()
	f.expect("恢复后补发", 1)
}

// TestOrderRefundSweepLoopLifecycle 验证启动后自动补发，重复启动与关闭都能结束检查协程。
func TestOrderRefundSweepLoopLifecycle(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	f.dispatcher.ObserveRequest(f.card("cid", "order-new", "", "m1"))
	f.expect("无法确认的卡片", 0)
	f.upsertStatus("order-new", "refunding")
	// 第二次启动替换第一次的协程。
	for range 2 {
		// err 是启动错误。
		if err := f.dispatcher.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-f.recorder.refunds:
	case <-time.After(5 * time.Second):
		t.Fatal("启动后应立即补发")
	}
	// ctx、cancel 限制等待协程结束的时间。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// err 是等待协程结束的错误。
	if err := f.dispatcher.WaitContext(ctx); err != nil {
		t.Fatal(err)
	}
	// err 是关闭后再次启动的错误，此时不应再起协程。
	if err := f.dispatcher.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.expect("关闭后", 0)
}

// TestOrderRefundClockSkewDoesNotSwallowNewRequest 验证本机时钟偏快时，按平台时间比较的两次申请仍各自提醒。
func TestOrderRefundClockSkewDoesNotSwallowNewRequest(t *testing.T) {
	// platform 是平台时间；本机时钟快 30 分钟。
	platform := time.Unix(1_800_000_000, 0)
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	// advance 推进测试时钟。
	advance := f.useClock(platform.Add(30 * time.Minute))
	f.dispatcher.ObserveRequest(f.sentCard("m1", platform))
	f.expect("首次申请", 1)
	advance(5 * time.Minute)
	f.dispatcher.ObserveRequest(f.sentCard("m1b", platform.Add(5*time.Minute)))
	f.expect("同一次申请的另一条消息", 0)
	advance(20 * time.Minute)
	f.dispatcher.ObserveRequest(f.sentCard("m2", platform.Add(25*time.Minute)))
	f.expect("25 分钟后重新申请", 1)
}

// TestOrderRefundOrderReadFailureMergesLaterSync 验证读取订单失败时发出的卡片提醒，仍与较晚的订单同步合并。
func TestOrderRefundOrderReadFailureMergesLaterSync(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	// advance 推进测试时钟。
	advance := f.useClock(time.Unix(1_800_000_000, 0))
	// task 是写明卖家身份的卡片。
	task := f.card("cid", "order-1", "", "m1")
	task.OrderRole = automation.OrderRoleSeller
	f.renameTable("orders", "orders_offline")
	f.dispatcher.ObserveRequest(task)
	f.expect("读不出订单的卖家卡片", 1)
	f.renameTable("orders_offline", "orders")
	advance(30 * time.Minute)
	f.dispatcher.Observe(refunding)
	f.expect("半小时后的同步", 0)
}

// flakyRefundNotifier 在前 failures 次入队时返回失败，其余交给记录器。
type flakyRefundNotifier struct {
	*recordingRefundNotifier
	// failures 是剩余的失败次数；分发器逐个处理同一订单，不会并发访问。
	failures int
}

// NotifyOrderRefund 模拟临时入队失败。
func (n *flakyRefundNotifier) NotifyOrderRefund(ctx context.Context, notice notify.OrderRefundNotice) error {
	if n.failures > 0 {
		n.failures--
		return errors.New("入队失败")
	}
	return n.recordingRefundNotifier.NotifyOrderRefund(ctx, notice)
}

// TestOrderRefundRetriesEnqueueAndRegistryErrors 验证临时入队失败会重试，登记表不可用时仍提醒，取消后停止重试。
func TestOrderRefundRetriesEnqueueAndRegistryErrors(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	f.dispatcher.notifier = &flakyRefundNotifier{recordingRefundNotifier: f.recorder, failures: 1}
	f.dispatcher.retryDelays = []time.Duration{time.Millisecond}
	// err 是删除登记表的错误。
	if _, err := f.store.DB.Exec("DROP TABLE order_refund_notices"); err != nil {
		t.Fatal(err)
	}
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("临时入队失败", 1)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("登记只在内存时的重推", 0)

	// ctx、cancel 是已取消的上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.dispatcher.retryDelays = []time.Duration{time.Hour}
	// calls 是执行次数。
	calls := 0
	// err 是取消后返回的最近一次错误。
	if err := f.dispatcher.retry(ctx, func() error { calls++; return errors.New("失败") }); err == nil || calls != 1 {
		t.Fatalf("取消后应停止重试：err=%v calls=%d", err, calls)
	}
}

// TestRefundEventTime 验证各种格式的卡片发送时间及缺失、无效值。
func TestRefundEventTime(t *testing.T) {
	// want 是期望的发送时间。
	want := time.UnixMilli(1_800_000_000_000)
	// value 是平台可能下发的时间格式。
	for _, value := range []any{"1800000000000", json.Number("1800000000000"), float64(1_800_000_000_000), int64(1_800_000_000)} {
		// got 是解析结果。
		if got := refundEventTime(map[string]any{"1": map[string]any{"5": value}}); !got.Equal(want) {
			t.Errorf("%T：got %v", value, got)
		}
	}
	// raw 是没有可用时间的帧。
	for _, raw := range []map[string]any{nil, {"1": "card"}, {"1": map[string]any{"5": "bad"}}, {"1": map[string]any{"5": int64(-1)}}} {
		// got 是解析结果。
		if got := refundEventTime(raw); !got.IsZero() {
			t.Errorf("%v：应为零值，got %v", raw, got)
		}
	}
}
