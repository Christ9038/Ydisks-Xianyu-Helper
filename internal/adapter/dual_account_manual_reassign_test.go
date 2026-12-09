package adapter

import (
	"context"
	"strings"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// reassignShipRuntime 是只用于断言“未确认不得完整发货”的手动发货运行时；任何平台或发货调用都会记录下来。
type reassignShipRuntime struct {
	// fullDeliveries 记录完整发货调用次数。
	fullDeliveries int
}

// MTopAvailable 声明平台客户端可用。
func (r *reassignShipRuntime) MTopAvailable() bool { return true }

// AutomationReady 声明自动化可用。
func (r *reassignShipRuntime) AutomationReady() bool { return true }

// AccountRunning 声明账号在线。
func (r *reassignShipRuntime) AccountRunning(string) bool { return true }

// ManualFullDelivery 记录完整发货调用并假装发出一条。
func (r *reassignShipRuntime) ManualFullDelivery(context.Context, *orderapp.Order) (int, error) {
	r.fullDeliveries++
	return 1, nil
}

// ConfirmShipment 不应被调用；返回失败便于暴露误用。
func (r *reassignShipRuntime) ConfirmShipment(context.Context, string, string, int64) orderapp.ConsignResult {
	return orderapp.ConsignResult{}
}

// UpdateRunningCookie 不做任何事。
func (r *reassignShipRuntime) UpdateRunningCookie(context.Context, string, string) {}

// NotifyDelivery 不做任何事。
func (r *reassignShipRuntime) NotifyDelivery(string, string, string, string, string) {}

// RecordReconciliation 不做任何事。
func (r *reassignShipRuntime) RecordReconciliation(context.Context, string, string, string, string) (string, error) {
	return "", nil
}

// ReportPersistenceFailure 不做任何事。
func (r *reassignShipRuntime) ReportPersistenceFailure(string, error) {}

// TestDualAccountManualReassignAfterDelivery 复现 #159：订单错挂在买家号且已有系统发货与发卡痕迹，卖家同步被保护规则拒绝；
// 用户在订单详情确认改挂后，卖家下一次同步凭平台已售列表迁移订单。迁移保留已发货标记，付款消息与待发货兜底都不再发卡，
// 手动完整发货需要二次确认；确认本身不请求平台，确认后的同步与确认前的同步请求序列相同。
func TestDualAccountManualReassignAfterDelivery(t *testing.T) {
	// f 是双账号环境。
	f := newDualFlow(t)
	// itemID、orderID 是卖家商品与已付款订单。
	itemID := f.sellerItem(false)
	// orderID 是本场景在平台上创建的订单号。
	orderID := f.order(itemID, mtopsim.OrderInput{})
	f.gateway.PayOrder(orderID)
	f.pollute(orderID, "unknown")
	f.exec(`UPDATE orders SET system_shipped=1,shipped_at='2026-12-01 10:00:00' WHERE order_id=?`, orderID)
	f.exec(`INSERT INTO card_sale_records(user_id,card_id,card_name,card_type,content,status,run_id,cookie_id,order_id,item_id,buyer_id,created_at,sold_at)
		VALUES (?,31,'卖家卡密','text','SELLER-CARD','sold',0,?,?,?,?,1,1)`, f.userID, dualBuyerID, orderID, itemID, dualSellerID)

	// before、blocked、err 是未确认时的同步结果与请求序列。
	before := len(f.gateway.Calls())
	// blocked 是未确认改挂时的同步结果；err 保存本步骤的错误，用于断言预期的成功或拒绝
	blocked, err := f.sync.Refresh(f.ctx, f.userID, dualSellerID, "all")
	if err != nil || blocked.Summary.Failed != 1 || blocked.Summary.Reassigned != 0 || len(blocked.Results) == 0 ||
		!strings.Contains(blocked.Results[0].Error, "改挂到真实卖家账号") {
		t.Fatalf("未确认时应保持阻止并提示确认入口: %+v results=%+v err=%v", blocked.Summary, blocked.Results, err)
	}
	// blockedCalls 是未确认同步产生的平台请求。
	blockedCalls := f.gateway.CallSequence()[before:]

	// approvals 是生产装配的确认服务；确认本身不发起任何平台请求。
	approvals := orderapp.NewOwnershipApprovalService(NewOrderRepository(f.store))
	before = len(f.gateway.Calls())
	if // err 保存本步骤的错误，用于断言预期的成功或拒绝
	_, err := approvals.Approve(f.ctx, f.userID, orderID, dualSellerID); err != nil {
		t.Fatal(err)
	}
	if len(f.gateway.Calls()) != before {
		t.Fatal("确认改挂不得请求平台")
	}

	// reassigned 是确认后的同步结果。
	reassigned := f.refresh(dualSellerID)
	if reassigned.Summary.Reassigned != 1 {
		t.Fatalf("应按确认迁移一笔订单: %+v", reassigned.Summary)
	}
	// approvedCalls 是确认后同步产生的平台请求，必须与未确认时完全一致。
	approvedCalls := f.gateway.CallSequence()[before:]
	if strings.Join(approvedCalls, ",") != strings.Join(blockedCalls, ",") {
		t.Fatalf("确认后同步不得新增平台请求: before=%v after=%v", blockedCalls, approvedCalls)
	}
	// order、err 是迁移后的本地订单。
	order, err := f.store.Orders.Get(f.ctx, orderID)
	if err != nil || order.CookieID != dualSellerID || !order.SystemShipped || order.ChatID != "" || order.OrderStatus != "pending_ship" {
		t.Fatalf("迁移结果不正确: %+v err=%v", order, err)
	}
	if f.count(`SELECT COUNT(*) FROM automation_runs WHERE cookie_id=? AND status IN ('running','failed')`, dualBuyerID) != 0 {
		t.Fatal("原账号残留可重试运行")
	}

	// 付款消息重放与待发货兜底都不得再发卡或确认发货。
	f.deliver(dualSellerID, f.gateway.PaidEvent(orderID))
	if len(f.senders[dualSellerID].texts()) != 0 || f.gateway.CallCount(mtopsim.APIConsign) != 0 {
		t.Fatalf("已发货订单迁移后不得重复发货: %v", f.senders[dualSellerID].texts())
	}
	// candidates、err 是待发货兜底的候选订单。
	candidates, err := f.store.Automation.PendingShipOrdersWithoutPaidRunAfter(f.ctx, "", 100)
	if err != nil {
		t.Fatal(err)
	}
	// candidate 是一笔兜底候选。
	for _, candidate := range candidates {
		if candidate.OrderID == orderID {
			t.Fatal("迁移后的订单不应进入待发货兜底")
		}
	}

	// 订单详情的已发卡记录仍能看到原账号发出的卡密。
	records, err := f.store.Cards.ListSaleRecordsByOrder(f.ctx, f.userID, orderID)
	if err != nil || len(records) != 1 || records[0].CookieID != dualBuyerID {
		t.Fatalf("应保留原账号发卡记录: %+v err=%v", records, err)
	}

	// 手动完整发货：未确认时只返回待确认，不执行；确认后才执行。
	runtime := &reassignShipRuntime{}
	// manual 是生产仓储装配的手动发货服务。
	manual := orderapp.NewManualShipService(NewOrderRepository(f.store), runtime)
	// result、err 是未确认的完整发货结果。
	result, err := manual.ManualShip(f.ctx, orderapp.ManualShipRequest{UserID: f.userID, OrderIDs: []string{orderID}, ShipMode: "full_delivery"})
	if err != nil || len(result.Results) != 1 || result.Results[0].Status != orderapp.ManualShipNeedsConfirmation || runtime.fullDeliveries != 0 {
		t.Fatalf("未确认不得完整发货: %+v err=%v", result, err)
	}
	result, err = manual.ManualShip(f.ctx, orderapp.ManualShipRequest{UserID: f.userID, OrderIDs: []string{orderID}, ShipMode: "full_delivery", ConfirmPriorDelivery: true})
	if err != nil || result.SuccessCount != 1 || runtime.fullDeliveries != 1 {
		t.Fatalf("确认后应执行完整发货: %+v err=%v", result, err)
	}
	if len(f.senders[dualBuyerID].texts()) != 0 {
		t.Fatal("买家账号对外发送")
	}
}
