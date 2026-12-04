package automation

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// fakeBuyerReviewStatusChecker 是评价赠品平台核对替身，按调用顺序返回预设结果。
type fakeBuyerReviewStatusChecker struct {
	// results 是按调用顺序消费的核对结果；耗尽后返回 unknown。
	results []struct {
		status BuyerReviewStatus
		err    error
	}
	// calls 统计平台核对调用次数。
	calls atomic.Int32
}

// CheckBuyerReviewStatus 记录一次调用并返回下一个预设结果。
func (f *fakeBuyerReviewStatusChecker) CheckBuyerReviewStatus(context.Context, string, string) (BuyerReviewStatus, error) {
	f.calls.Add(1)
	if len(f.results) == 0 {
		return BuyerReviewStatus{}, nil
	}
	// next 是本次消费的预设结果。
	next := f.results[0]
	f.results = f.results[1:]
	return next.status, next.err
}

// TestScanBuyerReviewedCatchupsRequiresLocalEvidence 验证无本地证据且未装配平台核对器时不会触发评价赠品。
func TestScanBuyerReviewedCatchupsRequiresLocalEvidence(t *testing.T) {
	// store、cleanup 是隔离的自动化测试库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 控制本测试取消边界。
	ctx := context.Background()
	// admin 是规则归属管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// ruleErr 保存创建评价赠品规则失败原因。
	if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", Name: "评价赠品", TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "赠品", Enabled: true}},
	}); ruleErr != nil {
		t.Fatalf("创建规则: %v", ruleErr)
	}
	// upsertErr 保存写入订单失败原因。
	if upsertErr := store.Orders.Upsert(ctx, "no-evidence", db.OrderUpsertOpts{
		CookieID: "cid", ItemID: "item-1", BuyerID: "buyer", ChatID: "chat-1", OrderStatus: "completed",
	}); upsertErr != nil {
		t.Fatalf("写入订单: %v", upsertErr)
	}
	// markErr 保存标记完成时间失败原因。
	if markErr := store.Automation.MarkOrderEventTime(ctx, "no-evidence", "completed_at"); markErr != nil {
		t.Fatalf("标记完成: %v", markErr)
	}
	// forceErr 保存回写完成时间失败原因。
	if _, forceErr := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`,
		time.Now().UTC().Add(-5*time.Minute).Format("2006-01-02 15:04:05"), "no-evidence"); forceErr != nil {
		t.Fatalf("回写完成时间: %v", forceErr)
	}

	// center 是挂接测试发送器的自动化中心。
	center := New(store, testSenderProvider{sender: &testSender{}}, slog.Default())
	// scheduler 是绑定测试中心的计划任务调度器。
	scheduler := NewScheduler(center)
	scheduler.scanBuyerReviewedCatchups(ctx)

	// reviewed、getErr 保存扫描后的订单及读取错误。
	reviewed, getErr := store.Orders.Get(ctx, "no-evidence")
	if getErr != nil {
		t.Fatalf("读取订单: %v", getErr)
	}
	if reviewed.BuyerReviewedAt != "" {
		t.Fatalf("无证据不应记录评价时间: %+v", reviewed)
	}
}

// TestScanBuyerReviewedCatchupsWithWSEvidence 验证诊断帧含 BUYER_RATE_SELLER 时会补触发评价赠品。
func TestScanBuyerReviewedCatchupsWithWSEvidence(t *testing.T) {
	// store、cleanup 是隔离的自动化测试库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 控制本测试取消边界。
	ctx := context.Background()
	// admin 是规则归属管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// sender 记录实际发出的赠品文案。
	sender := &testSender{}
	// ruleErr 保存创建评价赠品规则失败原因。
	if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", Name: "评价赠品", TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "赠品到了", Enabled: true}},
	}); ruleErr != nil {
		t.Fatalf("创建规则: %v", ruleErr)
	}
	// upsertErr 保存写入订单失败原因。
	if upsertErr := store.Orders.Upsert(ctx, "with-evidence", db.OrderUpsertOpts{
		CookieID: "cid", ItemID: "item-1", BuyerID: "buyer", ChatID: "chat-1", OrderStatus: "completed",
	}); upsertErr != nil {
		t.Fatalf("写入订单: %v", upsertErr)
	}
	// markErr 保存标记完成时间失败原因。
	if markErr := store.Automation.MarkOrderEventTime(ctx, "with-evidence", "completed_at"); markErr != nil {
		t.Fatalf("标记完成: %v", markErr)
	}
	// forceErr 保存回写完成时间失败原因。
	if _, forceErr := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`,
		time.Now().UTC().Add(-5*time.Minute).Format("2006-01-02 15:04:05"), "with-evidence"); forceErr != nil {
		t.Fatalf("回写完成时间: %v", forceErr)
	}
	// addErr 保存写入诊断帧失败原因。
	if addErr := store.WSMessages.Add(ctx, db.WSMessage{
		CookieID: "cid", Direction: "in", ParseStatus: "decrypted",
		ParsedJSON: `{"ext":"chat:with-evidence:10:BUYER_RATE_SELLER:26"}`,
	}); addErr != nil {
		t.Fatalf("写入诊断帧: %v", addErr)
	}

	// center 是挂接测试发送器的自动化中心。
	center := New(store, testSenderProvider{sender: sender}, slog.Default())
	// scheduler 是绑定测试中心的计划任务调度器。
	scheduler := NewScheduler(center)
	scheduler.scanBuyerReviewedCatchups(ctx)

	// reviewed、getErr 保存兜底后的订单及读取错误。
	reviewed, getErr := store.Orders.Get(ctx, "with-evidence")
	if getErr != nil {
		t.Fatalf("读取订单: %v", getErr)
	}
	if reviewed.BuyerReviewedAt == "" {
		t.Fatalf("有诊断证据应补记 buyer_reviewed_at: %+v", reviewed)
	}
	if len(sender.texts) != 1 || sender.texts[0] != "赠品到了" {
		t.Fatalf("应发送评价赠品文案, got %v", sender.texts)
	}
}

// TestScanBuyerReviewedCatchupsWithPlatformEvidence 验证无本地证据时平台确认买家已评会补触发评价赠品。
func TestScanBuyerReviewedCatchupsWithPlatformEvidence(t *testing.T) {
	// store、cleanup 是隔离的自动化测试库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 控制本测试取消边界。
	ctx := context.Background()
	// admin 是规则归属管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// sender 记录实际发出的赠品文案。
	sender := &testSender{}
	// ruleErr 保存创建评价赠品规则失败原因。
	if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", Name: "评价赠品", TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "平台赠品", Enabled: true}},
	}); ruleErr != nil {
		t.Fatalf("创建规则: %v", ruleErr)
	}
	// upsertErr 保存写入订单失败原因。
	if upsertErr := store.Orders.Upsert(ctx, "platform-evidence", db.OrderUpsertOpts{
		CookieID: "cid", ItemID: "item-1", BuyerID: "buyer", ChatID: "chat-1", OrderStatus: "completed",
	}); upsertErr != nil {
		t.Fatalf("写入订单: %v", upsertErr)
	}
	// markErr 保存标记完成时间失败原因。
	if markErr := store.Automation.MarkOrderEventTime(ctx, "platform-evidence", "completed_at"); markErr != nil {
		t.Fatalf("标记完成: %v", markErr)
	}
	// forceErr 保存回写完成时间失败原因。
	if _, forceErr := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`,
		time.Now().UTC().Add(-5*time.Minute).Format("2006-01-02 15:04:05"), "platform-evidence"); forceErr != nil {
		t.Fatalf("回写完成时间: %v", forceErr)
	}
	// checker 返回平台确认买家已评。
	checker := &fakeBuyerReviewStatusChecker{results: []struct {
		status BuyerReviewStatus
		err    error
	}{{status: BuyerReviewStatus{Known: true, Rated: true}}}}
	// center 注入平台核对器。
	center := NewWithDependencies(store, testSenderProvider{sender: sender}, slog.Default(), CenterDependencies{
		BuyerReviewStatusChecker: checker,
	})
	// scheduler 是绑定测试中心的计划任务调度器。
	scheduler := NewScheduler(center)
	scheduler.scanBuyerReviewedCatchups(ctx)

	if checker.calls.Load() != 1 {
		t.Fatalf("应发起 1 次平台核对, got %d", checker.calls.Load())
	}
	// reviewed、getErr 保存兜底后的订单及读取错误。
	reviewed, getErr := store.Orders.Get(ctx, "platform-evidence")
	if getErr != nil {
		t.Fatalf("读取订单: %v", getErr)
	}
	if reviewed.BuyerReviewedAt == "" {
		t.Fatalf("平台已评应补记 buyer_reviewed_at: %+v", reviewed)
	}
	if len(sender.texts) != 1 || sender.texts[0] != "平台赠品" {
		t.Fatalf("应发送评价赠品文案, got %v", sender.texts)
	}
}

// TestScanBuyerReviewedCatchupsPlatformNotRatedSkips 验证平台明确未评时不触发赠品。
func TestScanBuyerReviewedCatchupsPlatformNotRatedSkips(t *testing.T) {
	// store、cleanup 是隔离的自动化测试库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 控制本测试取消边界。
	ctx := context.Background()
	// admin 是规则归属管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// sender 记录是否误发赠品。
	sender := &testSender{}
	// ruleErr 保存创建评价赠品规则失败原因。
	if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", Name: "评价赠品", TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "不应发送", Enabled: true}},
	}); ruleErr != nil {
		t.Fatalf("创建规则: %v", ruleErr)
	}
	// upsertErr 保存写入未评候选订单失败原因。
	if upsertErr := store.Orders.Upsert(ctx, "platform-unrated", db.OrderUpsertOpts{
		CookieID: "cid", ItemID: "item-1", BuyerID: "buyer", ChatID: "chat-1", OrderStatus: "completed",
	}); upsertErr != nil {
		t.Fatalf("写入订单: %v", upsertErr)
	}
	// markErr 保存标记完成时间失败原因。
	if markErr := store.Automation.MarkOrderEventTime(ctx, "platform-unrated", "completed_at"); markErr != nil {
		t.Fatalf("标记完成: %v", markErr)
	}
	// forceErr 保存回写完成时间失败原因。
	if _, forceErr := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`,
		time.Now().UTC().Add(-5*time.Minute).Format("2006-01-02 15:04:05"), "platform-unrated"); forceErr != nil {
		t.Fatalf("回写完成时间: %v", forceErr)
	}
	// checker 返回平台明确未评。
	checker := &fakeBuyerReviewStatusChecker{results: []struct {
		status BuyerReviewStatus
		err    error
	}{{status: BuyerReviewStatus{Known: true, Rated: false}}}}
	// center 注入平台核对器。
	center := NewWithDependencies(store, testSenderProvider{sender: sender}, slog.Default(), CenterDependencies{
		BuyerReviewStatusChecker: checker,
	})
	NewScheduler(center).scanBuyerReviewedCatchups(ctx)
	if checker.calls.Load() != 1 {
		t.Fatalf("应发起 1 次平台核对, got %d", checker.calls.Load())
	}
	// reviewed、getErr 保存扫描后的订单及读取错误。
	reviewed, getErr := store.Orders.Get(ctx, "platform-unrated")
	if getErr != nil {
		t.Fatalf("读取订单: %v", getErr)
	}
	if reviewed.BuyerReviewedAt != "" || len(sender.texts) != 0 {
		t.Fatalf("未评不应触发赠品: order=%+v texts=%v", reviewed, sender.texts)
	}
}

// TestScanBuyerReviewedCatchupsPlatformRiskAbortsBatch 验证平台核对遇风控立即终止本轮后续平台请求。
func TestScanBuyerReviewedCatchupsPlatformRiskAbortsBatch(t *testing.T) {
	// store、cleanup 是隔离的自动化测试库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 控制本测试取消边界。
	ctx := context.Background()
	// admin 是规则归属管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// ruleErr 保存创建评价赠品规则失败原因。
	if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", Name: "评价赠品", TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "赠品", Enabled: true}},
	}); ruleErr != nil {
		t.Fatalf("创建规则: %v", ruleErr)
	}
	// completedAt 是两笔候选订单共用的完成时间。
	completedAt := time.Now().UTC().Add(-5 * time.Minute).Format("2006-01-02 15:04:05")
	// orderID 遍历两笔无本地证据的候选订单。
	for _, orderID := range []string{"risk-a", "risk-b"} {
		// upsertErr 保存当前候选订单写入失败原因。
		if upsertErr := store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{
			CookieID: "cid", ItemID: "item-1", BuyerID: "buyer", ChatID: "chat-" + orderID, OrderStatus: "completed",
		}); upsertErr != nil {
			t.Fatalf("写入订单 %s: %v", orderID, upsertErr)
		}
		// markErr 保存当前订单标记完成时间失败原因。
		if markErr := store.Automation.MarkOrderEventTime(ctx, orderID, "completed_at"); markErr != nil {
			t.Fatalf("标记完成 %s: %v", orderID, markErr)
		}
		// forceErr 保存当前订单回写完成时间失败原因。
		if _, forceErr := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`, completedAt, orderID); forceErr != nil {
			t.Fatalf("回写完成时间 %s: %v", orderID, forceErr)
		}
	}
	// checker 首单返回风控，后续不应再被调用。
	checker := &fakeBuyerReviewStatusChecker{results: []struct {
		status BuyerReviewStatus
		err    error
	}{{err: errors.New("命中 captcha 页面")}}}
	if !mtop.IsRiskVerificationErr(checker.results[0].err) {
		t.Fatal("替身错误必须被识别为风控")
	}
	// center 注入会返回风控的平台核对器。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, slog.Default(), CenterDependencies{
		BuyerReviewStatusChecker: checker,
	})
	NewScheduler(center).scanBuyerReviewedCatchups(ctx)
	if checker.calls.Load() != 1 {
		t.Fatalf("风控后应终止平台核对, calls=%d", checker.calls.Load())
	}
}

// TestIsBuyerReviewedEventAcceptsDualChineseCopy 验证业务键缺失时可用固定中文文案识别买家评价。
func TestIsBuyerReviewedEventAcceptsDualChineseCopy(t *testing.T) {
	if !isBuyerReviewedEvent(rawFields{redReminder: "有新交易评价", text: "[对方完成了评价]"}) {
		t.Fatal("对方完成了评价 + 有新交易评价 应识别为买家评价")
	}
	if isBuyerReviewedEvent(rawFields{redReminder: "有新交易评价", text: "快给ta一个评价吧"}) {
		t.Fatal("确认收货评价邀请不得识别为买家已评")
	}
}

// TestSiblingAccountItemRejectsBuyerReplica 验证同管理员买家侧明确卖家角色事件会被拒绝。
func TestSiblingAccountItemRejectsBuyerReplica(t *testing.T) {
	// store、cleanup 是隔离的自动化测试库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 控制本测试取消边界。
	ctx := context.Background()
	// admin 是双托管账号的管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// createErr 保存创建买家账号失败原因。
	if createErr := store.Cookies.Save(ctx, "buyer-acc", "unb=buyer;", admin.ID); createErr != nil {
		t.Fatalf("创建买家账号: %v", createErr)
	}
	// upsertErr 保存写入商品失败原因。
	if upsertErr := store.Items.Upsert(ctx, &db.ItemInfoRow{CookieID: "cid", ItemID: "item-x", ItemTitle: "商品"}); upsertErr != nil {
		t.Fatalf("写入商品: %v", upsertErr)
	}
	// center 用于执行互拍门禁。
	center := New(store, testSenderProvider{sender: &testSender{}}, slog.Default())
	// task 模拟买家账号收到带卖家角色的付款卡片。
	task := Task{Source: "ws", AccountID: "buyer-acc", OrderRole: OrderRoleSeller, TriggerType: TriggerOrderPaid, OrderID: "o1", ItemID: "item-x"}
	// verified、ok、reason、err 保存互拍门禁结果。
	verified, ok, reason, err := center.authorizeWebSocketSellerTask(ctx, task)
	if err != nil || ok || reason != reasonSiblingAccountItem {
		t.Fatalf("应拒绝买家侧副本 verified=%+v ok=%v reason=%s err=%v", verified, ok, reason, err)
	}
}

// TestExpectedBuyerSideSkipReason 覆盖买家侧跳过原因的降噪判定。
func TestExpectedBuyerSideSkipReason(t *testing.T) {
	if !expectedBuyerSideSkipReason("explicit_buyer_role") || !expectedBuyerSideSkipReason(reasonSiblingAccountItem) {
		t.Fatal("预期买家侧原因应降噪")
	}
	if expectedBuyerSideSkipReason("missing_local_item") {
		t.Fatal("可重试卖家核验原因不应按买家侧降噪")
	}
}
