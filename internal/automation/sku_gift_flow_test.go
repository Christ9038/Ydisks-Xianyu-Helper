package automation

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// 本文件把“规格预制 → 建规则 → 按规格发货 → 确认收货 → 自动评价 → 评价赠品”串成完整流程测试。
// 平台请求全部发往进程内模拟器，账号、订单和卡密均为虚构；重点覆盖评价赠品与自动评价的先后、并发和互相影响。

// skuRow 是一个“颜色 × 时长”规格组合。
func skuRow(color, term string) mtopsim.ItemSKU {
	return mtopsim.ItemSKU{Properties: []mtopsim.Spec{{Name: "颜色", Value: color}, {Name: "时长", Value: term}}, PriceCents: 990, Quantity: 9}
}

// addSKUItem 在平台和本地同时创建多规格商品并返回商品 ID。
func (f *platformFlow) addSKUItem(rows ...mtopsim.ItemSKU) string {
	f.t.Helper()
	// itemID 是平台分配的商品 ID。
	itemID := f.gateway.AddItemWithSKUs(platformSellerID, "视频会员", rows)
	f.exec(`INSERT INTO item_info (cookie_id,item_id,item_title,is_multi_spec) VALUES (?,?,?,1)`, platformAccountID, itemID, "视频会员")
	return itemID
}

// fetchSpecs 用真实 MTOP 客户端读取一次商品规格，等价于规则编辑器选中商品后的预制请求。
func (f *platformFlow) fetchSpecs(itemID string) []mtop.ItemStockSKU {
	f.t.Helper()
	// detail、err 是商品编辑详情及读取错误。
	detail, err := f.gateway.Client().FetchItemEditDetail(f.scopedCtx(), f.gateway.Cookie(platformSellerID), itemID)
	if err != nil {
		f.t.Fatal(err)
	}
	return detail.SKUs
}

// specCard 返回按 sku 预制规格发送 cardID 的动作；delay 单位为秒，按“自定义延时”覆盖卡密默认延时。
func specCard(cardID int64, sku mtop.ItemStockSKU, delay int) db.AutomationActionInput {
	// raw 是规格配置 JSON，输入必定可编码。
	raw, _ := json.Marshal(map[string]any{"spec_name": sku.SpecName, "spec_value": sku.SpecValue, "delay_override": true})
	return db.AutomationActionInput{ActionType: ActionSendCard, CardID: cardID, DeliveryCount: 1, DelaySeconds: delay, ConfigJSON: string(raw)}
}

// enableAutoRate 开启账号自动评价。
func (f *platformFlow) enableAutoRate() {
	f.t.Helper()
	// err 是账号任务配置写入错误。
	if err := f.store.AccountTasks.Upsert(f.ctx, db.AccountTaskSettings{CookieID: platformAccountID, AutoRateEnabled: true, RateContent: "感谢支持"}); err != nil {
		f.t.Fatal(err)
	}
}

// completeOrder 走完付款、发货与确认收货，返回订单号；specs 是买家选择的规格。
func (f *platformFlow) completeOrder(itemID string, specs ...mtopsim.Spec) string {
	f.t.Helper()
	// orderID 是平台订单号。
	orderID := f.placePaidOrder(mtopsim.OrderInput{ItemID: itemID, Specs: specs})
	f.mustDeliver(f.gateway.PaidEvent(orderID), TriggerOrderPaid)
	f.gateway.ConfirmReceipt(orderID)
	f.mustDeliver(f.gateway.CompletedEvent(orderID), TriggerOrderCompleted)
	return orderID
}

// buyerReview 模拟买家评价并投递评价卡片。
func (f *platformFlow) buyerReview(orderID string) {
	f.t.Helper()
	f.gateway.BuyerRate(orderID)
	f.mustDeliver(f.gateway.BuyerReviewedEvent(orderID), TriggerBuyerReviewed)
}

// giftTexts 返回已发出的赠品消息，赠品内容统一以 GIFT 开头。
func (f *platformFlow) giftTexts() []string {
	// gifts 是按发送顺序保存的赠品消息。
	gifts := []string{}
	// text 是一条已发送消息。
	for _, text := range f.sender.texts() {
		if strings.HasPrefix(text, "GIFT") {
			gifts = append(gifts, text)
		}
	}
	return gifts
}

// wantGifts 断言已发出的赠品与期望完全一致。
func (f *platformFlow) wantGifts(want ...string) {
	f.t.Helper()
	if got := f.giftTexts(); fmt.Sprint(got) != fmt.Sprint(want) { // got 是实际赠品。
		f.t.Fatalf("赠品应为 %v，实际 %v", want, got)
	}
}

// runDeferred 把全部延迟任务调到已到期并执行一轮领取，等价于延时结束后的调度扫描。
func (f *platformFlow) runDeferred() {
	f.t.Helper()
	f.exec(`UPDATE automation_pending_tasks SET due_at=0`)
	// err 是延迟任务收口错误。
	if err := NewScheduler(f.center).runDeferredTasks(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

// newGiftFlow 创建已配好发货与赠品规则的双规格商品：红色月卡赠 GIFT-RED，蓝色年卡赠 GIFT-BLUE；giftDelay 是蓝色赠品延时秒数。
func newGiftFlow(t *testing.T, giftDelay int) (*platformFlow, string) {
	t.Helper()
	// flow 是独立的平台流程环境。
	flow := newPlatformFlow(t)
	// itemID 是双规格商品。
	itemID := flow.addSKUItem(skuRow("红色", "月卡"), skuRow("蓝色", "年卡"))
	// skus 是平台返回的预制规格。
	skus := flow.fetchSpecs(itemID)
	flow.addTextCard(51, "卡号 RED")
	flow.addTextCard(52, "卡号 BLUE")
	flow.addTextCard(61, "GIFT-RED")
	flow.addTextCard(62, "GIFT-BLUE")
	flow.addRule(itemID, TriggerOrderPaid, specCard(51, skus[0], 0), specCard(52, skus[1], 0))
	flow.addRule(itemID, TriggerBuyerReviewed, specCard(61, skus[0], 60), specCard(62, skus[1], giftDelay))
	flow.enableAutoRate()
	return flow, itemID
}

// blueYear 是“蓝色；年卡”订单规格。
var blueYear = []mtopsim.Spec{{Name: "颜色", Value: "蓝色"}, {Name: "时长", Value: "年卡"}}

// TestSKUPrefillFlowDeliversEverySpec 验证预制规格建出的规则对每个规格、两种维度顺序都发出对应卡密，且只读取一次商品规格。
func TestSKUPrefillFlowDeliversEverySpec(t *testing.T) {
	// flow 是独立的平台流程环境。
	flow := newPlatformFlow(t)
	// rows 是商品的全部规格组合。
	rows := []mtopsim.ItemSKU{skuRow("红色", "月卡"), skuRow("红色", "年卡"), skuRow("蓝色", "月卡"), skuRow("蓝色", "年卡")}
	// itemID 是多规格商品。
	itemID := flow.addSKUItem(rows...)
	// skus 是平台返回的预制规格。
	skus := flow.fetchSpecs(itemID)
	if calls := flow.gateway.CallCount(mtopsim.APIItemEditDetail); len(skus) != len(rows) || calls != 1 { // calls 是商品详情请求次数。
		t.Fatalf("应一次读出全部规格: skus=%+v calls=%d", skus, calls)
	}
	// actions 是逐规格预制的发卡动作。
	actions := make([]db.AutomationActionInput, 0, len(skus))
	// index、sku 是规格位置和规格。
	for index, sku := range skus {
		flow.addTextCard(int64(70+index), "卡号 "+sku.SpecValue)
		actions = append(actions, specCard(int64(70+index), sku, 0))
	}
	flow.addRule(itemID, TriggerOrderPaid, actions...)
	// index、row 是规格位置和规格组合。
	for index, row := range rows {
		// reversed 与 row.Properties 规格相同但维度顺序相反。
		reversed := []mtopsim.Spec{row.Properties[1], row.Properties[0]}
		// specs 是当前订单的规格写法。
		for _, specs := range [][]mtopsim.Spec{row.Properties, reversed} {
			// before 是处理前的消息数。
			before := len(flow.sender.messages)
			// orderID 是当前规格的已付款订单。
			orderID := flow.placePaidOrder(mtopsim.OrderInput{ItemID: itemID, Specs: specs})
			flow.mustDeliver(flow.gateway.PaidEvent(orderID), TriggerOrderPaid)
			// sent 是本单发出的消息。
			sent := flow.sender.texts()[before:]
			if fmt.Sprint(sent) != fmt.Sprint([]string{"卡号 " + skus[index].SpecValue}) || flow.gateway.Order(orderID).Status != mtopsim.OrderShipped {
				t.Fatalf("规格 %v 发货不正确: %v", specs, sent)
			}
		}
	}
}

// TestSKUPrefillFlowSkippedSpecIsNotShipped 验证保存时跳过的规格不发卡、不确认发货。
func TestSKUPrefillFlowSkippedSpecIsNotShipped(t *testing.T) {
	// flow 是独立的平台流程环境。
	flow := newPlatformFlow(t)
	// itemID 是双规格商品。
	itemID := flow.addSKUItem(skuRow("红色", "月卡"), skuRow("蓝色", "年卡"))
	flow.addTextCard(51, "卡号 RED")
	flow.addRule(itemID, TriggerOrderPaid, specCard(51, flow.fetchSpecs(itemID)[0], 0))
	// orderID 是购买了未配置规格的订单。
	orderID := flow.placePaidOrder(mtopsim.OrderInput{ItemID: itemID, Specs: blueYear})
	// err 是处理结果；未匹配规格必须报告失败而不是成功。
	if _, err := flow.deliver(flow.gateway.PaidEvent(orderID)); err == nil {
		t.Fatal("未配置规格应报告失败")
	}
	if len(flow.sender.messages) != 0 || flow.gateway.CallCount(mtopsim.APIConsign) != 0 {
		t.Fatalf("未配置规格不得发货: %v", flow.sender.texts())
	}
}

// TestGiftAndAutoRateOrder 验证无论卖家先自动评价还是买家先评价，赠品都按规格只发一次，自动评价也只执行一次。
func TestGiftAndAutoRateOrder(t *testing.T) {
	// name、sellerFirst 是用例名及卖家是否先评价。
	for name, sellerFirst := range map[string]bool{"卖家先自动评价": true, "买家先评价": false} {
		t.Run(name, func(t *testing.T) {
			// flow、itemID 是平台环境和双规格商品。
			flow, itemID := newGiftFlow(t, 0)
			// orderID 是蓝色年卡订单。
			orderID := flow.completeOrder(itemID, blueYear...)
			if !sellerFirst {
				flow.buyerReview(orderID)
			}
			flow.center.scanAccountTasks(flow.ctx)
			if !flow.gateway.Order(orderID).SellerRated {
				t.Fatal("自动评价未执行")
			}
			if sellerFirst {
				flow.wantGifts()
				flow.buyerReview(orderID)
			}
			// 重复卡片与下一轮扫描都不得重复动作。
			flow.buyerReview(orderID)
			flow.center.scanAccountTasks(flow.ctx)
			flow.wantGifts("GIFT-BLUE")
			if calls := flow.gateway.CallCount(mtopsim.APIRateCreate); calls != 1 { // calls 是评价请求次数。
				t.Fatalf("自动评价应只请求一次: %d", calls)
			}
		})
	}
}

// TestGiftSurvivesAutoRateFailure 验证自动评价遇到风控、登录失效或 Token 过期后，即时与延时赠品仍能发出且不因赠品请求平台。
func TestGiftSurvivesAutoRateFailure(t *testing.T) {
	// name、breakPlatform 是用例名及制造平台故障的操作。
	for name, breakPlatform := range map[string]func(*mtopsim.Gateway){
		"触发风控":     func(g *mtopsim.Gateway) { g.SetRiskControl(platformSellerID, true) },
		"登录失效":     func(g *mtopsim.Gateway) { g.ExpireSession(platformSellerID) },
		"Token 过期": func(g *mtopsim.Gateway) { g.ExpireToken(platformSellerID) },
	} {
		// delay 是赠品延时秒数，0 表示即时发送。
		for _, delay := range []int{0, 30} {
			t.Run(fmt.Sprintf("%s延时%d秒", name, delay), func(t *testing.T) {
				// flow、itemID 是平台环境和双规格商品。
				flow, itemID := newGiftFlow(t, delay)
				// orderID 是蓝色年卡订单。
				orderID := flow.completeOrder(itemID, blueYear...)
				breakPlatform(flow.gateway)
				flow.gateway.ResetCalls()
				flow.center.scanAccountTasks(flow.ctx)
				if flow.gateway.CallCount(mtopsim.APIRateCreate) == 0 {
					t.Fatal("用例前提不成立：自动评价没有请求平台")
				}
				flow.gateway.ResetCalls()
				flow.buyerReview(orderID)
				if delay > 0 {
					flow.wantGifts()
					flow.runDeferred()
				}
				flow.wantGifts("GIFT-BLUE")
				if calls := flow.gateway.CallCount(); calls != 0 { // calls 是赠品流程产生的平台请求数。
					t.Fatalf("赠品不应请求平台: %v", flow.gateway.CallSequence())
				}
			})
		}
	}
}

// TestGiftDuringAutoRateRound 验证自动评价整轮执行期间到达的评价卡片能立即发出赠品；配合 -race 检查并发安全。
func TestGiftDuringAutoRateRound(t *testing.T) {
	// flow、itemID 是平台环境和双规格商品。
	flow, itemID := newGiftFlow(t, 0)
	// orders 是待自动评价的订单。
	orders := make([]string, 0, 3)
	for len(orders) < 3 {
		orders = append(orders, flow.completeOrder(itemID, blueYear...))
	}
	// done 在自动评价扫描结束时关闭，由扫描 goroutine 关闭。
	done := make(chan struct{})
	go func() {
		defer close(done)
		flow.center.scanAccountTasks(flow.ctx)
	}()
	// orderID 是评价期间收到买家评价的订单。
	for _, orderID := range orders {
		flow.buyerReview(orderID)
	}
	<-done
	flow.wantGifts("GIFT-BLUE", "GIFT-BLUE", "GIFT-BLUE")
	// orderID 是应已被自动评价的订单。
	for _, orderID := range orders {
		if !flow.gateway.Order(orderID).SellerRated {
			t.Fatalf("订单 %s 未自动评价", orderID)
		}
	}
}

// TestAccountGiftFlowForSpecOrder 验证“全部商品”且未填规格的赠品规则在自动评价之后仍对带规格订单发送。
func TestAccountGiftFlowForSpecOrder(t *testing.T) {
	// flow 是独立的平台流程环境。
	flow := newPlatformFlow(t)
	// itemID 是双规格商品。
	itemID := flow.addSKUItem(skuRow("红色", "月卡"), skuRow("蓝色", "年卡"))
	flow.addTextCard(52, "卡号 BLUE")
	flow.addTextCard(60, "GIFT-ALL")
	flow.addRule(itemID, TriggerOrderPaid, specCard(52, flow.fetchSpecs(itemID)[1], 0))
	flow.addRule("", TriggerBuyerReviewed, db.AutomationActionInput{ActionType: ActionSendCard, CardID: 60, DeliveryCount: 1})
	flow.enableAutoRate()
	// orderID 是带规格的已完成订单。
	orderID := flow.completeOrder(itemID, blueYear...)
	flow.center.scanAccountTasks(flow.ctx)
	flow.buyerReview(orderID)
	flow.wantGifts("GIFT-ALL")
}

// TestGiftMissingSpecThenResend 验证规格没有对应赠品时不发送，补充规则后可人工补发一次，之后的重复卡片不再发送。
func TestGiftMissingSpecThenResend(t *testing.T) {
	// flow、itemID 是平台环境和双规格商品。
	flow, itemID := newGiftFlow(t, 0)
	// orderID 是蓝色年卡订单。
	orderID := flow.completeOrder(itemID, blueYear...)
	flow.exec(`UPDATE automation_rule_actions SET enabled=0 WHERE card_id=62`)
	flow.center.scanAccountTasks(flow.ctx)
	flow.buyerReview(orderID)
	flow.wantGifts()
	// err 是没有对应赠品时的补发结果。
	if _, err := flow.center.ManualReviewGift(flow.ctx, flow.localOrder(orderID)); !errors.Is(err, ErrReviewGiftNotEligible) {
		t.Fatalf("没有对应赠品应提示不满足条件: %v", err)
	}
	flow.exec(`UPDATE automation_rule_actions SET enabled=1 WHERE card_id=62`)
	if result, err := flow.center.ManualReviewGift(flow.ctx, flow.localOrder(orderID)); err != nil || result.Started != 1 { // result、err 是补发结果及错误。
		t.Fatalf("补充后应可补发: %+v err=%v", result, err)
	}
	flow.buyerReview(orderID)
	flow.wantGifts("GIFT-BLUE")
}

// ratingCard 构造与平台交易卡片同结构的评价卡片：businessKey 为业务键，scene 为键中的场景码。
func ratingCard(order mtopsim.Order, title, taskName, scene, businessKey string) map[string]any {
	// encode 把内嵌对象编码为 JSON 字符串，输入均可编码。
	encode := func(value any) string {
		// raw 是编码结果。
		raw, _ := json.Marshal(value)
		return string(raw)
	}
	// card 是交易卡片正文，跳转链接携带订单号和卖家角色。
	card := encode(map[string]any{"contentType": 26, "dxCard": map[string]any{"item": map[string]any{"main": map[string]any{
		"exContent": map[string]any{"title": title, "button": map[string]any{"text": "去评价"}},
		"targetUrl": "fleamarket://order_detail?id=" + order.ID + "&role=Seller",
	}}}})
	return map[string]any{"1": map[string]any{
		"2": order.ChatID + "@goofish",
		"6": map[string]any{"1": 101, "3": map[string]any{"2": "[" + title + "]", "4": 26, "5": card}},
		"10": map[string]any{
			"bizTag": encode(map[string]any{"taskName": taskName}), "reminderContent": "[" + title + "]", "reminderTitle": title, "senderUserId": order.BuyerID,
			"extJson": encode(map[string]any{"msgArg1": "MsgCard", "contentType": "26", "updateKey": order.ChatID + ":" + order.ID + ":" + scene + ":" + businessKey + ":26"}),
		},
	}}
}

// TestRatingCardShapes 验证完整结构的买家评价卡片触发赠品，而卖家自己的评价卡片（自动评价后产生）不触发。
func TestRatingCardShapes(t *testing.T) {
	// flow、itemID 是平台环境和双规格商品。
	flow, itemID := newGiftFlow(t, 0)
	// order 是蓝色年卡订单的平台事实。
	order := flow.gateway.Order(flow.completeOrder(itemID, blueYear...))
	flow.center.scanAccountTasks(flow.ctx)
	if trigger, err := flow.deliver(ratingCard(order, "我完成了评价", "", "11", "SELLER_RATE_BUYER")); trigger != "" || err != nil { // trigger、err 是卖家评价卡片的识别结果。
		t.Fatalf("卖家评价卡片不得触发自动化: %q err=%v", trigger, err)
	}
	flow.wantGifts()
	flow.mustDeliver(ratingCard(order, "我完成了评价", "期待评价_卖家", "10", "BUYER_RATE_SELLER"), TriggerBuyerReviewed)
	flow.wantGifts("GIFT-BLUE")
}
