package automation

import (
	"strings"
	"testing"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// TestPlatformFlowAutoFlower 经真实 MTOP 客户端与平台模拟器验证自动求小红花：付款 WebSocket 发货后，
// 只有收到确认收货 WebSocket 的订单才求花；平台侧每单只记一次求花，重复执行不再请求平台，评价接口不被调用。
func TestPlatformFlowAutoFlower(t *testing.T) {
	// flow 是独立的平台流程环境。
	flow := newPlatformFlow(t)
	// itemID 是单规格商品。
	itemID := flow.addItem("视频会员月卡", false)
	flow.addTextCard(31, "卡号 FLOWER-1")
	flow.addRule(itemID, TriggerOrderPaid, db.AutomationActionInput{ActionType: ActionSendCard, CardID: 31, DeliveryCount: 1})
	// settingsErr 是只开启求花的账号任务配置写入错误。
	if settingsErr := flow.store.AccountTasks.Upsert(flow.ctx, db.AccountTaskSettings{CookieID: platformAccountID, AutoFlowerEnabled: true}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	// completedOrder 已确认收货，应求花一次。
	completedOrder := flow.placePaidOrder(mtopsim.OrderInput{ItemID: itemID})
	// shippedOrder 只发货、买家尚未确认收货，不应求花。
	shippedOrder := flow.placePaidOrder(mtopsim.OrderInput{ItemID: itemID})
	flow.mustDeliver(flow.gateway.PaidEvent(completedOrder), TriggerOrderPaid)
	flow.mustDeliver(flow.gateway.PaidEvent(shippedOrder), TriggerOrderPaid)
	flow.gateway.ConfirmReceipt(completedOrder)
	flow.mustDeliver(flow.gateway.CompletedEvent(completedOrder), TriggerOrderCompleted)
	flow.gateway.ResetCalls()

	// summary、taskErr 是第一次求花任务的执行结果。
	summary, taskErr := flow.center.RunAccountTask(flow.ctx, platformAccountID, TaskAutoFlower)
	if taskErr != nil || summary.Found != 1 || summary.Success != 1 {
		t.Fatalf("自动求花: %+v err=%v", summary, taskErr)
	}
	if flow.gateway.Order(completedOrder).FlowerRequests != 1 || flow.gateway.Order(shippedOrder).FlowerRequests != 0 {
		t.Fatalf("只应对已确认收货的订单求花一次: completed=%d shipped=%d",
			flow.gateway.Order(completedOrder).FlowerRequests, flow.gateway.Order(shippedOrder).FlowerRequests)
	}
	if sequence := strings.Join(flow.gateway.CallSequence(), ","); sequence != mtopsim.APIRequireFlower { // sequence 是平台实际收到的请求序列。
		t.Fatalf("一笔订单只应请求一次求花接口，实际 %s", sequence)
	}
	flow.gateway.ResetCalls()
	if summary, taskErr = flow.center.RunAccountTask(flow.ctx, platformAccountID, TaskAutoFlower); taskErr != nil || summary.Found != 0 || flow.gateway.CallCount() != 0 {
		t.Fatalf("已求花订单不得再次请求平台: %+v err=%v calls=%v", summary, taskErr, flow.gateway.CallSequence())
	}
}

// TestPlatformFlowAutoFlowerPlatformRejection 经模拟器验证平台业务拒绝（已在别处求过花）记为可重试失败：只请求一次，冷却期内不再请求。
func TestPlatformFlowAutoFlowerPlatformRejection(t *testing.T) {
	// flow 是独立的平台流程环境。
	flow := newPlatformFlow(t)
	// itemID 是单规格商品。
	itemID := flow.addItem("视频会员月卡", false)
	flow.addTextCard(31, "卡号 FLOWER-2")
	flow.addRule(itemID, TriggerOrderPaid, db.AutomationActionInput{ActionType: ActionSendCard, CardID: 31, DeliveryCount: 1})
	// settingsErr 是只开启求花的账号任务配置写入错误。
	if settingsErr := flow.store.AccountTasks.Upsert(flow.ctx, db.AccountTaskSettings{CookieID: platformAccountID, AutoFlowerEnabled: true}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	// orderID 是已确认收货的订单。
	orderID := flow.placePaidOrder(mtopsim.OrderInput{ItemID: itemID})
	flow.mustDeliver(flow.gateway.PaidEvent(orderID), TriggerOrderPaid)
	flow.gateway.ConfirmReceipt(orderID)
	flow.mustDeliver(flow.gateway.CompletedEvent(orderID), TriggerOrderCompleted)
	// cookie、cookieErr 是账号当前保存的模拟器 Cookie 及读取错误。
	cookie, cookieErr := flow.store.Cookies.GetValue(flow.ctx, platformAccountID)
	if cookieErr != nil {
		t.Fatal(cookieErr)
	}
	// 卖家已在闲鱼 App 手动求过花：先用接入模拟器的真实客户端直接求一次，使平台进入“已求过”状态。
	if _, preErr := flow.gateway.Client().RequireFlower(flow.scopedCtx(), cookie, orderID); preErr != nil { // preErr 是预置手动求花的错误。
		t.Fatalf("预置手动求花失败: %v", preErr)
	}
	flow.gateway.ResetCalls()

	// summary、taskErr 是自动求花遇到平台拒绝后的结果。
	summary, taskErr := flow.center.RunAccountTask(flow.ctx, platformAccountID, TaskAutoFlower)
	if taskErr != nil || summary.Failed != 1 || flow.gateway.CallCount() != 1 || flow.gateway.Order(orderID).FlowerRequests != 1 {
		t.Fatalf("平台拒绝应记一次失败且不累加求花: %+v err=%v calls=%v", summary, taskErr, flow.gateway.CallSequence())
	}
	flow.gateway.ResetCalls()
	if summary, taskErr = flow.center.RunAccountTask(flow.ctx, platformAccountID, TaskAutoFlower); taskErr != nil || summary.Found != 0 || flow.gateway.CallCount() != 0 {
		t.Fatalf("平台拒绝后冷却期内不得再次请求: %+v err=%v calls=%v", summary, taskErr, flow.gateway.CallSequence())
	}
}
