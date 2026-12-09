package adapter

import (
	"context"
	"errors"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// reviewGiftE2ERuntime 是补发评价赠品端到端测试的运行时：声明账号在线，补发经生产 OrderRuntime 回调交给真实自动化中心。
type reviewGiftE2ERuntime struct {
	// runtime 是由生产 NewOrderRuntimeHooks 装配的订单运行时。
	runtime *OrderRuntime
}

// AutomationReady 声明自动化中心已装配。
func (r reviewGiftE2ERuntime) AutomationReady() bool { return true }

// AccountRunning 声明卖家账号在线。
func (r reviewGiftE2ERuntime) AccountRunning(string) bool { return true }

// ManualReviewGift 经生产订单运行时执行补发与错误翻译。
func (r reviewGiftE2ERuntime) ManualReviewGift(ctx context.Context, order *orderapp.Order) (orderapp.ReviewGiftOutcome, error) {
	return r.runtime.ManualReviewGift(ctx, order)
}

// TestDualAccountReviewGiftResendAfterMissedCard 复现 #162：订单付款发货、确认收货都正常，但卖家没有识别到评价卡片（被标为普通聊天方向），
// 赠品未发且没有评价时间。诊断能识别该卡片；人工补发经生产链路发送一次赠品并写入评价时间，之后真实评价卡片迟到与重复补发都不再发送，
// 补发与迟到卡片都不新增任何平台请求。
func TestDualAccountReviewGiftResendAfterMissedCard(t *testing.T) {
	// f 是双账号环境。
	f := newDualFlow(t)
	// itemID 是卖家商品。
	itemID := f.sellerItem(false)
	f.rule(dualSellerID, itemID, automation.TriggerBuyerReviewed, db.AutomationActionInput{ActionType: automation.ActionSendText, MessageTemplate: "评价赠品"})
	// orderID 是本场景在平台上创建的订单号。
	orderID := f.order(itemID, mtopsim.OrderInput{})
	f.gateway.PayOrder(orderID)
	f.deliver(dualSellerID, f.gateway.PaidEvent(orderID))
	f.assertDeliveredOnce(orderID, "SELLER-CARD")
	f.gateway.ConfirmReceipt(orderID)
	if // trigger 是确认收货卡片识别出的触发类型。
	trigger := f.deliver(dualSellerID, f.gateway.CompletedEvent(orderID)); trigger != automation.TriggerOrderCompleted {
		t.Fatalf("确认收货卡片应被识别，got %q", trigger)
	}
	f.gateway.BuyerRate(orderID)

	// missed 是被标为普通聊天方向的评价卡片：入口门禁丢弃它，诊断应指出原因。
	missed := f.gateway.BuyerReviewedEvent(orderID)
	missed["3"] = float64(2)
	if // trigger 是被丢弃卡片的触发类型，应为空。
	trigger := f.deliver(dualSellerID, missed); trigger != "" {
		t.Fatalf("普通聊天方向的评价卡片不应触发自动化，got %q", trigger)
	}
	if // notice、ok 是诊断摘要及是否命中。
	notice, ok := automation.DetectUnrecognizedReviewNotice(missed); !ok || notice.Reason != "not_system_message" || notice.OrderID != orderID {
		t.Fatalf("应诊断出被丢弃的评价卡片: %+v ok=%v", notice, ok)
	}
	// order、err 是漏收评价后的本地订单。
	order, err := f.store.Orders.Get(f.ctx, orderID)
	if err != nil || order.BuyerReviewedAt != "" || order.CompletedAt == "" {
		t.Fatalf("漏收评价时不应有评价时间: %+v err=%v", order, err)
	}

	// service 是生产仓储与生产订单运行时回调装配的补发服务。
	service := orderapp.NewReviewGiftService(NewOrderRepository(f.store), reviewGiftE2ERuntime{
		runtime: NewOrderRuntime(f.store, NewOrderRuntimeHooks(nil, nil, f.center, nil, nil, nil), nil, nil),
	})
	// before 是补发前的平台请求数。
	before := len(f.gateway.Calls())
	// outcome、err 是补发结果。
	outcome, err := service.SendReviewGift(f.ctx, f.userID, orderID)
	if err != nil || outcome.Started != 1 || outcome.Queued {
		t.Fatalf("补发应执行一个规则: %+v err=%v", outcome, err)
	}
	// texts 是卖家发出的全部消息。
	texts := f.senders[dualSellerID].texts()
	if len(texts) != 2 || texts[1] != "评价赠品" {
		t.Fatalf("应补发一次评价赠品: %v", texts)
	}
	if order, err = f.store.Orders.Get(f.ctx, orderID); err != nil || order.BuyerReviewedAt == "" {
		t.Fatalf("补发后应记录评价时间: %+v err=%v", order, err)
	}

	// 真实评价卡片迟到、重复补发都不得再次发送。
	if // trigger 是迟到评价卡片识别出的触发类型。
	trigger := f.deliver(dualSellerID, f.gateway.BuyerReviewedEvent(orderID)); trigger != automation.TriggerBuyerReviewed {
		t.Fatalf("迟到的评价卡片应被识别，got %q", trigger)
	}
	if // againErr 是重复补发的结果。
	_, againErr := service.SendReviewGift(f.ctx, f.userID, orderID); !errors.Is(againErr, orderapp.ErrReviewGiftAlreadySent) {
		t.Fatalf("重复补发应提示已发送: %v", againErr)
	}
	if texts = f.senders[dualSellerID].texts(); len(texts) != 2 {
		t.Fatalf("迟到卡片与重复补发不得再次发送: %v", texts)
	}
	if // after 是补发与迟到卡片之后的平台请求数。
	after := len(f.gateway.Calls()); after != before {
		t.Fatalf("补发与迟到卡片不得新增平台请求: %v", f.gateway.CallSequence()[before:])
	}
	if len(f.senders[dualBuyerID].texts()) != 0 {
		t.Fatal("买家账号不应对外发送")
	}
}
