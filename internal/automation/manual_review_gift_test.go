package automation

import (
	"context"
	"log/slog"
	"testing"

	"xianyu-go/internal/db"
)

// TestManualReviewGiftSendsMatchedRule 验证人工补发评价赠品会匹配规则、发送内容并补记买家评价时间。
func TestManualReviewGiftSendsMatchedRule(t *testing.T) {
	// store、cleanup 保存隔离的自动化测试库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 控制本次人工补发的取消边界。
	ctx := context.Background()
	// admin 保存规则归属管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// upsertErr 保存写入待补发订单失败原因。
	if upsertErr := store.Orders.Upsert(ctx, "manual-gift-order", db.OrderUpsertOpts{
		CookieID: "cid", ItemID: "gift-item", BuyerID: "buyer", ChatID: "chat", OrderStatus: "completed",
	}); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// createErr 保存创建评价赠品规则失败原因。
	if _, createErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", ItemID: "gift-item", Name: "评价赠品人工",
		TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "thanks-gift", Enabled: true}},
	}); createErr != nil {
		t.Fatal(createErr)
	}
	// sender 记录实际发出的文本赠品。
	sender := &testSender{}
	// center 是挂接测试发送器的自动化中心。
	center := New(store, testSenderProvider{sender: sender}, slog.Default())
	// order 保存待补发的本地订单事实。
	order, getErr := store.Orders.Get(ctx, "manual-gift-order")
	if getErr != nil {
		t.Fatal(getErr)
	}
	// sent、giftErr 保存人工补发结果。
	sent, giftErr := center.ManualReviewGift(ctx, order)
	if giftErr != nil || sent != 1 {
		t.Fatalf("手动评价赠品失败: sent=%d err=%v", sent, giftErr)
	}
	if len(sender.texts) != 1 || sender.texts[0] != "thanks-gift" {
		t.Fatalf("应发送评价赠品文案, got %v", sender.texts)
	}
	// reviewed 保存补记后的订单，buyer_reviewed_at 必须非空。
	reviewed, reviewedErr := store.Orders.Get(ctx, "manual-gift-order")
	if reviewedErr != nil || reviewed.BuyerReviewedAt == "" {
		t.Fatalf("应补记 buyer_reviewed_at: %+v err=%v", reviewed, reviewedErr)
	}
	// duplicateSent、duplicateErr 保存重复补发结果，成功运行后必须拒绝。
	duplicateSent, duplicateErr := center.ManualReviewGift(ctx, order)
	if duplicateErr == nil || duplicateSent != 0 {
		t.Fatalf("成功后应拒绝重复补发: sent=%d err=%v", duplicateSent, duplicateErr)
	}
}

// TestManualReviewGiftRequiresMatchingRule 验证没有评价赠品规则时人工补发返回明确错误。
func TestManualReviewGiftRequiresMatchingRule(t *testing.T) {
	// store、cleanup 保存隔离的自动化测试库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 控制本次人工补发的取消边界。
	ctx := context.Background()
	// upsertErr 保存写入无规则订单失败原因。
	if upsertErr := store.Orders.Upsert(ctx, "no-rule-gift", db.OrderUpsertOpts{
		CookieID: "cid", ItemID: "missing-item", BuyerID: "buyer", ChatID: "chat",
	}); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// center 是无规则场景的自动化中心。
	center := New(store, testSenderProvider{sender: &testSender{}}, slog.Default())
	// order 保存缺少评价赠品规则的订单。
	order, getErr := store.Orders.Get(ctx, "no-rule-gift")
	if getErr != nil {
		t.Fatal(getErr)
	}
	// sent、giftErr 保存无规则时的补发结果。
	sent, giftErr := center.ManualReviewGift(ctx, order)
	if giftErr == nil || sent != 0 {
		t.Fatalf("无规则时应失败: sent=%d err=%v", sent, giftErr)
	}
}
