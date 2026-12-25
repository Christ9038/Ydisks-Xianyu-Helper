package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// giftCard 创建归属管理员的文本卡密组；enabled 为 false 时模拟已停用的卡密组。
func (f reviewGiftFixture) giftCard(t *testing.T, id int64, content string, enabled bool) {
	t.Helper()
	// err 是卡密组写入错误。
	if _, err := f.store.DB.ExecContext(context.Background(), `INSERT INTO cards (id,name,type,text_content,enabled,user_id) VALUES (?,?,'text',?,?,?)`,
		id, content, content, enabled, f.adminID); err != nil {
		t.Fatal(err)
	}
}

// giftAction 返回一条按 color 规格发送 cardID 的赠品动作；color 为空表示不填规格，delay 单位为秒。
func giftAction(cardID int64, color string, delay int) db.AutomationActionInput {
	// config 是动作的规格配置；delay_override 使动作延时覆盖卡密默认延时。
	config := map[string]any{"delay_override": true}
	if color != "" {
		config["spec_name"], config["spec_value"] = "颜色", color
	}
	// raw 是配置 JSON，输入必定可编码。
	raw, _ := json.Marshal(config)
	return db.AutomationActionInput{ActionType: ActionSendCard, CardID: cardID, DeliveryCount: 1, DelaySeconds: delay, ConfigJSON: string(raw), Enabled: true}
}

// giftRule 为 itemID 创建评价赠品规则；itemID 为空表示全部商品。
func (f reviewGiftFixture) giftRule(t *testing.T, itemID, config string, actions ...db.AutomationActionInput) {
	t.Helper()
	// err 是规则创建错误。
	if _, err := f.store.Automation.Create(context.Background(), db.AutomationRuleInput{UserID: f.adminID, CookieID: "cid", ItemID: itemID,
		Name: "gift", TriggerType: TriggerBuyerReviewed, Enabled: true, ConfigJSON: config, Actions: actions}); err != nil {
		t.Fatal(err)
	}
}

// orderWithColor 写入已完成订单并设置颜色规格；color 为空表示订单没有规格信息。
func (f reviewGiftFixture) orderWithColor(t *testing.T, orderID, color string) *db.Order {
	t.Helper()
	// order 是写入后的订单快照。
	order := f.seedOrder(t, orderID, "cid", "completed", true)
	if color == "" {
		return order
	}
	// ctx 是订单写入上下文。
	ctx := context.Background()
	if err := f.store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{CookieID: "cid", SpecName: "颜色", SpecValue: color}); err != nil { // err 是规格写入错误。
		t.Fatal(err)
	}
	// updated、err 是补充规格后的订单及读取错误。
	updated, err := f.store.Orders.Get(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	return updated
}

// review 投递 orderID 的买家评价卡片任务。
func (f reviewGiftFixture) review(t *testing.T, orderID string) {
	t.Helper()
	// err 是事件处理错误。
	if err := f.center.HandleTask(context.Background(), Task{Source: "ws", OrderRole: OrderRoleSeller, AccountID: "cid", TriggerType: TriggerBuyerReviewed,
		OrderID: orderID, ItemID: "item-1", ChatID: "chat-1", BuyerID: "buyer-1"}); err != nil {
		t.Fatal(err)
	}
}

// count 返回 table 表的行数，table 只能是测试内的固定表名。
func (f reviewGiftFixture) count(t *testing.T, table string) int {
	t.Helper()
	// total 是行数。
	var total int
	if err := f.store.DB.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM "+table).Scan(&total); err != nil { // err 是查询错误。
		t.Fatal(err)
	}
	return total
}

// TestReviewGiftSendsOnlyMatchingSpecImmediately 验证不匹配规格的延时与停用卡密组都不会影响匹配的赠品。
func TestReviewGiftSendsOnlyMatchingSpecImmediately(t *testing.T) {
	// f 是评价赠品夹具。
	f := newReviewGiftFixture(t, false)
	f.giftCard(t, 71, "RED", false)
	f.giftCard(t, 72, "GREEN", true)
	f.giftCard(t, 73, "BLUE", true)
	f.giftRule(t, "item-1", "", giftAction(71, "红", 0), giftAction(72, "绿", 60), giftAction(73, "蓝", 0))
	f.orderWithColor(t, "o1", "蓝")
	f.review(t, "o1")
	if texts := f.sender.texts; fmt.Sprint(texts) != "[BLUE]" { // texts 是发给买家的消息。
		t.Fatalf("应立即只发送蓝色赠品: %v", texts)
	}
	if pending := f.count(t, "automation_pending_tasks"); pending != 0 { // pending 是延迟任务数。
		t.Fatalf("不匹配规格的延时不应入队: %d", pending)
	}
}

// TestReviewGiftSkipsUnmatchedSpecAndStaysResendable 验证没有对应赠品时不建运行、不占每日名额，补充规格后仍可补发。
func TestReviewGiftSkipsUnmatchedSpecAndStaysResendable(t *testing.T) {
	// name、tc 是用例名及其订单规格、规则规格和期望原因。
	for name, tc := range map[string]struct {
		// orderColor 是订单规格，ruleColor 是规则规格，reason 是期望原因。
		orderColor, ruleColor, reason string
	}{
		"规格不同":     {"蓝", "红", reasonGiftSpecMismatch},
		"订单缺少规格":   {"", "红", reasonGiftOrderSpecMissing},
		"商品规则未填规格": {"蓝", "", reasonGiftSpecMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			// f 是评价赠品夹具。
			f := newReviewGiftFixture(t, false)
			f.giftCard(t, 71, "GIFT", true)
			f.giftRule(t, "item-1", `{"buyer_daily_once":true}`, giftAction(71, tc.ruleColor, 0),
				db.AutomationActionInput{ActionType: ActionSendText, MessageTemplate: "赠品已送出", Enabled: true})
			// order 是没有对应赠品的订单。
			order := f.orderWithColor(t, "o1", tc.orderColor)
			// manualErr 是评价卡片到达前人工补发的错误。
			_, manualErr := f.center.ManualReviewGift(context.Background(), order)
			if !errors.Is(manualErr, ErrReviewGiftNotEligible) || !strings.Contains(manualErr.Error(), tc.reason) {
				t.Fatalf("人工补发应说明原因: %v", manualErr)
			}
			if at := f.reviewedAt(t, "o1"); at != "" { // at 是被拒绝的补发不应写入的评价时间。
				t.Fatalf("未补发时不应记录评价时间: %s", at)
			}
			f.review(t, "o1")
			if runs, claims := f.count(t, "automation_runs"), f.count(t, "automation_buyer_daily_claims"); len(f.sender.texts) != 0 || runs != 0 || claims != 0 { // runs、claims 是运行数和名额数。
				t.Fatalf("不应执行任何动作: texts=%v runs=%d claims=%d", f.sender.texts, runs, claims)
			}
			// reason 是规则日志中的最后一条跳过原因。
			var reason string
			if err := f.store.DB.QueryRowContext(context.Background(), `SELECT reason FROM automation_audit_events ORDER BY id DESC LIMIT 1`).Scan(&reason); err != nil || reason != tc.reason { // err 是审计读取错误。
				t.Fatalf("规则日志原因=%q err=%v", reason, err)
			}
			if tc.ruleColor == "" {
				return
			}
			// 订单规格修正为规则已有的规格后可以补发。
			order = f.orderWithColor(t, "o1", tc.ruleColor)
			if result, err := f.center.ManualReviewGift(context.Background(), order); err != nil || result.Started != 1 || len(f.sender.texts) != 2 { // result、err 是补发结果及错误。
				t.Fatalf("修正后应可补发: %+v err=%v texts=%v", result, err, f.sender.texts)
			}
		})
	}
}

// TestAccountGiftRuleIgnoresOrderSpec 验证适用于全部商品且未填规格的赠品规则对带规格的订单正常发送。
func TestAccountGiftRuleIgnoresOrderSpec(t *testing.T) {
	// f 是评价赠品夹具。
	f := newReviewGiftFixture(t, false)
	f.giftCard(t, 71, "GIFT", true)
	f.giftRule(t, "", "", giftAction(71, "", 0))
	f.orderWithColor(t, "o1", "蓝")
	f.review(t, "o1")
	f.review(t, "o1")
	if texts := f.sender.texts; fmt.Sprint(texts) != "[GIFT]" { // texts 是发给买家的消息。
		t.Fatalf("全部商品赠品应发送且只发送一次: %v", texts)
	}
}

// TestGiftCoversAllSpecsBoundaries 验证只有未限定商品、名称和规格的赠品规则才忽略订单规格。
func TestGiftCoversAllSpecsBoundaries(t *testing.T) {
	// blank、red 分别是未填规格和限定红色的动作。
	blank, red := db.AutomationAction{ActionType: ActionSendCard, Enabled: true, ConfigJSON: `{}`}, db.AutomationAction{ActionType: ActionSendCard, Enabled: true, ConfigJSON: `{"spec_name":"颜色","spec_value":"红"}`}
	// disabledRed 是已停用的限定规格动作，不参与判断。
	disabledRed := red
	disabledRed.Enabled = false
	// name、tc 是用例名及规则与期望。
	for name, tc := range map[string]struct {
		// rule 是待判断规则。
		rule db.AutomationRule
		// want 是期望结果。
		want bool
	}{
		"全部商品":   {db.AutomationRule{TriggerType: TriggerBuyerReviewed, Actions: []db.AutomationAction{blank, disabledRed}}, true},
		"指定商品":   {db.AutomationRule{TriggerType: TriggerBuyerReviewed, ItemID: "i", Actions: []db.AutomationAction{blank}}, false},
		"名称匹配":   {db.AutomationRule{TriggerType: TriggerBuyerReviewed, ConfigJSON: `{"product_match_mode":"name","product_name_keyword":"会员","product_spec_mode":"single"}`, Actions: []db.AutomationAction{blank}}, false},
		"混有规格动作": {db.AutomationRule{TriggerType: TriggerBuyerReviewed, Actions: []db.AutomationAction{blank, red}}, false},
		"动作配置损坏": {db.AutomationRule{TriggerType: TriggerBuyerReviewed, Actions: []db.AutomationAction{{ActionType: ActionSendCard, Enabled: true, ConfigJSON: `{`}}}, false},
		"付款规则":   {db.AutomationRule{TriggerType: TriggerOrderPaid, Actions: []db.AutomationAction{blank}}, false},
	} {
		if got := ruleAllowsAllItems(tc.rule, tc.rule.TriggerType); got != tc.want { // got 是实际判断。
			t.Errorf("%s: got=%v want=%v", name, got, tc.want)
		}
	}
	// textOnly 是只发文本的规则，规格不影响执行。
	textOnly := db.AutomationRule{TriggerType: TriggerBuyerReviewed, ItemID: "i", Actions: []db.AutomationAction{{ActionType: ActionSendText, Enabled: true}}}
	if reason := reviewGiftMismatchReason(Task{TriggerType: TriggerBuyerReviewed, SpecValue: "蓝"}, textOnly); reason != "" { // reason 应为空。
		t.Errorf("只发文本的规则不应跳过: %s", reason)
	}
}
