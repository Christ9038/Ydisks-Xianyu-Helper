package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
)

// refundCardsFixture 是退款卡片判定用例的夹具：一笔由 API 卡发货的订单和可编程的退款接口。
type refundCardsFixture struct {
	// t 是当前用例。
	t *testing.T
	// store 是隔离测试库。
	store *db.Store
	// checker 是被测处理器，重启场景会替换它。
	checker *apiRefundChecker
	// client 是访问本地退款接口的客户端。
	client *http.Client
	// replies 记录回复买家的消息。
	replies *fakeRefundReplies
	// calls 统计退款接口收到的请求数。
	calls atomic.Int32
	// respond 按请求序号（从 1 开始）写出响应。
	respond func(call int32, writer http.ResponseWriter)
	// clock 是可推进的当前时间。
	clock time.Time
}

// newRefundCardsFixture 创建夹具，respond 决定退款接口每次的响应。
func newRefundCardsFixture(t *testing.T, respond func(call int32, writer http.ResponseWriter)) *refundCardsFixture {
	t.Helper()
	// f 是待返回的夹具。
	f := &refundCardsFixture{t: t, respond: respond, replies: &fakeRefundReplies{}, clock: time.Unix(1_800_000_000, 0)}
	// server 是本地退款接口。
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { f.respond(f.calls.Add(1), writer) }))
	t.Cleanup(server.Close)
	// store、cleanup 是带售出记录的测试库及关闭函数。
	store, cleanup, _ := refundFixture(t, fmt.Sprintf(`,"refund":{"enabled":true,"url":%q}`, server.URL))
	t.Cleanup(cleanup)
	f.store, f.client = store, server.Client()
	f.restart()
	return f
}

// restart 用新的处理器模拟程序重启：内存登记清空，数据库保留。
func (f *refundCardsFixture) restart() {
	f.checker = newAPIRefundChecker(f.store, f.replies, nil)
	f.checker.client = f.client
	f.checker.now = func() time.Time { return f.clock }
}

// card 构造带消息 ID 的退款卡片；createdAt 为零值时不带平台创建时间。
func (f *refundCardsFixture) card(messageID string, createdAt time.Time) automation.Task {
	// task 是归属测试订单的退款事件。
	task := refundTask()
	// envelope 是平台消息主体。
	envelope := map[string]any{"3": messageID}
	if !createdAt.IsZero() {
		envelope["5"] = json.Number(fmt.Sprint(createdAt.UnixMilli()))
	}
	task.Raw = map[string]any{"1": envelope}
	return task
}

// handle 投递一张卡片并断言累计回调次数。
func (f *refundCardsFixture) handle(step string, task automation.Task, want int32) {
	f.t.Helper()
	f.checker.Handle(context.Background(), task)
	if // got 是累计回调次数。
	got := f.calls.Load(); got != want {
		f.t.Fatalf("%s：回调次数=%d want %d", step, got, want)
	}
}

// record 返回订单唯一的回调记录。
func (f *refundCardsFixture) record() db.APIRefundCheck {
	f.t.Helper()
	// admin 是读取记录所需的用户。
	admin, _ := f.store.Users.GetByUsername(context.Background(), "admin")
	// checks、err 是回调记录及读取错误。
	checks, err := f.store.RefundChecks.ListByOrders(context.Background(), admin.ID, []string{"order-r1"})
	if err != nil || len(checks) != 1 {
		f.t.Fatalf("应有一条回调记录: %+v err=%v", checks, err)
	}
	return checks[0]
}

// answer 写出退款接口的明确结论。
func answer(writer http.ResponseWriter, refundable bool, message string) {
	_ = json.NewEncoder(writer).Encode(map[string]any{"refundable": refundable, "message": message})
}

// TestRefundCardsMergedCardRetriesFailure 验证并入失败申请的新消息会重试，而不是被永久忽略。
func TestRefundCardsMergedCardRetriesFailure(t *testing.T) {
	// f 是前两次故障、之后可退的夹具。
	f := newRefundCardsFixture(t, func(call int32, writer http.ResponseWriter) {
		if call <= 2 {
			writer.WriteHeader(http.StatusBadGateway)
			return
		}
		answer(writer, true, "可以退款")
	})
	f.handle("首次失败", f.card("m1", time.Time{}), 1)
	f.clock = f.clock.Add(10 * time.Second)
	f.handle("窗口内的另一条消息重试", f.card("m2", time.Time{}), 2)
	f.clock = f.clock.Add(time.Minute)
	f.handle("重推该消息继续重试", f.card("m2", time.Time{}), 3)
	f.handle("得出结论后不再回调", f.card("m2", time.Time{}), 3)
	if len(f.replies.sent) != 1 || f.record().Status != db.RefundCheckRefundable {
		t.Fatalf("应只回复一次并保存结论: %+v %+v", f.replies.sent, f.record())
	}
}

// TestRefundCardsReapplyAfterCrash 验证程序在回调中途退出后，买家的新申请不必等待遗留记录过期。
func TestRefundCardsReapplyAfterCrash(t *testing.T) {
	// f 是始终可退的夹具。
	f := newRefundCardsFixture(t, func(_ int32, writer http.ResponseWriter) { answer(writer, true, "可以退款") })
	f.handle("首次申请", f.card("m1", time.Time{}), 1)
	// err 是把记录改回中断遗留状态的错误。
	if _, err := f.store.DB.Exec(`UPDATE api_refund_checks SET status='pending', message='', message_status=''`); err != nil {
		t.Fatal(err)
	}
	f.restart()
	f.clock = f.clock.Add(2 * time.Minute)
	f.handle("重启后重新申请", f.card("m2", f.clock), 2)
	if // record 是最新回调记录。
	record := f.record(); record.EventKey != "m2" || record.Status != db.RefundCheckRefundable {
		t.Fatalf("应保存新申请的结论: %+v", record)
	}
}

// TestRefundCardsRestartKeepsNewestRequest 验证重启后重推的旧卡片不会顶替最新申请；没有创建时间时最新卡片仍可重新处理。
func TestRefundCardsRestartKeepsNewestRequest(t *testing.T) {
	// f 是第三次回调故障、其余可退的夹具。
	f := newRefundCardsFixture(t, func(call int32, writer http.ResponseWriter) {
		if call == 3 {
			writer.WriteHeader(http.StatusBadGateway)
			return
		}
		answer(writer, call != 1, "结论")
	})
	// created 是第一张卡片的平台创建时间。
	created := f.clock
	f.handle("首次申请", f.card("m1", created), 1)
	f.clock = f.clock.Add(2 * time.Minute)
	f.handle("重新申请", f.card("m2", f.clock), 2)
	f.restart()
	f.clock = f.clock.Add(5 * time.Minute)
	f.handle("重启后重推旧卡片", f.card("m1", created), 2)
	if // record 是最新回调记录。
	record := f.record(); record.EventKey != "m2" || record.Status != db.RefundCheckRefundable {
		t.Fatalf("旧卡片不得改变最新结论: %+v", record)
	}
	f.restart()
	f.handle("没有创建时间的旧卡片只能重新回调", f.card("m1", time.Time{}), 3)
	f.clock = f.clock.Add(time.Minute)
	f.handle("最新卡片不被旧卡片挡住", f.card("m2", time.Time{}), 4)
	if // record 是最新回调记录。
	record := f.record(); record.EventKey != "m2" || record.Status != db.RefundCheckRefundable {
		t.Fatalf("应恢复最新申请的结论: %+v", record)
	}
}

// TestRefundCardsWithoutMessageID 验证先到的消息没有 ID 时，同一次申请的卡片及其重推不会再次回调和回复。
func TestRefundCardsWithoutMessageID(t *testing.T) {
	// f 是始终不可退的夹具。
	f := newRefundCardsFixture(t, func(_ int32, writer http.ResponseWriter) { answer(writer, false, "请先解绑") })
	f.handle("没有 ID 的通知", f.card("", time.Time{}), 1)
	f.clock = f.clock.Add(2 * time.Second)
	f.handle("同一次申请的卡片", f.card("m1", time.Time{}), 1)
	f.clock = f.clock.Add(time.Minute)
	f.handle("重推该卡片", f.card("m1", time.Time{}), 1)
	f.handle("重新申请", f.card("m2", time.Time{}), 2)
	f.handle("没有 ID 的通知重推", f.card("", time.Time{}), 2)
	f.handle("旧申请的卡片重推", f.card("m1", time.Time{}), 2)
}

// TestRefundCardsSlowCallMergesDuplicate 验证重复消息在慢回调期间等待，并按到达时间并入，不因回调耗时变成新申请。
func TestRefundCardsSlowCallMergesDuplicate(t *testing.T) {
	// entered、proceed 分别通知首次回调已开始、允许其返回。
	entered, proceed := make(chan struct{}), make(chan struct{})
	// f 是首次回调阻塞的夹具。
	f := newRefundCardsFixture(t, func(call int32, writer http.ResponseWriter) {
		if call == 1 {
			close(entered)
			<-proceed
		}
		answer(writer, false, "请先解绑")
	})
	// offset 是相对起始时间的秒数，供并发协程安全推进时钟。
	var offset atomic.Int64
	// start 是固定的起始时间。
	start := f.clock
	// arrived 在每次读取时钟时收到信号，用于确认重复消息已取得到达时间。
	arrived := make(chan struct{}, 64)
	f.checker.now = func() time.Time {
		// current 是本次读取的时间，先取值再发信号，保证推进时钟不影响已到达的消息。
		current := start.Add(time.Duration(offset.Load()) * time.Second)
		arrived <- struct{}{}
		return current
	}
	// first、second 是预先构造的卡片。
	first, second := f.card("m1", time.Time{}), f.card("m1b", time.Time{})
	// done 收到两次处理结束信号。
	done := make(chan struct{}, 2)
	go func() { f.checker.Handle(context.Background(), first); done <- struct{}{} }()
	<-entered
	for len(arrived) > 0 {
		<-arrived
	}
	offset.Store(1)
	go func() { f.checker.Handle(context.Background(), second); done <- struct{}{} }()
	<-arrived
	offset.Store(45)
	close(proceed)
	<-done
	<-done
	if // got 是累计回调次数。
	got := f.calls.Load(); got != 1 || len(f.replies.sent) != 1 {
		t.Fatalf("重复消息不应再次回调或回复：calls=%d replies=%+v", got, f.replies.sent)
	}
}

// addSecondRefundCard 复制夹具已有的卡密组配置，并为同一订单补一条售出记录。
func addSecondRefundCard(store *db.Store) error {
	// ctx 是夹具写入使用的上下文。
	ctx := context.Background()
	// admin、err 是卡密组所有者及查询错误。
	admin, err := store.Users.GetByUsername(ctx, "admin")
	if err != nil {
		return err
	}
	// records 是订单已有的售出记录，用于找到原卡密组。
	records, err := store.Cards.ListSaleRecordsByOrder(ctx, admin.ID, "order-r1")
	if err != nil {
		return err
	}
	// card 是原卡密组的完整配置。
	card, err := store.Cards.GetForDelivery(ctx, records[0].CardID)
	if err != nil {
		return err
	}
	// cardID 是新建的第二个卡密组。
	cardID, err := store.Cards.Create(ctx, &db.CardFull{Name: "第二张 API 卡", Type: "api", APIConfig: card.APIConfig, Enabled: true, UserID: admin.ID})
	if err != nil {
		return err
	}
	_, err = store.Cards.RecordAPISale(ctx, cardID, db.CardSaleMeta{CookieID: "cid", OrderID: "order-r1", ItemID: "item-1", BuyerID: "buyer-1"}, "KEY-3", db.SaleStatusSold)
	return err
}

// TestRefundCardsDecideOncePerOrder 验证同一次重新申请会重新查询全部卡密组，不受各组上次完成时间影响。
func TestRefundCardsDecideOncePerOrder(t *testing.T) {
	// f 是夹具；首轮两组不可退且第二组耗时 45 秒，次轮全部可退。
	var f *refundCardsFixture
	f = newRefundCardsFixture(t, func(call int32, writer http.ResponseWriter) {
		if call == 2 {
			f.clock = f.clock.Add(45 * time.Second)
		}
		answer(writer, call > 2, fmt.Sprintf("结论%d", call))
	})
	// err 是复制第二个卡密组及其售出记录的错误。
	if err := addSecondRefundCard(f.store); err != nil {
		t.Fatal(err)
	}
	f.handle("首次申请查询两组", f.card("m1", time.Time{}), 2)
	f.clock = f.clock.Add(5 * time.Second)
	f.handle("重新申请再次查询两组", f.card("m2", time.Time{}), 4)
	// admin 是读取记录所需的用户。
	admin, _ := f.store.Users.GetByUsername(context.Background(), "admin")
	// checks、err 是两组的回调记录及读取错误。
	checks, err := f.store.RefundChecks.ListByOrders(context.Background(), admin.ID, []string{"order-r1"})
	if err != nil || len(checks) != 2 {
		t.Fatalf("应有两条回调记录: %+v err=%v", checks, err)
	}
	// check 是当前核对的卡密组记录。
	for _, check := range checks {
		if check.Status != db.RefundCheckRefundable || check.EventKey != "m2" {
			t.Fatalf("每组都应是新申请的结论: %+v", check)
		}
	}
}

// TestRefundCardsLimitsAndReadFailure 验证登记数量有上限、读取记录失败时不处理、创建时间解析兼容各种格式。
func TestRefundCardsLimitsAndReadFailure(t *testing.T) {
	// f 是不会用到退款接口的夹具。
	f := newRefundCardsFixture(t, func(_ int32, writer http.ResponseWriter) { answer(writer, true, "") })
	// index 是当前登记的订单序号。
	for index := range refundCardsLimit + 1 {
		f.clock = f.clock.Add(time.Second)
		f.checker.storeCards(refundNoticeKey{accountID: "cid", orderID: fmt.Sprint(index)}, refundCards{current: "m"})
	}
	if // kept 表示最早登记的订单是否仍在。
	_, kept := f.checker.cards[refundNoticeKey{accountID: "cid", orderID: "0"}]; kept || len(f.checker.cards) != refundCardsLimit {
		t.Fatalf("应淘汰最早的订单，实际 %d 笔", len(f.checker.cards))
	}
	// err 是关闭数据库错误；关闭后读取现有记录必然失败。
	if err := f.store.DB.Close(); err != nil {
		t.Fatal(err)
	}
	if // admitted 表示读取失败时是否仍处理。
	_, admitted := f.checker.admitCard(context.Background(), refundNoticeKey{accountID: "cid", orderID: "new"}, 1, "m", time.Time{}, f.clock); admitted {
		t.Fatal("读取失败时不应处理")
	}
	// want 是各种格式表示的同一时刻。
	want := time.Unix(1_800_000_000, 0)
	// value 是当前解析的创建时间原值。
	for _, value := range []any{"1800000000", json.Number("1800000000000"), float64(1_800_000_000_000), int64(1_800_000_000)} {
		if // got 是解析结果。
		got := refundCardCreatedAt(map[string]any{"1": map[string]any{"5": value}}); !got.Equal(want) {
			t.Fatalf("创建时间 %v 解析为 %v", value, got)
		}
	}
	// raw 是没有有效创建时间的消息。
	for _, raw := range []map[string]any{nil, {"1": "id"}, {"1": map[string]any{"5": "bad"}}, {"1": map[string]any{"5": "0"}}} {
		if !refundCardCreatedAt(raw).IsZero() {
			t.Fatalf("无效创建时间应返回零值: %v", raw)
		}
	}
}
