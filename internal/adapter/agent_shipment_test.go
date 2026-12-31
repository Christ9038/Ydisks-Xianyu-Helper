package adapter

import (
	"context"
	"errors"
	"testing"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// TestConfirmAgentShipment 验证适配器把 Agent 请求原样转交真实自动化中心，未装配自动化中心时返回错误。
func TestConfirmAgentShipment(t *testing.T) {
	// err 是未装配自动化中心时的错误。
	if err := New(nil, nil, nil).ConfirmAgentShipment(context.Background(), engine.AgentShipmentRequest{}); err == nil {
		t.Fatal("未装配自动化中心必须报错")
	}
	// f 是双账号平台环境。
	f := newDualFlow(t)
	// itemID、orderID 是卖家商品与买家已付款订单。
	itemID := f.sellerItem(false)
	// orderID 是平台订单号。
	orderID := f.order(itemID, mtopsim.OrderInput{})
	f.gateway.PayOrder(orderID)
	// adapter 是装配了真实自动化中心的适配器。
	adapter := New(f.store, nil, nil)
	adapter.SetAutomation(f.center)
	// request 是会话身份与商品都不匹配任何本地订单的请求。
	request := engine.AgentShipmentRequest{AccountID: dualSellerID, ChatID: "none", BuyerID: "none", ItemID: itemID}
	// err 是没有候选订单时的结果。
	if err := adapter.ConfirmAgentShipment(f.ctx, request); !errors.Is(err, automation.ErrShipmentNotPending) {
		t.Fatalf("没有候选订单: %v", err)
	}
	if f.gateway.CallCount(mtopsim.APIConsign) != 0 {
		t.Fatal("登记阶段不得请求平台")
	}
}
