package adapter

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
)

// refundRequestFixture 是退款申请通知用例共用的隔离夹具。
type refundRequestFixture struct {
	// t 是所属测试。
	t *testing.T
	// store 是隔离测试库。
	store *db.Store
	// recorder 收集分发器发出的通知。
	recorder *recordingRefundNotifier
	// dispatcher 是被测分发器。
	dispatcher *OrderRefundDispatcher
}

// newRefundRequestFixture 创建已预置一笔已发货订单的夹具，订单归属账号 cid。
func newRefundRequestFixture(t *testing.T) *refundRequestFixture {
	t.Helper()
	// store、cleanup 提供隔离测试库与关闭函数。
	store, cleanup := newAdapterTestStore(t)
	t.Cleanup(cleanup)
	// err 是预置订单错误。
	if err := store.Orders.Upsert(context.Background(), "order-1", db.OrderUpsertOpts{CookieID: "cid", ItemID: "item-1", BuyerID: "buyer-1", Amount: "9.90", OrderStatus: "shipped"}); err != nil {
		t.Fatal(err)
	}
	// recorder 使用足够大的缓冲，避免多余通知阻塞协程。
	recorder := &recordingRefundNotifier{alerts: make(chan capturedRefundAlert, 8), refunds: make(chan notify.OrderRefundNotice, 8)}
	return &refundRequestFixture{t: t, store: store, recorder: recorder, dispatcher: NewOrderRefundDispatcher(store, recorder, nil)}
}

// card 构造带平台消息 ID 的退款申请事件；messageID 为空时模拟缺少标识的卡片。
func (f *refundRequestFixture) card(accountID, orderID, itemID, messageID string) automation.Task {
	return automation.Task{Source: "ws", AccountID: accountID, TriggerType: automation.TriggerRefundRequested, OrderID: orderID, ItemID: itemID,
		BuyerID: "buyer-1", ChatID: "chat-1", Raw: map[string]any{"1": map[string]any{"3": messageID}}}
}

// expect 等待在途协程结束，断言本步骤恰好发出 want 条退款通知并返回它们。
func (f *refundRequestFixture) expect(step string, want int) []notify.OrderRefundNotice {
	f.t.Helper()
	f.dispatcher.wg.Wait()
	// notices 是本步骤收到的退款通知。
	var notices []notify.OrderRefundNotice
	for len(f.recorder.refunds) > 0 {
		notices = append(notices, <-f.recorder.refunds)
	}
	if len(notices) != want {
		f.t.Fatalf("%s：退款通知数=%d want %d：%+v", step, len(notices), want, notices)
	}
	return notices
}

// refunding 是订单同步报告的“已发货 → 退款中”迁移。
var refunding = db.OrderStatusChange{OrderID: "order-1", CookieID: "cid", OldStatus: "shipped", NewStatus: "refunding"}

// TestOrderRefundRequestNotifiesOncePerRefund 验证卡片立即提醒、重复卡片与随后同步合并、重新申请再次提醒。
func TestOrderRefundRequestNotifiesOncePerRefund(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	// notice 是首张卡片的通知。
	notice := f.expect("首张卡片", 1)[0]
	if notice.Title != "买家申请退款" || notice.AccountID != "cid" || notice.ItemID != "item-1" || notice.Amount != "9.90" || notice.ChatID != "chat-1" || notice.IdempotencyKey != "refund-request:cid:order-1:m1" {
		t.Fatalf("通知事实错误：%+v", notice)
	}
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("同一卡片重复推送", 0)
	f.dispatcher.Observe(refunding)
	f.expect("卡片之后的订单同步", 0)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m2"))
	f.expect("撤销后重新申请", 1)
	f.dispatcher.Observe(refunding)
	f.expect("重新申请后的同步", 0)
	f.dispatcher.Observe(refunding)
	f.expect("没有卡片的再次退款", 1)
}

// TestOrderRefundRequestMergeWithoutMessageID 验证无法比对消息 ID 时按时间窗合并。
func TestOrderRefundRequestMergeWithoutMessageID(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	// current 是可推进的测试时钟。
	current := time.Unix(1_800_000_000, 0)
	f.dispatcher.now = func() time.Time { return current }
	f.dispatcher.Observe(refunding)
	f.expect("同步先到", 1)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("迟到的卡片", 0)
	current = current.Add(refundNoticeMergeWindow)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("已并入的卡片再次推送", 0)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", ""))
	f.expect("时间窗外的无标识卡片", 1)
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", ""))
	f.expect("时间窗内的无标识卡片", 0)
}

// TestOrderRefundRequestRequiresSeller 验证只有能证明本账号是卖家时才提醒。
func TestOrderRefundRequestRequiresSeller(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	f.dispatcher.ObserveRequest(f.card("buyer-account", "order-1", "item-1", "m1"))
	f.expect("订单属于其他账号", 0)
	f.dispatcher.ObserveRequest(f.card("cid", "order-x", "item-x", "m2"))
	f.expect("订单与商品均不在本地", 0)
	f.dispatcher.ObserveRequest(f.card("cid", "order-x", "", "m3"))
	f.expect("缺少商品标识", 0)
	f.dispatcher.ObserveRequest(f.card("cid", "", "item-1", "m4"))
	f.expect("缺少订单号", 0)
	// err 是预置本地商品错误。
	if _, err := f.store.DB.Exec(`INSERT INTO item_info (cookie_id,item_id,item_title) VALUES ('cid','item-own','自有商品')`); err != nil {
		t.Fatal(err)
	}
	f.dispatcher.ObserveRequest(f.card("cid", "order-x", "item-own", "m5"))
	// notice 是由商品归属证明卖家身份的通知。
	if notice := f.expect("本账号商品", 1)[0]; notice.ItemTitle != "自有商品" {
		t.Fatalf("应带商品标题：%+v", notice)
	}
	// err 是关闭数据库错误；关闭后读取订单失败，不得误报。
	if err := f.store.DB.Close(); err != nil {
		t.Fatal(err)
	}
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "item-1", "m6"))
	f.expect("读取订单失败", 0)
}

// TestOrderRefundRetriesAfterEnqueueFailure 验证入队失败后同一卡片或同步仍可提醒。
func TestOrderRefundRetriesAfterEnqueueFailure(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	f.recorder.refundErr = errors.New("入队失败")
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("卡片入队失败", 1)
	f.dispatcher.Observe(refunding)
	f.expect("同步入队失败", 1)
	f.recorder.refundErr = nil
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("卡片重推", 1)
}

// TestOrderRefundCancelledSplitByPayment 验证已付款取消走退款通知，未付款取消仍走人工处理。
func TestOrderRefundCancelledSplitByPayment(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	// status 是取消前表示已付款的状态，含数字码。
	for _, status := range []string{"pending_ship", "2", "shipped", "completed", "partial_success", "partial_pending_finalize"} {
		f.dispatcher.Observe(db.OrderStatusChange{OrderID: "order-1", CookieID: "cid", OldStatus: status, NewStatus: "cancelled"})
		// notice 是当前状态的取消通知。
		if notice := f.expect(status, 1)[0]; notice.Title != "已付款订单取消" || notice.IdempotencyKey != "refund:order-1:cancelled" {
			t.Fatalf("取消通知错误：%+v", notice)
		}
	}
	f.dispatcher.Observe(db.OrderStatusChange{OrderID: "order-1", CookieID: "cid", OldStatus: "processing", NewStatus: "cancelled"})
	f.expect("未付款取消", 0)
	if len(f.recorder.alerts) != 1 {
		t.Fatalf("未付款取消应发送一条人工处理通知，实际 %d", len(f.recorder.alerts))
	}
	// alert 是未付款取消的人工处理通知。
	if alert := <-f.recorder.alerts; !strings.Contains(alert.reason, "已取消") || !strings.Contains(alert.reason, "¥9.90") {
		t.Fatalf("人工处理正文错误：%+v", alert)
	}
}

// TestOrderRefundRequestLifecycleAndLimit 验证关闭后丢弃事件、空分发器安全，以及登记表有上限。
func TestOrderRefundRequestLifecycleAndLimit(t *testing.T) {
	// missing 是未注入的分发器，调用应为空操作。
	var missing *OrderRefundDispatcher
	missing.ObserveRequest(automation.Task{AccountID: "cid", OrderID: "order-1"})
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	// current 是逐条推进的测试时钟。
	current := time.Unix(1_800_000_000, 0)
	f.dispatcher.now = func() time.Time { current = current.Add(time.Second); return current }
	// index 是写入登记的序号。
	for index := range refundNoticeLimit + 1 {
		f.dispatcher.claimRequest("cid", fmt.Sprint(index), "m", false)
	}
	if len(f.dispatcher.notices) != refundNoticeLimit {
		t.Fatalf("登记数=%d", len(f.dispatcher.notices))
	}
	// kept 表示最早的登记是否仍在。
	if _, kept := f.dispatcher.notices[refundNoticeKey{accountID: "cid", orderID: "0"}]; kept {
		t.Fatal("应淘汰最早的登记")
	}
	// err 是关闭等待错误。
	if err := f.dispatcher.WaitContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
	f.expect("关闭后", 0)
}

// TestHandleSystemEventDeliversRefundNotification 验证退款卡片经真实通知器与 outbox 送达只订阅退款通知的本地 Webhook。
func TestHandleSystemEventDeliversRefundNotification(t *testing.T) {
	// f 提供测试库；本用例改用真实通知器。
	f := newRefundRequestFixture(t)
	// bodies 接收 Webhook 请求正文。
	bodies := make(chan string, 4)
	// server 是本地 Webhook 接收端。
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
		// body 是请求正文；读取失败时为空，由后续断言发现。
		body, _ := io.ReadAll(request.Body)
		bodies <- string(body)
	}))
	defer server.Close()
	// ctx 限制整个用例的投递时间。
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// result、err 是创建渠道的写入结果与错误。
	result, err := f.store.DB.ExecContext(ctx, `INSERT INTO notification_channels (user_id,name,type,config,event_types,enabled) SELECT user_id,'退款','webhook',?,'["order_refund"]',1 FROM cookies WHERE id='cid'`, fmt.Sprintf(`{"webhook_url":%q}`, server.URL))
	if err != nil {
		t.Fatal(err)
	}
	// channelID 是新建渠道主键；SQLite 总能返回该值。
	channelID, _ := result.LastInsertId()
	// err 是账号绑定渠道错误。
	if _, err := f.store.DB.ExecContext(ctx, `INSERT INTO message_notifications (cookie_id,channel_id,enabled) VALUES ('cid',?,1)`, channelID); err != nil {
		t.Fatal(err)
	}
	// notifier 是启动了 outbox worker 的真实通知器。
	notifier := notify.New("", f.store, nil)
	notifier.Start(ctx)
	// adapter 只装配退款通知分发器。
	adapter := New(f.store, nil, nil)
	adapter.orderRefunds = NewOrderRefundDispatcher(f.store, notifier, nil)
	// err 是系统事件处理错误。
	if err := adapter.HandleSystemEvent(ctx, f.card("cid", "order-1", "", "m1")); err != nil {
		t.Fatal(err)
	}
	select {
	// body 是送达的通知报文。
	case body := <-bodies:
		// want 是报文必须包含的片段。
		for _, want := range []string{"【退款通知】 买家申请退款", "order-1", "¥9.90", "buyer-1"} {
			if !strings.Contains(body, want) {
				t.Fatalf("通知缺少 %q：%s", want, body)
			}
		}
	case <-ctx.Done():
		t.Fatal("等待退款通知送达超时")
	}
	cancel()
	// waitCtx 限制等待 worker 退出的时间，避免关库时仍在访问。
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	// err 是等待 worker 退出的错误。
	if err := notifier.WaitContext(waitCtx); err != nil {
		t.Fatal(err)
	}
}
