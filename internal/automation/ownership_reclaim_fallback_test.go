package automation

import (
	"testing"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// TestPlatformFlowReclaimedOrderPaidFallback 验证订单从买家账号收回后，卖家丢失付款消息时的待发货兜底仍然生效：
// 买家账号保留的付款运行历史不能抑制卖家兜底，且重复扫描只发货一次。
func TestPlatformFlowReclaimedOrderPaidFallback(t *testing.T) {
	// flow 是独立的平台流程环境。
	flow := newPlatformFlow(t)
	// saveErr 保存买家账号创建错误；账号键即平台买家标识。
	if saveErr := flow.store.Cookies.Save(flow.ctx, platformBuyerID, "", flow.adminID); saveErr != nil {
		t.Fatal(saveErr)
	}
	// itemID、orderID 是卖家商品与已付款订单。
	itemID := flow.addItem("视频会员月卡", false)
	flow.addTextCard(31, "卡号 RECLAIM-1")
	flow.addRule(itemID, TriggerOrderPaid, db.AutomationActionInput{ActionType: ActionSendCard, CardID: 31, DeliveryCount: 1})
	// orderID 是本场景在平台上创建的订单号。
	orderID := flow.placePaidOrder(mtopsim.OrderInput{ItemID: itemID})
	// upsertErr 按旧版本行为把订单写到买家账号名下。
	if upsertErr := flow.store.Orders.Upsert(flow.ctx, orderID, db.OrderUpsertOpts{CookieID: platformBuyerID, BuyerID: platformSellerID}); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// ruleID、ruleErr 是买家账号历史付款规则。
	ruleID, ruleErr := flow.store.Automation.Create(flow.ctx, db.AutomationRuleInput{UserID: flow.adminID, CookieID: platformBuyerID, Name: "买家历史规则", TriggerType: TriggerOrderPaid})
	if ruleErr != nil {
		t.Fatal(ruleErr)
	}
	flow.exec(`INSERT INTO automation_runs(rule_id,cookie_id,order_id,trigger_type,trigger_key,status) VALUES(?,?,?,'order_paid','legacy','success')`, ruleID, platformBuyerID, orderID)
	// ownership、readErr 是收回前的旧归属快照。
	ownership, readErr := flow.store.Orders.FindOwnership(flow.ctx, flow.adminID, orderID)
	if readErr != nil {
		t.Fatal(readErr)
	}
	// recoverErr 按卖家已售事实收回订单。
	if recoverErr := flow.store.Orders.RecoverSoldOwnership(flow.ctx, flow.adminID, platformAccountID, ownership,
		db.OrderUpsertOpts{CookieID: platformAccountID, ItemID: itemID, BuyerID: platformBuyerID, OrderStatus: "pending_ship", Quantity: "1", Amount: "9.90"}); recoverErr != nil {
		t.Fatal(recoverErr)
	}
	// 收回会清空买家侧会话；卖家会话由后续消息同步补齐。
	flow.exec(`UPDATE orders SET chat_id=? WHERE order_id=?`, flow.gateway.Order(orderID).ChatID, orderID)
	// scheduler 关闭实时消息等待窗口，使兜底在本次扫描内确定执行。
	scheduler := NewScheduler(flow.center)
	scheduler.pendingShipSettleWindow = -1
	// scan 重复扫描两次，证明只发货一次。
	for scan := 0; scan < 2; scan++ {
		scheduler.scan(flow.ctx)
	}
	// texts 是卖家兜底扫描后实际发出的消息。
	if texts := flow.sender.texts(); len(texts) != 1 || texts[0] != "卡号 RECLAIM-1" || flow.gateway.CallCount(mtopsim.APIConsign) != 1 {
		t.Fatalf("收回订单应由卖家兜底发货一次: texts=%v calls=%v", texts, flow.gateway.CallSequence())
	}
}
