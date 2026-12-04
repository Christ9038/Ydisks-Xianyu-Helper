package db

import (
	"context"
	"testing"
)

// TestDueBuyerReviewedCatchupOrdersAfter 验证评价赠品兜底候选只选出有规则、未评价且已完成/已发货的订单。
func TestDueBuyerReviewedCatchupOrdersAfter(t *testing.T) {
	// store、cleanup 是临时测试库及清理函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本测试数据库操作取消边界。
	ctx := context.Background()
	// uid、cid 是种子管理员与卖家账号。
	uid, cid := seedAccount(t, store)
	// ruleErr 保存创建评价赠品规则失败原因。
	if _, ruleErr := store.Automation.Create(ctx, makeAutomationRule(cid, uid, "", "buyer_reviewed", true, 100)); ruleErr != nil {
		t.Fatalf("创建评价赠品规则: %v", ruleErr)
	}
	// upsertErr 保存写入候选订单失败原因。
	if upsertErr := store.Orders.Upsert(ctx, "catchup-ready", OrderUpsertOpts{
		CookieID: cid, ItemID: "item-1", BuyerID: "buyer-1", ChatID: "chat-1", OrderStatus: "completed",
	}); upsertErr != nil {
		t.Fatalf("写入候选订单: %v", upsertErr)
	}
	// markErr 保存标记完成时间失败原因。
	if markErr := store.Automation.MarkOrderEventTime(ctx, "catchup-ready", "completed_at"); markErr != nil {
		t.Fatalf("标记完成时间: %v", markErr)
	}
	// reviewedUpsertErr 保存写入已评价订单失败原因。
	if reviewedUpsertErr := store.Orders.Upsert(ctx, "catchup-reviewed", OrderUpsertOpts{
		CookieID: cid, ItemID: "item-1", BuyerID: "buyer-1", ChatID: "chat-2", OrderStatus: "completed",
	}); reviewedUpsertErr != nil {
		t.Fatalf("写入已评价订单: %v", reviewedUpsertErr)
	}
	// markCompletedErr 保存已评价订单完成时间写入错误。
	if markCompletedErr := store.Automation.MarkOrderEventTime(ctx, "catchup-reviewed", "completed_at"); markCompletedErr != nil {
		t.Fatalf("标记已评价订单完成时间: %v", markCompletedErr)
	}
	// markReviewedErr 保存买家评价时间写入错误。
	if markReviewedErr := store.Automation.MarkOrderEventTime(ctx, "catchup-reviewed", "buyer_reviewed_at"); markReviewedErr != nil {
		t.Fatalf("标记买家评价时间: %v", markReviewedErr)
	}

	// orders、err 保存兜底候选。
	orders, err := store.Automation.DueBuyerReviewedCatchupOrdersAfter(ctx, "", 20)
	if err != nil {
		t.Fatalf("扫描候选: %v", err)
	}
	if len(orders) != 1 || orders[0].OrderID != "catchup-ready" {
		t.Fatalf("候选应仅含 catchup-ready，实际=%+v", orders)
	}
}

// TestHasBuyerReviewEvidenceHelpers 覆盖诊断帧与聊天痕迹两类本地评价证据查询。
func TestHasBuyerReviewEvidenceHelpers(t *testing.T) {
	// store、cleanup 是临时测试库及清理函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本测试数据库操作取消边界。
	ctx := context.Background()
	// cid 是种子账号标识。
	_, cid := seedAccount(t, store)
	// addErr 保存写入诊断帧失败原因。
	if addErr := store.WSMessages.Add(ctx, WSMessage{
		CookieID: cid, Direction: "in", ParseStatus: "decrypted",
		ParsedJSON: `{"updateKey":"chat:order-9:10:BUYER_RATE_SELLER:26","order":"order-9"}`,
	}); addErr != nil {
		t.Fatalf("写入诊断帧: %v", addErr)
	}
	// wsHit、wsErr 保存诊断证据结果。
	wsHit, wsErr := store.WSMessages.HasBuyerReviewWSEvidence(ctx, cid, "order-9")
	if wsErr != nil || !wsHit {
		t.Fatalf("应命中诊断证据 hit=%v err=%v", wsHit, wsErr)
	}
	// miss、missErr 保存无关订单的诊断查询结果。
	miss, missErr := store.WSMessages.HasBuyerReviewWSEvidence(ctx, cid, "order-other")
	if missErr != nil || miss {
		t.Fatalf("无关订单不应命中 hit=%v err=%v", miss, missErr)
	}

	// sessionErr 保存写入聊天痕迹失败原因。
	if _, _, sessionErr := store.Chats.SaveMessage(ctx, ChatSession{CookieID: cid, ChatID: "chat-1", BuyerID: "buyer"}, ChatMessage{
		CookieID: cid, ChatID: "chat-1", MessageKey: "k1", Direction: "incoming",
		SenderName: "对方完成了评价", MessageType: "system", Content: "[对方完成了评价]",
	}, false); sessionErr != nil {
		t.Fatalf("写入聊天痕迹: %v", sessionErr)
	}
	// chatHit、chatErr 保存聊天证据结果。
	chatHit, chatErr := store.Chats.HasBuyerReviewChatEvidence(ctx, cid, "chat-1")
	if chatErr != nil || !chatHit {
		t.Fatalf("应命中聊天证据 hit=%v err=%v", chatHit, chatErr)
	}
}

// TestSiblingCookieOwningItem 验证同管理员互拍商品归属查询。
func TestSiblingCookieOwningItem(t *testing.T) {
	// store、cleanup 是临时测试库及清理函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本测试数据库操作取消边界。
	ctx := context.Background()
	// uid、sellerID 是管理员与卖家账号。
	uid, sellerID := seedAccount(t, store)
	// buyerID 是同管理员下的第二个托管账号。
	buyerID := sellerID + "-buyer"
	// createErr 保存创建买家账号失败原因。
	if createErr := store.Cookies.CreateOwned(ctx, buyerID, "cookie-buyer", uid); createErr != nil {
		t.Fatalf("创建买家账号: %v", createErr)
	}
	// upsertErr 保存写入卖家商品失败原因。
	if upsertErr := store.Items.Upsert(ctx, &ItemInfoRow{CookieID: sellerID, ItemID: "item-shared", ItemTitle: "互拍商品"}); upsertErr != nil {
		t.Fatalf("写入卖家商品: %v", upsertErr)
	}
	// sibling、err 保存买家账号视角下的兄弟归属。
	sibling, err := store.Items.SiblingCookieOwningItem(ctx, buyerID, "item-shared")
	if err != nil || sibling != sellerID {
		t.Fatalf("应找到卖家兄弟账号 sibling=%q err=%v", sibling, err)
	}
	// self、selfErr 保存卖家账号自身查询结果，不应把本账号当兄弟。
	self, selfErr := store.Items.SiblingCookieOwningItem(ctx, sellerID, "item-shared")
	if selfErr != nil || self != "" {
		t.Fatalf("本账号不应返回兄弟 sibling=%q err=%v", self, selfErr)
	}
}
