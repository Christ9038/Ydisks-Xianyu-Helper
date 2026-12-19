package adapter

import (
	"context"
	"testing"
	"time"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// reviewGiftText 是本文件各场景配置的赠品文本。
const reviewGiftText = "评价赠品"

// giftScenario 是“卖家自动评价 + 评价后发赠品”同时开启的双账号模拟环境。
type giftScenario struct {
	*dualFlow
	// itemID 是卖家商品号。
	itemID string
}

// newGiftScenario 创建环境：config 是赠品规则配置，delaySeconds 是赠品动作延时；卖家开启自动评价。
func newGiftScenario(t *testing.T, config string, delaySeconds int) giftScenario {
	t.Helper()
	// flow 是双账号基础环境。
	flow := newDualFlow(t)
	// itemID 是带付款发货规则的卖家商品。
	itemID := flow.sellerItem(false)
	// err 是赠品规则创建错误。
	if _, err := flow.store.Automation.Create(flow.ctx, db.AutomationRuleInput{UserID: flow.userID, CookieID: dualSellerID, ItemID: itemID,
		Name: "gift", TriggerType: automation.TriggerBuyerReviewed, Enabled: true, Priority: 100, ConfigJSON: config,
		Actions: []db.AutomationActionInput{{ActionType: automation.ActionSendText, MessageTemplate: reviewGiftText, DelaySeconds: delaySeconds, Enabled: true, SortOrder: 1}}}); err != nil {
		t.Fatal(err)
	}
	// err 是开启自动评价的错误。
	if err := flow.store.AccountTasks.Upsert(flow.ctx, db.AccountTaskSettings{CookieID: dualSellerID, AutoRateEnabled: true, RateContent: "好买家", PolishTime: "09:00"}); err != nil {
		t.Fatal(err)
	}
	return giftScenario{dualFlow: flow, itemID: itemID}
}

// completedOrder 让一笔订单走完拍下、付款发货和确认收货，返回订单号。
func (s giftScenario) completedOrder() string {
	s.t.Helper()
	// orderID 是平台订单号。
	orderID := s.order(s.itemID, mtopsim.OrderInput{})
	s.gateway.PayOrder(orderID)
	s.deliver(dualSellerID, s.gateway.PaidEvent(orderID))
	s.gateway.ConfirmReceipt(orderID)
	s.deliver(dualSellerID, s.gateway.CompletedEvent(orderID))
	return orderID
}

// buyerReviews 让买家评价订单并把评价卡片投递给卖家。
func (s giftScenario) buyerReviews(orderID string) {
	s.t.Helper()
	s.gateway.BuyerRate(orderID)
	if // trigger 是评价卡片识别出的触发类型。
	trigger := s.deliver(dualSellerID, s.gateway.BuyerReviewedEvent(orderID)); trigger != automation.TriggerBuyerReviewed {
		s.t.Fatalf("评价卡片应被识别，got %q", trigger)
	}
}

// autoRate 执行一次卖家自动评价任务。
func (s giftScenario) autoRate() (automation.AccountTaskSummary, error) {
	return s.center.RunAccountTask(s.ctx, dualSellerID, automation.TaskAutoRate)
}

// gifts 返回卖家已发出的赠品条数。
func (s giftScenario) gifts() int {
	// total 是赠品消息计数。
	total := 0
	// text 是卖家发出的消息。
	for _, text := range s.senders[dualSellerID].texts() {
		if text == reviewGiftText {
			total++
		}
	}
	return total
}

// rateCalls 返回平台收到的评价请求数。
func (s giftScenario) rateCalls() int {
	// total 是评价接口调用计数。
	total := 0
	// call 是模拟平台记录的请求。
	for _, call := range s.gateway.Calls() {
		if call.API == mtopsim.APIRateCreate {
			total++
		}
	}
	return total
}

// TestReviewGiftUnaffectedByAutoRateOrder 验证无论卖家自动评价发生在买家评价之前还是之后，赠品都只发一次，评价接口每单一次。
func TestReviewGiftUnaffectedByAutoRateOrder(t *testing.T) {
	// s 是同时开启自动评价和评价赠品的环境。
	s := newGiftScenario(t, "{}", 0)
	// sellerFirst 是卖家先评价的订单。
	sellerFirst := s.completedOrder()
	// summary、err 是自动评价结果。
	summary, err := s.autoRate()
	if err != nil || summary.Success != 1 || s.gifts() != 0 {
		t.Fatalf("自动评价不应发赠品: %+v gifts=%d err=%v", summary, s.gifts(), err)
	}
	s.buyerReviews(sellerFirst)
	if s.gifts() != 1 {
		t.Fatalf("卖家先评价后赠品应发出: %v", s.senders[dualSellerID].texts())
	}
	// buyerFirst 是买家先评价的订单。
	buyerFirst := s.completedOrder()
	s.buyerReviews(buyerFirst)
	if summary, err = s.autoRate(); err != nil || summary.Success != 1 {
		t.Fatalf("买家先评价后仍应自动评价: %+v err=%v", summary, err)
	}
	if s.gifts() != 2 || s.rateCalls() != 2 {
		t.Fatalf("gifts=%d rateCalls=%d", s.gifts(), s.rateCalls())
	}
}

// TestReviewGiftSentWhileAutoRateRiskBlocked 验证自动评价触发风控时本批次立即终止，评价赠品不受影响。
func TestReviewGiftSentWhileAutoRateRiskBlocked(t *testing.T) {
	// s 是测试环境。
	s := newGiftScenario(t, "{}", 0)
	// first 是待评价订单之一。
	first := s.completedOrder()
	s.completedOrder()
	s.gateway.SetRiskControl(dualSellerID, true)
	// summary、err 是风控下的自动评价结果。
	summary, err := s.autoRate()
	if err == nil || summary.Failed != 1 || s.rateCalls() != 1 {
		t.Fatalf("风控应终止批次: %+v calls=%d err=%v", summary, s.rateCalls(), err)
	}
	// before 是评价事件前的平台请求数。
	before := len(s.gateway.Calls())
	s.buyerReviews(first)
	if s.gifts() != 1 || len(s.gateway.Calls()) != before {
		t.Fatalf("赠品不应受风控影响且不请求平台: gifts=%d calls=%v", s.gifts(), s.gateway.CallSequence()[before:])
	}
}

// TestDelayedReviewGiftRunsAfterAutoRate 验证带延时的赠品在期间执行过自动评价后，仍由生产调度器按时发出。
func TestDelayedReviewGiftRunsAfterAutoRate(t *testing.T) {
	// s 是赠品延时 1 秒的环境。
	s := newGiftScenario(t, "{}", 1)
	// orderID 是评价订单。
	orderID := s.completedOrder()
	s.buyerReviews(orderID)
	if s.gifts() != 0 {
		t.Fatal("延时赠品不应立即发送")
	}
	// err 是自动评价错误。
	if _, err := s.autoRate(); err != nil {
		t.Fatal(err)
	}
	// ctx、cancel 控制调度器生命周期。
	ctx, cancel := context.WithCancel(s.ctx)
	// scheduler 是生产调度器。
	scheduler := automation.NewScheduler(s.center)
	go scheduler.Run(ctx)
	// deadline 是等待延迟动作的最长时间。
	deadline := time.Now().Add(15 * time.Second)
	for s.gifts() == 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	scheduler.Wait()
	if s.gifts() != 1 {
		t.Fatalf("延时赠品应发出一次: %v", s.senders[dualSellerID].texts())
	}
}

// TestTenOrdersSameBuyerGiftLimit 验证同一买家一天 10 单：开启限制只发 1 份赠品且人工补发不受限，关闭时发 10 份。
func TestTenOrdersSameBuyerGiftLimit(t *testing.T) {
	// cases 列出开关配置与期望赠品数。
	for _, tc := range []struct {
		// name、config 是子测试名与规则配置。
		name, config string
		// want 是 10 单评价后的赠品数。
		want int
	}{{"开启限制", `{"buyer_daily_once":true}`, 1}, {"关闭限制", `{}`, 10}} {
		t.Run(tc.name, func(t *testing.T) {
			// s 是当前配置的环境。
			s := newGiftScenario(t, tc.config, 0)
			// orders 保存 10 笔已完成订单。
			orders := make([]string, 10)
			// index 是订单序号。
			for index := range orders {
				orders[index] = s.completedOrder()
			}
			// before 是评价事件前的平台请求数。
			before := len(s.gateway.Calls())
			// orderID 是当前评价订单。
			for _, orderID := range orders {
				s.buyerReviews(orderID)
				s.deliver(dualSellerID, s.gateway.BuyerReviewedEvent(orderID))
			}
			if s.gifts() != tc.want || len(s.gateway.Calls()) != before {
				t.Fatalf("gifts=%d want=%d calls=%v", s.gifts(), tc.want, s.gateway.CallSequence()[before:])
			}
			if tc.want != 1 {
				return
			}
			// service 是生产补发服务。
			service := orderapp.NewReviewGiftService(NewOrderRepository(s.store), reviewGiftE2ERuntime{
				runtime: NewOrderRuntime(s.store, NewOrderRuntimeHooks(nil, nil, s.center, nil, nil, nil), nil, nil),
			})
			// err 是被限制订单的人工补发错误。
			if _, err := service.SendReviewGift(s.ctx, s.userID, orders[1]); err != nil {
				t.Fatalf("人工补发应不受每日限制: %v", err)
			}
			if s.gifts() != 2 {
				t.Fatalf("补发后 gifts=%d", s.gifts())
			}
		})
	}
}
