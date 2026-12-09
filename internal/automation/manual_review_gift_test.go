package automation

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"xianyu-go/internal/db"
)

// reviewGiftFixture 保存人工补发评价赠品测试共用的存储、发送器和自动化中心。
type reviewGiftFixture struct {
	// store 是带 admin 用户和 cid 账号的 SQLite 存储。
	store *db.Store
	// sender 记录发给买家的赠品消息，用于断言外部动作次数。
	sender *testSender
	// center 是被测自动化中心。
	center *Center
	// adminID 是规则所属用户。
	adminID int64
}

// newReviewGiftFixture 创建评价赠品测试夹具；withRule 为真时为 cid 账号创建一条发送 gift 文本的账号级评价规则。
func newReviewGiftFixture(t *testing.T, withRule bool) reviewGiftFixture {
	t.Helper()
	// store、cleanup 是测试数据库及关闭函数。
	store, cleanup := newAutomationTestStore(t)
	t.Cleanup(cleanup)
	// ctx 是夹具初始化使用的上下文。
	ctx := context.Background()
	// admin、adminErr 是规则所属管理员及读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	if withRule {
		// ruleErr 是创建评价赠品规则的错误。
		if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
			UserID: admin.ID, CookieID: "cid", Name: "review-gift", TriggerType: TriggerBuyerReviewed, Enabled: true,
			Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "gift", Enabled: true}},
		}); ruleErr != nil {
			t.Fatal(ruleErr)
		}
	}
	// sender 记录赠品发送。
	sender := &testSender{}
	return reviewGiftFixture{store: store, sender: sender, center: New(store, testSenderProvider{sender: sender}, nil), adminID: admin.ID}
}

// seedOrder 写入一笔属于 cookieID 的订单并返回最新快照；status 与 systemShipped 控制补发前提。
func (f reviewGiftFixture) seedOrder(t *testing.T, orderID, cookieID, status string, systemShipped bool) *db.Order {
	t.Helper()
	// ctx 是订单写入上下文。
	ctx := context.Background()
	// upsertErr 是订单事实写入错误。
	if upsertErr := f.store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{
		CookieID: cookieID, ItemID: "item-1", BuyerID: "buyer-1", ChatID: "chat-1", OrderStatus: status, SystemShipped: &systemShipped,
	}); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// order、getErr 是写入后的订单快照及读取错误。
	order, getErr := f.store.Orders.Get(ctx, orderID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	return order
}

// reviewedAt 读取订单的买家评价时间。
func (f reviewGiftFixture) reviewedAt(t *testing.T, orderID string) string {
	t.Helper()
	// value 是 buyer_reviewed_at 的文本值，未写入时为空。
	var value string
	// queryErr 是读取错误。
	if queryErr := f.store.DB.QueryRowContext(context.Background(), `SELECT COALESCE(buyer_reviewed_at,'') FROM orders WHERE order_id=?`, orderID).Scan(&value); queryErr != nil {
		t.Fatal(queryErr)
	}
	return value
}

// TestManualReviewGiftSendsOnceAndDedupesLateWebSocketEvent 验证人工补发只发送一次，之后迟到的评价卡片与重复点击都不再发送。
func TestManualReviewGiftSendsOnceAndDedupesLateWebSocketEvent(t *testing.T) {
	// fixture 是带评价规则的测试环境。
	fixture := newReviewGiftFixture(t, true)
	// ctx 是测试上下文。
	ctx := context.Background()
	// order 是已完成的订单。
	order := fixture.seedOrder(t, "order-gift", "cid", "completed", true)
	// result、err 是首次补发结果。
	result, err := fixture.center.ManualReviewGift(ctx, order)
	if err != nil || result.Started != 1 || result.Queued {
		t.Fatalf("首次补发应执行一个规则，result=%+v err=%v", result, err)
	}
	if len(fixture.sender.texts) != 1 || fixture.sender.texts[0] != "gift" {
		t.Fatalf("赠品应发送一次，got %v", fixture.sender.texts)
	}
	if fixture.reviewedAt(t, order.OrderID) == "" {
		t.Fatal("补发后应写入买家评价时间，避免继续求评价")
	}
	// triggerKey 是运行使用的幂等键，必须与评价事件一致。
	var triggerKey string
	// keyErr 是读取运行幂等键的错误。
	if keyErr := fixture.store.DB.QueryRowContext(ctx, `SELECT trigger_key FROM automation_runs WHERE order_id=?`, order.OrderID).Scan(&triggerKey); keyErr != nil {
		t.Fatal(keyErr)
	}
	if triggerKey != "buyer_reviewed:order-gift" {
		t.Fatalf("人工补发应与评价事件共用幂等键，got %q", triggerKey)
	}
	// lateErr 是迟到评价卡片的处理错误。
	if lateErr := fixture.center.HandleTask(ctx, Task{Source: "ws", OrderRole: OrderRoleSeller, AccountID: "cid", TriggerType: TriggerBuyerReviewed, OrderID: order.OrderID, ChatID: "chat-1", BuyerID: "buyer-1", ItemID: "item-1"}); lateErr != nil {
		t.Fatal(lateErr)
	}
	// _, againErr 是重复点击补发的结果。
	if _, againErr := fixture.center.ManualReviewGift(ctx, order); !errors.Is(againErr, ErrReviewGiftAlreadyHandled) {
		t.Fatalf("重复补发应提示已发送，err=%v", againErr)
	}
	if len(fixture.sender.texts) != 1 {
		t.Fatalf("迟到事件和重复补发不得再次发送，got %v", fixture.sender.texts)
	}
}

// TestManualReviewGiftRefusesAfterWebSocketEventHandled 验证评价卡片已触发赠品后，人工补发直接拒绝且不写外部动作。
func TestManualReviewGiftRefusesAfterWebSocketEventHandled(t *testing.T) {
	// fixture 是带评价规则的测试环境。
	fixture := newReviewGiftFixture(t, true)
	// ctx 是测试上下文。
	ctx := context.Background()
	// order 是已完成的订单。
	order := fixture.seedOrder(t, "order-ws-first", "cid", "completed", false)
	// wsErr 是评价卡片处理错误。
	if wsErr := fixture.center.HandleTask(ctx, Task{Source: "ws", OrderRole: OrderRoleSeller, AccountID: "cid", TriggerType: TriggerBuyerReviewed, OrderID: order.OrderID, ChatID: "chat-1", BuyerID: "buyer-1", ItemID: "item-1"}); wsErr != nil {
		t.Fatal(wsErr)
	}
	// _, err 是评价事件之后的人工补发结果。
	if _, err := fixture.center.ManualReviewGift(ctx, order); !errors.Is(err, ErrReviewGiftAlreadyHandled) {
		t.Fatalf("评价事件已处理时应拒绝补发，err=%v", err)
	}
	if len(fixture.sender.texts) != 1 {
		t.Fatalf("赠品只应由评价事件发送一次，got %v", fixture.sender.texts)
	}
}

// TestManualReviewGiftLeavesFailedRunToRecovery 验证上次确定未发送的失败运行交给恢复调度器重试，人工补发不抢先发送。
func TestManualReviewGiftLeavesFailedRunToRecovery(t *testing.T) {
	// fixture 是带评价规则的测试环境。
	fixture := newReviewGiftFixture(t, true)
	// ctx 是测试上下文。
	ctx := context.Background()
	// order 是已完成的订单。
	order := fixture.seedOrder(t, "order-retry", "cid", "completed", false)
	fixture.sender.err = fmt.Errorf("%w: websocket reconnecting", ErrMessageNotSent)
	// _, firstErr 是连接未就绪时的补发结果。
	if _, firstErr := fixture.center.ManualReviewGift(ctx, order); firstErr == nil {
		t.Fatal("连接未就绪时应返回错误")
	}
	fixture.sender.err = nil
	// _, retryErr 是失败运行仍在退避期时再次点击的结果。
	if _, retryErr := fixture.center.ManualReviewGift(ctx, order); !errors.Is(retryErr, ErrReviewGiftRetryPending) {
		t.Fatalf("失败运行应提示等待自动重试，err=%v", retryErr)
	}
	if len(fixture.sender.texts) != 0 {
		t.Fatalf("人工补发不得抢先重试，got %v", fixture.sender.texts)
	}
	// resetErr 是把重试时间提前到现在的错误。
	if _, resetErr := fixture.store.DB.ExecContext(ctx, `UPDATE automation_runs SET next_retry_at=0 WHERE order_id=?`, order.OrderID); resetErr != nil {
		t.Fatal(resetErr)
	}
	NewScheduler(fixture.center).runRecoveryTasks(ctx)
	if len(fixture.sender.texts) != 1 {
		t.Fatalf("恢复调度器应补发一次，got %v", fixture.sender.texts)
	}
	// _, doneErr 是自动重试成功后的补发结果。
	if _, doneErr := fixture.center.ManualReviewGift(ctx, order); !errors.Is(doneErr, ErrReviewGiftAlreadyHandled) {
		t.Fatalf("重试成功后应提示已发送，err=%v", doneErr)
	}
}

// TestManualReviewGiftQueuesDelayedAction 验证带延迟的赠品动作写入延迟队列并标记 Queued，而不是立即发送。
func TestManualReviewGiftQueuesDelayedAction(t *testing.T) {
	// fixture 是不带默认规则的测试环境。
	fixture := newReviewGiftFixture(t, false)
	// ctx 是测试上下文。
	ctx := context.Background()
	// ruleErr 是创建延迟赠品规则的错误。
	if _, ruleErr := fixture.store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: fixture.adminID, CookieID: "cid", Name: "delayed-gift", TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "later", DelaySeconds: 600, Enabled: true}},
	}); ruleErr != nil {
		t.Fatal(ruleErr)
	}
	// order 是已完成的订单。
	order := fixture.seedOrder(t, "order-delay", "cid", "completed", false)
	// result、err 是补发结果。
	result, err := fixture.center.ManualReviewGift(ctx, order)
	if err != nil || !result.Queued || result.Started != 1 || len(fixture.sender.texts) != 0 {
		t.Fatalf("延迟动作应入队，result=%+v err=%v texts=%v", result, err, fixture.sender.texts)
	}
}

// TestManualReviewGiftWithoutRule 验证没有评价赠品规则时返回明确错误、写入跳过审计且不写评价时间。
func TestManualReviewGiftWithoutRule(t *testing.T) {
	// fixture 是不带规则的测试环境。
	fixture := newReviewGiftFixture(t, false)
	// ctx 是测试上下文。
	ctx := context.Background()
	// order 是已完成的订单。
	order := fixture.seedOrder(t, "order-norule", "cid", "completed", false)
	// _, err 是补发结果。
	if _, err := fixture.center.ManualReviewGift(ctx, order); !errors.Is(err, ErrReviewGiftNoRule) {
		t.Fatalf("无规则应返回 ErrReviewGiftNoRule，err=%v", err)
	}
	// skipped 是该订单的跳过审计条数。
	var skipped int
	// auditErr 是读取审计的错误。
	if auditErr := fixture.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_audit_events WHERE order_id=? AND event_type='skipped' AND trigger_type=?`, order.OrderID, TriggerBuyerReviewed).Scan(&skipped); auditErr != nil {
		t.Fatal(auditErr)
	}
	if skipped != 1 {
		t.Fatalf("无规则应写入一条跳过审计，got %d", skipped)
	}
	if fixture.reviewedAt(t, order.OrderID) != "" {
		t.Fatal("没有执行任何规则时不应写入评价时间")
	}
}

// TestManualReviewGiftRejectsIneligibleOrders 逐项验证补发前提：订单状态、会话、商品、账号状态和归属。
func TestManualReviewGiftRejectsIneligibleOrders(t *testing.T) {
	// fixture 是带评价规则的测试环境。
	fixture := newReviewGiftFixture(t, true)
	// ctx 是测试上下文。
	ctx := context.Background()
	// pending 是尚未发货的订单，买家不可能已评价。
	pending := fixture.seedOrder(t, "order-pending", "cid", "pending_ship", false)
	// noChat 是缺少会话的已完成订单副本。
	noChat := *fixture.seedOrder(t, "order-nochat", "cid", "completed", false)
	noChat.ChatID = ""
	// noItem 是缺少商品的已完成订单副本。
	noItem := *fixture.seedOrder(t, "order-noitem", "cid", "completed", false)
	noItem.ItemID = ""
	// cases 列出各类不满足前提的订单。
	cases := map[string]*db.Order{"nil": nil, "pending": pending, "no-chat": &noChat, "no-item": &noItem}
	// name、order 是当前用例名称和订单。
	for name, order := range cases {
		// _, err 是补发结果。
		if _, err := fixture.center.ManualReviewGift(ctx, order); !errors.Is(err, ErrReviewGiftNotEligible) {
			t.Fatalf("%s: 应返回 ErrReviewGiftNotEligible，err=%v", name, err)
		}
	}
	// completed 是满足订单前提的订单，用于验证账号状态门禁。
	completed := fixture.seedOrder(t, "order-account", "cid", "completed", false)
	// pauseErr 是暂停账号的错误。
	if _, pauseErr := fixture.store.Cookies.SetPause(ctx, "cid", 10); pauseErr != nil {
		t.Fatal(pauseErr)
	}
	// _, pausedErr 是账号暂停时的补发结果。
	if _, pausedErr := fixture.center.ManualReviewGift(ctx, completed); !errors.Is(pausedErr, ErrReviewGiftNotEligible) {
		t.Fatalf("账号暂停时应拒绝，err=%v", pausedErr)
	}
	// resumeErr 是解除暂停的错误。
	if _, resumeErr := fixture.store.DB.ExecContext(ctx, `UPDATE cookies SET paused_until=0 WHERE id='cid'`); resumeErr != nil {
		t.Fatal(resumeErr)
	}
	// statusErr 是停用账号的错误。
	if statusErr := fixture.store.Cookies.SetStatus(ctx, "cid", false); statusErr != nil {
		t.Fatal(statusErr)
	}
	// _, disabledErr 是账号停用时的补发结果。
	if _, disabledErr := fixture.center.ManualReviewGift(ctx, completed); !errors.Is(disabledErr, ErrReviewGiftNotEligible) {
		t.Fatalf("账号停用时应拒绝，err=%v", disabledErr)
	}
	if len(fixture.sender.texts) != 0 {
		t.Fatalf("不满足前提时不得发送，got %v", fixture.sender.texts)
	}
}

// TestManualReviewGiftRejectsOrderOwnedByOtherAccount 验证传入快照与库中归属不一致时不会写入另一个账号的订单或发送赠品。
func TestManualReviewGiftRejectsOrderOwnedByOtherAccount(t *testing.T) {
	// fixture 是带评价规则的测试环境。
	fixture := newReviewGiftFixture(t, true)
	// ctx 是测试上下文。
	ctx := context.Background()
	// saveErr 是创建另一个账号的错误。
	if saveErr := fixture.store.Cookies.Save(ctx, "other", "unb=456;", fixture.adminID); saveErr != nil {
		t.Fatal(saveErr)
	}
	// stale 是读取时属于 cid、之后被改挂到 other 的订单快照。
	stale := *fixture.seedOrder(t, "order-moved", "cid", "completed", false)
	// moveErr 是改挂订单的错误。
	if _, moveErr := fixture.store.DB.ExecContext(ctx, `UPDATE orders SET cookie_id='other' WHERE order_id=?`, stale.OrderID); moveErr != nil {
		t.Fatal(moveErr)
	}
	// _, err 是使用过期快照补发的结果。
	if _, err := fixture.center.ManualReviewGift(ctx, &stale); !errors.Is(err, ErrReviewGiftNotEligible) {
		t.Fatalf("订单已归属其他账号时应拒绝，err=%v", err)
	}
	if len(fixture.sender.texts) != 0 {
		t.Fatalf("不得向其他账号订单发送赠品，got %v", fixture.sender.texts)
	}
}

// TestManualReviewGiftDoesNotReopenCanceledRun 验证已取消且不可重新领取的评价运行不会被人工补发重开，并返回已处理错误。
func TestManualReviewGiftDoesNotReopenCanceledRun(t *testing.T) {
	// fixture 是带评价规则的测试环境。
	fixture := newReviewGiftFixture(t, true)
	// ctx 是测试上下文。
	ctx := context.Background()
	// order 是已完成的订单。
	order := fixture.seedOrder(t, "order-canceled", "cid", "completed", false)
	fixture.sender.err = fmt.Errorf("%w: websocket reconnecting", ErrMessageNotSent)
	// _, firstErr 是制造失败运行的补发结果。
	if _, firstErr := fixture.center.ManualReviewGift(ctx, order); firstErr == nil {
		t.Fatal("连接未就绪时应返回错误")
	}
	fixture.sender.err = nil
	// cancelErr 是把运行改为人工取消的错误。
	if _, cancelErr := fixture.store.DB.ExecContext(ctx, `UPDATE automation_runs SET status='canceled',error_message='用户取消' WHERE order_id=?`, order.OrderID); cancelErr != nil {
		t.Fatal(cancelErr)
	}
	// result、err 是取消后的补发结果。
	result, err := fixture.center.ManualReviewGift(ctx, order)
	if !errors.Is(err, ErrReviewGiftAlreadyHandled) || result.Started != 0 {
		t.Fatalf("已取消运行不应被重开，result=%+v err=%v", result, err)
	}
	if len(fixture.sender.texts) != 0 {
		t.Fatalf("不得发送赠品，got %v", fixture.sender.texts)
	}
}
