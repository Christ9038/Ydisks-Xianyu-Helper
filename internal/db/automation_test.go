package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// --- automation.go ---

// makeAutomationRule 帮助构造一条规则输入。
func makeAutomationRule(cid string, uid int64, itemID, trigger string, enabled bool, priority int, actions ...AutomationActionInput) AutomationRuleInput {
	return AutomationRuleInput{
		UserID: uid, CookieID: cid, ItemID: itemID, Name: "rule-" + trigger,
		TriggerType: trigger, Enabled: enabled, Priority: priority,
		Actions: actions,
	}
}

// TestAutomation_ListForUserAndActions ListForUser + Actions 路径。
func TestAutomation_ListForUserAndActions(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)

	// 建一张卡券，动作里引用它。
	cardID, _ := s.Cards.Create(ctx, &CardFull{Name: "卡密", Type: "text", TextContent: "C", Enabled: true, UserID: uid})

	// ruleID、err 用于本次流程后续判断的规则ID、err
	ruleID, err := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i1", "paid", true, 100,
		AutomationActionInput{ActionType: "send_card", CardID: cardID, DeliveryCount: 2, Enabled: true, SortOrder: 1},
		AutomationActionInput{ActionType: "send_msg", MessageTemplate: "hi", Enabled: false, SortOrder: 2},
	))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// ListForUser 应返回该规则 + 关联 item_title。
	// 先建 item_info 以验证 LEFT JOIN 取到 title。
	s.Items.Upsert(ctx, &ItemInfoRow{CookieID: cid, ItemID: "i1", ItemTitle: "商品1"})

	// rules、err 用于本次流程后续判断的rules、err
	rules, err := s.Automation.ListForUser(ctx, uid)
	if err != nil {
		t.Fatalf("ListForUser: %v", err)
	}
	if len(rules) != 1 {
		t.Fatalf("ListForUser len=%d want 1", len(rules))
	}
	// r 用于本次流程后续判断的r
	r := rules[0]
	if r.ID != ruleID || r.CookieID != cid || r.ItemID != "i1" || r.ItemTitle != "商品1" || !r.Enabled {
		t.Fatalf("rule 字段: %#v", r)
	}
	if len(r.Actions) != 2 {
		t.Fatalf("actions len=%d want 2", len(r.Actions))
	}
	// 动作按 sort_order 升序。
	if r.Actions[0].ActionType != "send_card" || r.Actions[0].CardID != cardID || r.Actions[0].CardName != "卡密" ||
		r.Actions[0].DeliveryCount != 2 || !r.Actions[0].Enabled {
		t.Fatalf("action[0]: %#v", r.Actions[0])
	}
	if r.Actions[1].ActionType != "send_msg" || r.Actions[1].Enabled {
		t.Fatalf("action[1]: %#v", r.Actions[1])
	}

	// Actions 单独查询。
	acts, err := s.Automation.Actions(ctx, ruleID)
	if err != nil {
		t.Fatalf("Actions: %v", err)
	}
	if len(acts) != 2 || acts[0].CardName != "卡密" {
		t.Fatalf("Actions: %#v", acts)
	}
	// 不存在的规则 → 空切片，不报错。
	none, err := s.Automation.Actions(ctx, 99999)
	if err != nil || len(none) != 0 {
		t.Fatalf("Actions 不存在规则: %#v err=%v", none, err)
	}
}

// TestAutomationDeliveryProofIsEncryptedAndRestored 验证确认发货凭证会加密落库并能在运行恢复时解密。
func TestAutomationDeliveryProofIsEncryptedAndRestored(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "automation-proof-test-key")
	// store、cleanup 保存启用数据密钥的测试数据库及清理函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 保存本测试共用的上下文。
	ctx := context.Background()
	// userID、cookieID 保存创建自动化运行所需的账号归属。
	userID, cookieID := seedAccount(t, store)
	// ruleID、err 保存测试规则创建结果。
	ruleID, err := store.Automation.Create(ctx, makeAutomationRule(cookieID, userID, "proof-item", "paid", true, 1))
	if err != nil {
		t.Fatal(err)
	}
	// runID、started、err 保存运行幂等创建结果。
	runID, started, err := store.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: cookieID, TriggerType: "paid", TriggerKey: "proof-key"})
	if err != nil || !started {
		t.Fatalf("start=%v err=%v", started, err)
	}
	// run、err 保存新建运行的当前检查点。
	run, err := store.Automation.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	// err 保存动作检查点占用错误。
	if _, err := store.Automation.StartRunAction(ctx, runID, run.AttemptCount, 0, time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	// proof 保存不会写入延迟任务或日志的确认发货凭证。
	proof := AutomationDeliveryProof{
		TradeText: "TEST-CARD-CONTENT",
		PicList:   []string{"https://example.invalid/card.png"},
		Messages:  []AutomationDeliveryMessage{{Kind: "text", Content: "TEST-CARD-CONTENT"}, {Kind: "image", Content: "https://example.invalid/card.png"}},
	}
	// err 保存凭证和动作游标原子推进错误。
	if err := store.Automation.AdvanceRunAction(ctx, AutomationRunActionAdvance{RunID: runID, Attempt: run.AttemptCount, Cursor: 0, SentDelta: 1, DeliveryProof: &proof}); err != nil {
		t.Fatal(err)
	}
	// rawProof 保存数据库原始字段，用于确认启用数据密钥时不存在卡密明文。
	var rawProof string
	// err 保存数据库原始凭证读取错误。
	if err := store.DB.QueryRowContext(ctx, `SELECT delivery_proof FROM automation_runs WHERE id=?`, runID).Scan(&rawProof); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rawProof, proof.TradeText) || !strings.HasPrefix(rawProof, encryptedValuePrefix) {
		t.Fatal("automation delivery proof was not encrypted at rest")
	}
	// restored、err 保存重读后的凭证，模拟延迟任务或服务重启恢复。
	restored, err := store.Automation.GetRun(ctx, runID)
	if err != nil || restored.DeliveryProof.TradeText != proof.TradeText || len(restored.DeliveryProof.PicList) != 1 || len(restored.DeliveryProof.Messages) != 2 || restored.DeliveryProof.Messages[0].Content != "TEST-CARD-CONTENT" {
		t.Fatalf("restored proof mismatch: err=%v", err)
	}
}

// TestAutomationDeliveryProofWithoutConfiguredKeyFailsClosed 验证未配置持久化密钥时发货凭证写入被安全阻断。
func TestAutomationDeliveryProofWithoutConfiguredKeyFailsClosed(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "")
	// store、cleanup 保存无数据密钥的隔离测试数据库及清理函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 保存本测试共用的上下文。
	ctx := context.Background()
	// userID、cookieID 保存创建自动化运行所需的账号归属。
	userID, cookieID := seedAccount(t, store)
	// ruleID、err 保存测试规则创建结果。
	ruleID, err := store.Automation.Create(ctx, makeAutomationRule(cookieID, userID, "proof-no-key-item", "paid", true, 1))
	if err != nil {
		t.Fatal(err)
	}
	// runID、started、err 保存运行幂等创建结果。
	runID, started, err := store.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: cookieID, TriggerType: "paid", TriggerKey: "proof-no-key"})
	if err != nil || !started {
		t.Fatalf("start=%v err=%v", started, err)
	}
	// run、err 保存新建运行的当前检查点。
	run, err := store.Automation.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	// err 保存动作检查点占用错误。
	if _, err := store.Automation.StartRunAction(ctx, runID, run.AttemptCount, 0, time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	// proof 保存需要保护的确认发货凭证。
	proof := AutomationDeliveryProof{TradeText: "NO-KEY-CARD", PicList: []string{"https://example.invalid/no-key.png"}}
	// advanceErr 保存无持久化密钥时拒绝推进检查点的结果。
	advanceErr := store.Automation.AdvanceRunAction(ctx, AutomationRunActionAdvance{RunID: runID, Attempt: run.AttemptCount, Cursor: 0, SentDelta: 1, DeliveryProof: &proof})
	if advanceErr == nil || !strings.Contains(advanceErr.Error(), "持久化数据密钥") {
		t.Fatalf("无持久化密钥时应拒绝写入: %v", advanceErr)
	}
	// rawProof 保存数据库中的原始凭证字段，确认失败路径没有留下明文。
	var rawProof string
	// scanErr 保存无环境密钥路径读取原始凭证字段的错误。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT delivery_proof FROM automation_runs WHERE id=?`, runID).Scan(&rawProof); scanErr != nil {
		t.Fatal(scanErr)
	}
	if rawProof != "" {
		t.Fatalf("失败路径不应写入发货凭证: %q", rawProof)
	}
}

// TestAutomation_MatchPriority 商品精确规则优先于账号级规则；enabled=false 不匹配。
func TestAutomation_MatchPriority(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)

	// 账号级规则（item_id 空），priority=200。
	_, err := s.Automation.Create(ctx, AutomationRuleInput{
		UserID: uid, CookieID: cid, ItemID: "", Name: "account-rule",
		TriggerType: "paid", Enabled: true, Priority: 200,
		Actions: []AutomationActionInput{{ActionType: "send_msg", Enabled: true}},
	})
	if err != nil {
		t.Fatalf("Create account rule: %v", err)
	}
	// 商品级规则（item_id=i1），priority=100。
	itemRuleID, err := s.Automation.Create(ctx, AutomationRuleInput{
		UserID: uid, CookieID: cid, ItemID: "i1", Name: "item-rule",
		TriggerType: "paid", Enabled: true, Priority: 100,
		Actions: []AutomationActionInput{{ActionType: "send_card", Enabled: true}},
	})
	if err != nil {
		t.Fatalf("Create item rule: %v", err)
	}
	// 禁用规则，不应被匹配。
	_, err = s.Automation.Create(ctx, AutomationRuleInput{
		UserID: uid, CookieID: cid, ItemID: "i1", Name: "disabled-rule",
		TriggerType: "paid", Enabled: false, Priority: 50,
		Actions: []AutomationActionInput{{ActionType: "send_card", Enabled: true}},
	})
	if err != nil {
		t.Fatalf("Create disabled rule: %v", err)
	}

	// matched、err 用于本次流程后续判断的matched、err
	matched, err := s.Automation.Match(ctx, cid, "i1", "paid")
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if len(matched) != 1 {
		t.Fatalf("Match len=%d want 1（商品级存在时不叠加账号级）", len(matched))
	}
	// 商品级规则应排第一（CASE WHEN item_id=? THEN 0 ELSE 1 END）。
	if matched[0].ID != itemRuleID {
		t.Fatalf("Match 顺序: first id=%d want item rule %d", matched[0].ID, itemRuleID)
	}
	// fallback、err 用于本次流程后续判断的fallback、err
	fallback, err := s.Automation.Match(ctx, cid, "other-item", "paid")
	if err != nil || len(fallback) != 1 || fallback[0].ItemID != "" {
		t.Fatalf("无商品级规则时应回退账号级: %#v err=%v", fallback, err)
	}

	// 不匹配的 trigger_type → 空。
	none, err := s.Automation.Match(ctx, cid, "i1", "shipped")
	if err != nil || len(none) != 0 {
		t.Fatalf("shipped 不应匹配: %#v err=%v", none, err)
	}
}

// TestAutomationMatchReturnsOnlyHighestPriorityRule 封装Test自动化MatchReturnsOnlyHighest优先级规则业务协调。
func TestAutomationMatchReturnsOnlyHighestPriorityRule(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	// first、err 用于本次流程后续判断的first、err
	first, err := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i1", "paid", true, 50))
	if err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	_, err := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i1", "paid", true, 100)); err != nil {
		t.Fatal(err)
	}
	// matched、err 用于本次流程后续判断的matched、err
	matched, err := s.Automation.Match(ctx, cid, "i1", "paid")
	if err != nil || len(matched) != 1 || matched[0].ID != first {
		t.Fatalf("matched=%+v err=%v", matched, err)
	}
}

// TestAutomation_UpdateDelete Update 替换动作 + Delete 路径。
func TestAutomation_UpdateDelete(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	// cardID、cardErr 保存规则动作引用的卡密组及创建错误，用于验证规则删除后引用被级联清理。
	cardID, cardErr := s.Cards.Create(ctx, &CardFull{Name: "规则引用卡密", Type: "text", TextContent: "C", Enabled: true, UserID: uid})
	if cardErr != nil {
		t.Fatalf("Create card: %v", cardErr)
	}

	// ruleID、err 用于本次流程后续判断的规则ID、err
	ruleID, err := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i1", "paid", true, 100,
		AutomationActionInput{ActionType: "send_card", CardID: cardID, Enabled: true},
	))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// Update：改 item_id + 替换动作为两条。
	if err := s.Automation.Update(ctx, uid, ruleID, AutomationRuleInput{
		UserID: uid, CookieID: cid, ItemID: "i2", Name: "rule-updated",
		TriggerType: "shipped", Enabled: false, Priority: 50,
		Actions: []AutomationActionInput{
			{ActionType: "send_msg", MessageTemplate: "x", Enabled: true, SortOrder: 1},
			{ActionType: "send_card", CardID: cardID, Enabled: true, SortOrder: 2},
		},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	// rules 用于本次流程后续判断的规则列表
	rules, _ := s.Automation.ListForUser(ctx, uid)
	if len(rules) != 1 {
		t.Fatalf("Update 后 len=%d want 1", len(rules))
	}
	// r 用于本次流程后续判断的r
	r := rules[0]
	if r.ItemID != "i2" || r.TriggerType != "shipped" || r.Enabled || r.Priority != 50 || len(r.Actions) != 2 {
		t.Fatalf("Update 后字段: %#v", r)
	}

	// Update 不存在的规则 → ErrNotFound。
	err = s.Automation.Update(ctx, uid, 99999, AutomationRuleInput{CookieID: cid, Name: "x", TriggerType: "paid"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update 不存在应 ErrNotFound, got %v", err)
	}

	// Delete。
	if // err 用于本次流程后续判断的err
	err := s.Automation.Delete(ctx, uid, ruleID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	rules, _ = s.Automation.ListForUser(ctx, uid)
	if len(rules) != 0 {
		t.Fatalf("Delete 后 len=%d want 0", len(rules))
	}
	// ruleCount、actionCount 保存物理删除后规则及其动作的剩余数量。
	var ruleCount, actionCount int
	if // err 用于本次流程后续判断的err
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_rules WHERE id=?`, ruleID).Scan(&ruleCount); err != nil {
		t.Fatalf("物理删除后查询规则失败: %v", err)
	}
	// err 表示物理删除后查询规则动作数量的数据库错误。
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_rule_actions WHERE rule_id=?`, ruleID).Scan(&actionCount); err != nil {
		t.Fatalf("物理删除后查询规则动作失败: %v", err)
	}
	if ruleCount != 0 || actionCount != 0 {
		t.Fatalf("规则或动作未物理删除: rule_count=%d action_count=%d", ruleCount, actionCount)
	}
	// err 表示规则删除后再次删除卡密组的数据库错误。
	if err := s.Cards.Delete(ctx, cardID); err != nil {
		t.Fatalf("规则物理删除后卡密仍无法删除: %v", err)
	}
	// legacyRuleID、legacyRuleErr 保存历史逻辑删除规则，用于验证新删除语义能够清理旧残留数据。
	legacyRuleID, legacyRuleErr := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i4", "paid", true, 100))
	if legacyRuleErr != nil {
		t.Fatalf("Create legacy rule: %v", legacyRuleErr)
	}
	if _, legacyRuleErr = s.DB.ExecContext(ctx, `UPDATE automation_rules SET deleted_at=CURRENT_TIMESTAMP, enabled=0 WHERE id=?`, legacyRuleID); legacyRuleErr != nil {
		t.Fatalf("mark legacy rule deleted: %v", legacyRuleErr)
	}
	if legacyRuleErr = s.Automation.Delete(ctx, uid, legacyRuleID); legacyRuleErr != nil {
		t.Fatalf("delete legacy logical rule: %v", legacyRuleErr)
	}
	// 重复 Delete → ErrNotFound。
	if err := s.Automation.Delete(ctx, uid, ruleID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("重复 Delete 应 ErrNotFound, got %v", err)
	}
	// 跨用户 Delete → ErrNotFound（隔离校验）。
	otherID, _ := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i3", "paid", true, 100))
	if // err 用于本次流程后续判断的err
	err := s.Automation.Delete(ctx, uid+999, otherID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨用户 Delete 应 ErrNotFound, got %v", err)
	}
}

// TestAutomation_MarkOrderEventTime 白名单字段 + 非法字段拒绝。
func TestAutomation_MarkOrderEventTime(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// cid 用于本次流程后续判断的cid
	_, cid := seedAccount(t, s)
	s.Orders.Upsert(ctx, "o1", OrderUpsertOpts{ItemID: "i1", BuyerID: "b1", CookieID: cid})

	// 白名单字段全部能更新。
	for _, f := range []string{"paid_at", "shipped_at", "completed_at", "buyer_reviewed_at", "last_review_request_at"} {
		if // err 用于本次流程后续判断的err
		err := s.Automation.MarkOrderEventTime(ctx, "o1", f); err != nil {
			t.Fatalf("MarkOrderEventTime(%s): %v", f, err)
		}
	}
	// originalPaidAt 用于本次流程后续判断的originalPaidAt
	const originalPaidAt = "2020-01-02 03:04:05"
	if // err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE orders SET paid_at=? WHERE order_id='o1'`, originalPaidAt); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.MarkOrderEventTime(ctx, "o1", "paid_at"); err != nil {
		t.Fatal(err)
	}
	// paidAt 用于本次流程后续判断的paidAt
	var paidAt string
	if // err 用于本次流程后续判断的err
	err := s.DB.QueryRowContext(ctx, `SELECT paid_at FROM orders WHERE order_id='o1'`).Scan(&paidAt); err != nil || paidAt != originalPaidAt {
		t.Fatalf("event timestamp overwritten: %q err=%v", paidAt, err)
	}
	// 非法字段拒绝。
	err := s.Automation.MarkOrderEventTime(ctx, "o1", "order_status")
	if err == nil || !strings.Contains(err.Error(), "不允许") {
		t.Fatalf("非法字段应拒绝, got %v", err)
	}
	err = s.Automation.MarkOrderEventTime(ctx, "o1", "created_at")
	if err == nil || !strings.Contains(err.Error(), "不允许") {
		t.Fatalf("非法字段应拒绝, got %v", err)
	}
}

// TestAutomation_IncrementReviewRequest + DueReviewRequestOrders。
// TestAutomation_ReviewRequest 封装Test自动化Review请求业务协调。
func TestAutomation_ReviewRequest(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	if // err 用于本次流程后续判断的err
	_, err := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "", "review_missing_timeout", true, 100,
		AutomationActionInput{ActionType: "send_text", MessageTemplate: "review", Enabled: true})); err != nil {
		t.Fatal(err)
	}

	// 建一条已发货、有 chat_id、未评价的订单 → 应被 DueReviewRequestOrders 取到。
	s.Orders.Upsert(ctx, "o1", OrderUpsertOpts{
		ItemID: "i1", BuyerID: "b1", CookieID: cid,
		ChatID: "chat1", OrderStatus: "shipped",
		SystemShipped: boolPtr(true),
	})
	// 标记 paid_at（用 MarkOrderEventTime，顺带覆盖该函数）。
	s.Automation.MarkOrderEventTime(ctx, "o1", "paid_at")

	// IncrementReviewRequest。
	if // err 用于本次流程后续判断的err
	err := s.Automation.IncrementReviewRequest(ctx, "o1"); err != nil {
		t.Fatalf("IncrementReviewRequest: %v", err)
	}
	// got 用于本次流程后续判断的got
	got, _ := s.Orders.Get(ctx, "o1")
	if got.ReviewRequestCount != 1 {
		t.Fatalf("ReviewRequestCount=%d want 1", got.ReviewRequestCount)
	}
	if got.LastReviewRequestAt == "" {
		t.Fatal("LastReviewRequestAt 应非空")
	}
	// 再加一次 → 2。
	s.Automation.IncrementReviewRequest(ctx, "o1")
	got, _ = s.Orders.Get(ctx, "o1")
	if got.ReviewRequestCount != 2 {
		t.Fatalf("ReviewRequestCount=%d want 2", got.ReviewRequestCount)
	}

	// DueReviewRequestOrders 应返回该订单。
	due, err := s.Automation.DueReviewRequestOrders(ctx, 100)
	if err != nil {
		t.Fatalf("DueReviewRequestOrders: %v", err)
	}
	if len(due) != 1 || due[0].OrderID != "o1" {
		t.Fatalf("due=%#v", due)
	}
	// 有退款的订单不再求评价。
	if refundErr := s.Orders.Upsert(ctx, "o2", OrderUpsertOpts{ItemID: "i1", BuyerID: "b2", CookieID: cid, ChatID: "chat2", OrderStatus: "completed", SystemShipped: boolPtr(true), HasRefund: true}); refundErr != nil { // refundErr 是退款订单写入错误。
		t.Fatal(refundErr)
	}
	if due, err = s.Automation.DueReviewRequestOrders(ctx, 100); err != nil || len(due) != 1 {
		t.Fatalf("退款订单不应进入求评价候选: due=%#v err=%v", due, err)
	}
	// 标记已评价后不应再出现。
	s.Automation.MarkOrderEventTime(ctx, "o1", "buyer_reviewed_at")
	due, _ = s.Automation.DueReviewRequestOrders(ctx, 100)
	if len(due) != 0 {
		t.Fatalf("已评价后 due len=%d want 0", len(due))
	}

	// limit<=0 → 默认 200。
	due, _ = s.Automation.DueReviewRequestOrders(ctx, 0)
	// 仍应为 0（已评价）。
	if len(due) != 0 {
		t.Fatalf("limit<=0 due len=%d want 0", len(due))
	}
}

// TestAutomation_CreatePriorityDefault priority<=0 时默认 100。
func TestAutomation_CreatePriorityDefault(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)

	// priority=0 → 应被改为 100。
	ruleID, err := s.Automation.Create(ctx, AutomationRuleInput{
		UserID: uid, CookieID: cid, ItemID: "i1", Name: "r",
		TriggerType: "paid", Enabled: true, Priority: 0,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	// rules 用于本次流程后续判断的规则列表
	rules, _ := s.Automation.ListForUser(ctx, uid)
	if len(rules) != 1 || rules[0].ID != ruleID || rules[0].Priority != 100 {
		t.Fatalf("priority 默认值: %#v", rules[0])
	}
}

// TestAutomation_TryStartRunPostgresBranch 占位：SQLite 走 LastInsertId 分支。
// 这里验证 SQLite 下 id 单调递增、FinishRun 后状态。
// TestAutomation_TryStartRunAndFinishRun 封装Test自动化Try开始运行AndFinish运行业务协调。
func TestAutomation_TryStartRunAndFinishRun(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)

	// ruleID 用于本次流程后续判断的规则ID
	ruleID, _ := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i1", "paid", true, 100,
		AutomationActionInput{ActionType: "send_card", Enabled: true},
	))
	// run 用于本次流程后续判断的运行
	run := AutomationRun{
		RuleID: ruleID, CookieID: cid, ItemID: "i1", OrderID: "o1",
		TriggerType: "paid", TriggerKey: "paid:o1",
		RawEventJSON: `{"a":1}`, // 合法 JSON，验证 validJSON 透传
	}
	// id、started、err 用于本次流程后续判断的id、started、err
	id, started, err := s.Automation.TryStartRun(ctx, run)
	if err != nil || !started || id == 0 {
		t.Fatalf("TryStartRun: id=%d started=%v err=%v", id, started, err)
	}
	// FinishRun。
	if // err 用于本次流程后续判断的err
	err := s.Automation.FinishRun(ctx, id, 1, "done", 1, ""); err != nil {
		t.Fatalf("FinishRun: %v", err)
	}
}

// TestAutomationRecoverDefinitelyUnsentReviewRun 封装Test自动化RecoverDefinitelyUnsentReview运行业务协调。
func TestAutomationRecoverDefinitelyUnsentReviewRun(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// userID、cookieID 用于本次流程后续判断的用户ID、cookieID
	userID, cookieID := seedAccount(t, s)
	// ruleID、err 用于本次流程后续判断的规则ID、err
	ruleID, err := s.Automation.Create(ctx, AutomationRuleInput{
		UserID: userID, CookieID: cookieID, Name: "review", TriggerType: "review_missing_timeout", Enabled: true,
		Actions: []AutomationActionInput{{ActionType: "send_text", MessageTemplate: "review", Enabled: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// runID、started、err 用于本次流程后续判断的运行ID、started、err
	runID, started, err := s.Automation.TryStartRun(ctx, AutomationRun{
		RuleID: ruleID, CookieID: cookieID, OrderID: "legacy-ws", TriggerType: "review_missing_timeout",
		TriggerKey: "review_missing_timeout:legacy-ws:1", RawEventJSON: `{}`,
	})
	if err != nil || !started {
		t.Fatalf("TryStartRun: started=%v err=%v", started, err)
	}
	if // err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_runs
		SET status='needs_review',sent_count=0,action_started=1,
		    error_message='自动化动作结果需要人工核对: 账号当前没有可用 WebSocket 连接'
		WHERE id=?`, runID); err != nil {
		t.Fatal(err)
	}
	// recovered、err 用于本次流程后续判断的recovered、err
	recovered, err := s.Automation.RecoverDefinitelyUnsentReviewRuns(ctx)
	if err != nil || recovered != 1 {
		t.Fatalf("RecoverDefinitelyUnsentReviewRuns=%d err=%v", recovered, err)
	}
	// run、err 用于本次流程后续判断的run、err
	run, err := s.Automation.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "failed" || run.ActionStarted || run.NextRetryAt != 0 {
		t.Fatalf("恢复结果异常: %+v", run)
	}
}

// TestAutomation_TryStartRunRecoversStaleAndUnsentFailedRuns 封装Test自动化Try开始运行RecoversStaleAndUnsent失败运行记录业务协调。
func TestAutomation_TryStartRunRecoversStaleAndUnsentFailedRuns(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	// ruleID 用于本次流程后续判断的规则ID
	ruleID, _ := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i1", "paid", true, 100))
	// run 用于本次流程后续判断的运行
	run := AutomationRun{
		RuleID: ruleID, CookieID: cid, ItemID: "i1", OrderID: "o-retry",
		TriggerType: "paid", TriggerKey: "paid:o-retry",
	}
	// id、started、err 用于本次流程后续判断的id、started、err
	id, started, err := s.Automation.TryStartRun(ctx, run)
	if err != nil || !started {
		t.Fatalf("first start: id=%d started=%v err=%v", id, started, err)
	}
	if _, started, err = s.Automation.TryStartRun(ctx, run); err != nil || started {
		t.Fatalf("active lease must deduplicate: started=%v err=%v", started, err)
	}
	if // err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_runs SET lease_expires_at=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	// recoveredID、started、err 用于本次流程后续判断的recoveredID、started、err
	recoveredID, started, err := s.Automation.TryStartRun(ctx, run)
	if err != nil || !started || recoveredID != id {
		t.Fatalf("legacy/stale running row should recover: id=%d started=%v err=%v", recoveredID, started, err)
	}
	// recoveredRun、err 用于本次流程后续判断的recoveredRun、err
	recoveredRun, err := s.Automation.GetRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.FinishRun(ctx, id, recoveredRun.AttemptCount, "failed", 0, "temporary"); err != nil {
		t.Fatal(err)
	}
	if _, started, err = s.Automation.TryStartRun(ctx, run); err != nil || started {
		t.Fatalf("failed run must honor retry delay: started=%v err=%v", started, err)
	}
	if // err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_runs SET next_retry_at=0 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if _, started, err = s.Automation.TryStartRun(ctx, run); err != nil || !started {
		t.Fatalf("unsent failed run should retry: started=%v err=%v", started, err)
	}
	// retriedRun、err 用于本次流程后续判断的retriedRun、err
	retriedRun, err := s.Automation.GetRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.FinishRun(ctx, id, retriedRun.AttemptCount, "failed", 1, "partial"); err != nil {
		t.Fatal(err)
	}
	if _, started, err = s.Automation.TryStartRun(ctx, run); err != nil || started {
		t.Fatalf("partially sent run must never retry automatically: started=%v err=%v", started, err)
	}
}

// TestAutomation_NoRetryFailureIsNotRecovered 验证明确不可重试的外部失败不会因零发送量重新入队。
func TestAutomation_NoRetryFailureIsNotRecovered(t *testing.T) {
	// s、cleanup 是本测试使用的临时 SQLite 数据库及清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试数据库操作使用的非取消上下文。
	ctx := context.Background()
	// userID、cookieID 是规则所属用户和账号标识。
	userID, cookieID := seedAccount(t, s)
	// ruleID 是用于创建自动化运行的规则标识。
	ruleID, err := s.Automation.Create(ctx, makeAutomationRule(cookieID, userID, "i-no-retry", "paid", true, 100))
	if err != nil {
		t.Fatal(err)
	}
	// runID、started 是新建运行记录的标识和启动结果。
	runID, started, err := s.Automation.TryStartRun(ctx, AutomationRun{
		RuleID: ruleID, CookieID: cookieID, OrderID: "order-no-retry", TriggerType: "paid", TriggerKey: "paid:order-no-retry",
	})
	if err != nil || !started {
		t.Fatalf("TryStartRun: id=%d started=%v err=%v", runID, started, err)
	}
	// run 是当前运行的尝试信息。
	run, err := s.Automation.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	// err 表示完成不可重试运行的持久化错误。
	if err := s.Automation.FinishRun(ctx, runID, run.AttemptCount, "failed", 0, NoRetryErrorPrefix+": HTTP 400"); err != nil {
		t.Fatal(err)
	}
	// err 表示清除退避时间测试数据的 SQL 错误。
	if _, err := s.DB.ExecContext(ctx, `UPDATE automation_runs SET next_retry_at=0 WHERE id=?`, runID); err != nil {
		t.Fatal(err)
	}
	// recoveredStarted 表示清除退避时间后是否错误地重新启动了不可重试运行。
	_, recoveredStarted, err := s.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: cookieID, OrderID: "order-no-retry", TriggerType: "paid", TriggerKey: "paid:order-no-retry"})
	if err != nil {
		t.Fatal(err)
	}
	if recoveredStarted {
		t.Fatal("不可重试失败不应被自动恢复")
	}
}

// TestAutomationRunAttemptFencesStaleWorker 封装Test自动化运行尝试次数FencesStale工作器业务协调。
func TestAutomationRunAttemptFencesStaleWorker(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	// ruleID、err 用于本次流程后续判断的规则ID、err
	ruleID, err := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "i1", "paid", true, 100,
		AutomationActionInput{ActionType: "send_text", MessageTemplate: "x", Enabled: true}))
	if err != nil {
		t.Fatal(err)
	}
	// runID、started、err 用于本次流程后续判断的运行ID、started、err
	runID, started, err := s.Automation.TryStartRun(ctx, AutomationRun{
		RuleID: ruleID, CookieID: cid, TriggerType: "paid", TriggerKey: "attempt-fence", LeaseExpiresAt: 1,
	})
	if err != nil || !started {
		t.Fatalf("start=%v err=%v", started, err)
	}
	// stale、err 用于本次流程后续判断的stale、err
	stale, err := s.Automation.GetRun(ctx, runID)
	if err != nil || stale.AttemptCount != 1 {
		t.Fatalf("stale run=%+v err=%v", stale, err)
	}
	if // err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_runs SET lease_expires_at=0 WHERE id=?`, runID); err != nil {
		t.Fatal(err)
	}
	// claimed、err 用于本次流程后续判断的claimed、err
	claimed, err := s.Automation.ClaimRecoveryRun(ctx, runID, time.Now().UTC().Add(time.Minute).Unix())
	if err != nil || !claimed {
		t.Fatalf("claim recovery=%v err=%v", claimed, err)
	}
	// current、err 用于本次流程后续判断的current、err
	current, err := s.Automation.GetRun(ctx, runID)
	if err != nil || current.AttemptCount != 2 {
		t.Fatalf("current run=%+v err=%v", current, err)
	}
	if // ok、err 用于本次流程后续判断的ok、err
	ok, err := s.Automation.StartRunAction(ctx, runID, stale.AttemptCount, 0, time.Now().Add(time.Minute).Unix()); err != nil || ok {
		t.Fatalf("stale worker must not start action: ok=%v err=%v", ok, err)
	}
	if // ok、err 用于本次流程后续判断的ok、err
	ok, err := s.Automation.StartRunAction(ctx, runID, current.AttemptCount, 0, time.Now().Add(time.Minute).Unix()); err != nil || !ok {
		t.Fatalf("current worker start: ok=%v err=%v", ok, err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.FinishRun(ctx, runID, stale.AttemptCount, "failed", 0, "stale"); !errors.Is(err, ErrAutomationRunLeaseLost) {
		t.Fatalf("stale finish err=%v", err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.QuarantineRun(ctx, runID, stale.AttemptCount, "stale"); !errors.Is(err, ErrAutomationRunLeaseLost) {
		t.Fatalf("stale quarantine err=%v", err)
	}
	// afterStale、err 用于本次流程后续判断的afterStale、err
	afterStale, err := s.Automation.GetRun(ctx, runID)
	if err != nil || afterStale.Status != "running" || !afterStale.ActionStarted || afterStale.AttemptCount != current.AttemptCount {
		t.Fatalf("stale worker changed current run: %+v err=%v", afterStale, err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.AdvanceRunAction(ctx, AutomationRunActionAdvance{RunID: runID, Attempt: current.AttemptCount, Cursor: 0, SentDelta: 1}); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.FinishRun(ctx, runID, current.AttemptCount, "success", 1, ""); err != nil {
		t.Fatal(err)
	}
}

// TestPostponeRecoveryRunCannotOverwriteNewOwnerLease 封装TestPostponeRecovery运行CannotOverwriteNew所有者Lease业务协调。
func TestPostponeRecoveryRunCannotOverwriteNewOwnerLease(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	// ruleID 用于本次流程后续判断的规则ID
	ruleID, _ := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "item", "paid", true, 0))
	// runID、started、err 用于本次流程后续判断的运行ID、started、err
	runID, started, err := s.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: cid, TriggerType: "paid", TriggerKey: "postpone-fence"})
	if err != nil || !started {
		t.Fatalf("start run: id=%d started=%v err=%v", runID, started, err)
	}
	// stale、err 用于本次流程后续判断的stale、err
	stale, err := s.Automation.GetRun(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_runs SET lease_expires_at=0 WHERE id=?`, runID); err != nil {
		t.Fatal(err)
	}
	// newLease 用于本次流程后续判断的newLease
	newLease := time.Now().UTC().Add(5 * time.Minute).Unix()
	// claimed、err 用于本次流程后续判断的claimed、err
	claimed, err := s.Automation.ClaimRecoveryRun(ctx, runID, newLease)
	if err != nil || !claimed {
		t.Fatalf("claim=%v err=%v", claimed, err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.PostponeRecoveryRun(ctx, runID, stale.AttemptCount, time.Now().UTC().Add(time.Minute).Unix()); !errors.Is(err, ErrAutomationRunLeaseLost) {
		t.Fatalf("stale postpone err=%v want lease lost", err)
	}
	// current、err 用于本次流程后续判断的current、err
	current, err := s.Automation.GetRun(ctx, runID)
	if err != nil || current.LeaseExpiresAt != newLease {
		t.Fatalf("new owner lease was overwritten: run=%+v err=%v", current, err)
	}
}

// TestValidJSON validJSON 的非法 JSON 兜底为 {}。
func TestValidJSON(t *testing.T) {
	if // got 用于本次流程后续判断的got
	got := validJSON(""); got != "{}" {
		t.Errorf("validJSON('')=%q want {}", got)
	}
	if // got 用于本次流程后续判断的got
	got := validJSON("not json"); got != "{}" {
		t.Errorf("validJSON('not json')=%q want {}", got)
	}
	if // got 用于本次流程后续判断的got
	got := validJSON(`{"x":1}`); got != `{"x":1}` {
		t.Errorf("validJSON 合法 JSON 应原样: %q", got)
	}
}

// TestAutomationIssuesCanBeListedAndResolved 封装Test自动化问题列表CanBeListedAndResolved业务协调。
func TestAutomationIssuesCanBeListedAndResolved(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	// ruleID、err 用于本次流程后续判断的规则ID、err
	ruleID, err := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "", "buyer_reviewed", true, 100,
		AutomationActionInput{ActionType: "send_text", MessageTemplate: "x", Enabled: true}))
	if err != nil {
		t.Fatal(err)
	}
	// runID、started、err 用于本次流程后续判断的运行ID、started、err
	runID, started, err := s.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: cid, OrderID: "issue-order",
		TriggerType: "buyer_reviewed", TriggerKey: "issue-key", RawEventJSON: `{"AccountID":"cid","ActionPlan":[{"ActionType":"send_text"}]}`, LeaseExpiresAt: 1})
	if err != nil || !started {
		t.Fatalf("start=%v err=%v", started, err)
	}
	if // ok、err 用于本次流程后续判断的ok、err
	ok, err := s.Automation.StartRunAction(ctx, runID, 1, 0, 1); err != nil || !ok {
		t.Fatalf("action start=%v err=%v", ok, err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.QuarantineRunResult(ctx, runID, 1, 1, "unknown"); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.DeferTask(ctx, DeferredAutomationTask{TaskKey: "dead", CookieID: cid, TriggerType: "buyer_reviewed", TaskJSON: `{}`, DueAt: 0}); err != nil {
		t.Fatal(err)
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE automation_pending_tasks SET status='dead_letter',attempt_count=5,error_message='bad' WHERE task_key='dead'`)
	// runs、tasks、err 用于本次流程后续判断的runs、tasks、err
	runs, tasks, err := s.Automation.ListIssues(ctx, uid)
	if err != nil || len(runs) != 1 || len(tasks) != 1 {
		t.Fatalf("runs=%+v tasks=%+v err=%v", runs, tasks, err)
	}
	if runs[0].IssueKind != "external_result_unknown" || !containsString(runs[0].AllowedResolutions, "continue") {
		t.Fatalf("unexpected issue policy: %+v", runs[0])
	}
	if containsString(runs[0].AllowedResolutions, "retry") {
		t.Fatalf("unknown external result must not allow retry: %+v", runs[0])
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.ResolveRunIssue(ctx, uid, runID, "retry"); err == nil {
		t.Fatal("unknown external result must reject retry")
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.ResolveRunIssue(ctx, uid, runID, "continue"); err != nil {
		t.Fatal(err)
	}
	// run 用于本次流程后续判断的运行
	run, _ := s.Automation.GetRun(ctx, runID)
	if run.Status != "running" || run.ActionStarted || run.ActionCursor != 1 {
		t.Fatalf("resolved run=%+v", run)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.PostponeRecoveryRun(ctx, runID, run.AttemptCount, 4102444800); err != nil {
		t.Fatal(err)
	}
	// due、err 用于本次流程后续判断的due、err
	due, err := s.Automation.DueRecoveryRuns(ctx, 10)
	if err != nil || len(due) != 0 {
		t.Fatalf("postponed run must leave the due queue: %+v err=%v", due, err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.ResolveDeferredIssue(ctx, uid, tasks[0].ID, true); err != nil {
		t.Fatal(err)
	}
	// status 用于本次流程后续判断的状态
	var status string
	// attempts 用于本次流程后续判断的尝试次数
	var attempts int
	if // err 用于本次流程后续判断的err
	err := s.DB.QueryRowContext(ctx, `SELECT status,attempt_count FROM automation_pending_tasks WHERE id=?`, tasks[0].ID).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != "pending" || attempts != 0 {
		t.Fatalf("status=%s attempts=%d", status, attempts)
	}
}

// TestAutomationUnknownDeliveryResultBlocksContinueAndCancelClearsProof 验证未知发卡结果不会进入空凭证确认流程。
func TestAutomationUnknownDeliveryResultBlocksContinueAndCancelClearsProof(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "unknown-delivery-policy-test-key")
	// store、cleanup 保存未知发货恢复策略测试数据库及清理函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 保存本测试共用的数据库上下文。
	ctx := context.Background()
	// userID、cookieID 保存运行归属账号及其登录凭证标识。
	userID, cookieID := seedAccount(t, store)
	// ruleID、ruleErr 保存包含发卡和确认动作的冻结规则。
	ruleID, ruleErr := store.Automation.Create(ctx, AutomationRuleInput{
		UserID: userID, CookieID: cookieID, ItemID: "unknown-delivery-item", Name: "unknown-delivery-rule",
		TriggerType: "paid", Enabled: true, Actions: []AutomationActionInput{
			{ActionType: "send_card", Enabled: true, SortOrder: 1},
			{ActionType: "confirm_shipment", Enabled: true, SortOrder: 2},
		},
	})
	if ruleErr != nil {
		t.Fatal(ruleErr)
	}
	// rawSnapshot 保存运行创建时冻结的动作计划，供人工恢复策略判断当前动作与后续确认动作。
	rawSnapshot := `{"AccountID":"` + cookieID + `","ActionPlan":[{"ActionType":"send_card"},{"ActionType":"confirm_shipment"}]}`
	// runID、started、startErr 保存未知外部结果运行的创建结果。
	runID, started, startErr := store.Automation.TryStartRun(ctx, AutomationRun{
		RuleID: ruleID, CookieID: cookieID, OrderID: "unknown-delivery-order", TriggerType: "paid",
		TriggerKey: "unknown-delivery-key", RawEventJSON: rawSnapshot,
	})
	if startErr != nil || !started {
		t.Fatalf("start=%v err=%v", started, startErr)
	}
	// run、getErr 保存动作启动前的运行租约代次。
	run, getErr := store.Automation.GetRun(ctx, runID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	// actionStarted、actionStartErr 保存未知发卡动作的租约启动结果。
	if actionStarted, actionStartErr := store.Automation.StartRunAction(ctx, runID, run.AttemptCount, 0, time.Now().Add(time.Minute).Unix()); actionStartErr != nil || !actionStarted {
		t.Fatalf("action start=%v err=%v", actionStarted, actionStartErr)
	}
	// quarantineErr 保存将未知发卡动作隔离到人工核对状态的错误。
	if quarantineErr := store.Automation.QuarantineRun(ctx, runID, run.AttemptCount, "外部发卡结果未知"); quarantineErr != nil {
		t.Fatal(quarantineErr)
	}
	// issueRuns、issueErr 保存人工核对面板看到的运行策略。
	issueRuns, _, issueErr := store.Automation.ListIssues(ctx, userID)
	if issueErr != nil || len(issueRuns) != 1 {
		t.Fatalf("issues=%+v err=%v", issueRuns, issueErr)
	}
	if containsString(issueRuns[0].AllowedResolutions, "continue") || containsString(issueRuns[0].AllowedResolutions, "retry") || !containsString(issueRuns[0].AllowedResolutions, "cancel") {
		t.Fatalf("未知发卡且后续确认时策略错误: %+v", issueRuns[0])
	}
	// continueErr 保存被策略拒绝的继续处理结果。
	if continueErr := store.Automation.ResolveRunIssue(ctx, userID, runID, "continue"); continueErr == nil {
		t.Fatal("未知发卡且后续确认时不应允许 continue")
	}
	// quarantined、readErr 保存拒绝继续后的运行，确保人工选择尚未改变状态。
	quarantined, readErr := store.Automation.GetRun(ctx, runID)
	if readErr != nil || quarantined.Status != "needs_review" || quarantined.ActionCursor != 0 {
		t.Fatalf("拒绝 continue 后运行异常: run=%+v err=%v", quarantined, readErr)
	}
	// cancelResolutionErr 保存取消运行并清除凭证的处理错误。
	if cancelResolutionErr := store.Automation.ResolveRunIssue(ctx, userID, runID, "cancel"); cancelResolutionErr != nil {
		t.Fatal(cancelResolutionErr)
	}
	// canceled、cancelReadErr 保存取消后的运行，确认终态不残留发货凭证。
	canceled, cancelReadErr := store.Automation.GetRun(ctx, runID)
	if cancelReadErr != nil || canceled.Status != "canceled" || canceled.DeliveryProof.TradeText != "" || len(canceled.DeliveryProof.PicList) != 0 {
		t.Fatalf("取消后运行或凭证异常: run=%+v err=%v", canceled, cancelReadErr)
	}
}

// TestAutomationQuarantinePreservesDeliveryProofUntilCancel 验证人工核对期间凭证保留且取消时清除。
func TestAutomationQuarantinePreservesDeliveryProofUntilCancel(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "quarantine-proof-test-key")
	// store、cleanup 保存人工核对凭证生命周期测试数据库及清理函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 保存本测试共用的数据库上下文。
	ctx := context.Background()
	// userID、cookieID 保存运行归属账号及其登录凭证标识。
	userID, cookieID := seedAccount(t, store)
	// ruleID、ruleErr 保存包含发卡和确认动作的规则。
	ruleID, ruleErr := store.Automation.Create(ctx, AutomationRuleInput{
		UserID: userID, CookieID: cookieID, ItemID: "quarantine-proof-item", Name: "quarantine-proof-rule",
		TriggerType: "paid", Enabled: true, Actions: []AutomationActionInput{
			{ActionType: "send_card", Enabled: true, SortOrder: 1},
			{ActionType: "confirm_shipment", Enabled: true, SortOrder: 2},
		},
	})
	if ruleErr != nil {
		t.Fatal(ruleErr)
	}
	// runID、started、startErr 保存待确认发货运行的创建结果。
	runID, started, startErr := store.Automation.TryStartRun(ctx, AutomationRun{
		RuleID: ruleID, CookieID: cookieID, OrderID: "quarantine-proof-order", TriggerType: "paid",
		TriggerKey: "quarantine-proof-key", RawEventJSON: `{"AccountID":"` + cookieID + `","ActionPlan":[{"ActionType":"send_card"},{"ActionType":"confirm_shipment"}]}`,
	})
	if startErr != nil || !started {
		t.Fatalf("start=%v err=%v", started, startErr)
	}
	// run、getErr 保存动作检查点读取结果。
	run, getErr := store.Automation.GetRun(ctx, runID)
	if getErr != nil {
		t.Fatal(getErr)
	}
	// sendActionStarted、sendActionStartErr 保存发送动作租约启动结果。
	if sendActionStarted, sendActionStartErr := store.Automation.StartRunAction(ctx, runID, run.AttemptCount, 0, time.Now().Add(time.Minute).Unix()); sendActionStartErr != nil || !sendActionStarted {
		t.Fatalf("send action start=%v err=%v", sendActionStarted, sendActionStartErr)
	}
	// proof 保存发送动作成功后等待确认发货的凭证。
	proof := AutomationDeliveryProof{TradeText: "KNOWN-CARD", PicList: []string{"https://example.invalid/known.png"}}
	// advanceErr 保存发送动作凭证检查点写入错误。
	if advanceErr := store.Automation.AdvanceRunAction(ctx, AutomationRunActionAdvance{
		RunID: runID, Attempt: run.AttemptCount, Cursor: 0, SentDelta: 1, DeliveryProof: &proof,
	}); advanceErr != nil {
		t.Fatal(advanceErr)
	}
	// advanced、advanceErr 保存进入确认动作后的检查点。
	advanced, advanceErr := store.Automation.GetRun(ctx, runID)
	if advanceErr != nil {
		t.Fatal(advanceErr)
	}
	// confirmActionStarted、confirmActionStartErr 保存确认发货动作租约启动结果。
	if confirmActionStarted, confirmActionStartErr := store.Automation.StartRunAction(ctx, runID, advanced.AttemptCount, 1, time.Now().Add(time.Minute).Unix()); confirmActionStartErr != nil || !confirmActionStarted {
		t.Fatalf("confirm action start=%v err=%v", confirmActionStarted, confirmActionStartErr)
	}
	// resultQuarantineErr 保存确认发货结果未知时的人工隔离错误。
	if resultQuarantineErr := store.Automation.QuarantineRunResultWithProof(ctx, runID, advanced.AttemptCount, 1, "确认发货结果未知", &proof); resultQuarantineErr != nil {
		t.Fatal(resultQuarantineErr)
	}
	// quarantined、readErr 保存隔离后的运行和凭证，确认人工处理期间凭证仍可恢复。
	quarantined, readErr := store.Automation.GetRun(ctx, runID)
	if readErr != nil || quarantined.Status != "needs_review" || !quarantined.ActionStarted || quarantined.DeliveryProof.TradeText != proof.TradeText || len(quarantined.DeliveryProof.PicList) != 1 {
		t.Fatalf("隔离后凭证异常: run=%+v err=%v", quarantined, readErr)
	}
	// cancelResolutionErr 保存确认发货未知运行的取消处理错误。
	if cancelResolutionErr := store.Automation.ResolveRunIssue(ctx, userID, runID, "cancel"); cancelResolutionErr != nil {
		t.Fatal(cancelResolutionErr)
	}
	// canceled、cancelErr 保存取消后的运行，验证取消路径清除所有凭证。
	canceled, cancelErr := store.Automation.GetRun(ctx, runID)
	if cancelErr != nil || canceled.Status != "canceled" || canceled.DeliveryProof.TradeText != "" || len(canceled.DeliveryProof.PicList) != 0 {
		t.Fatalf("取消后凭证未清除: run=%+v err=%v", canceled, cancelErr)
	}
}

// TestInvalidAutomationSnapshotCanOnlyBeCanceled 封装TestInvalid自动化SnapshotCanOnlyBeCanceled业务协调。
func TestInvalidAutomationSnapshotCanOnlyBeCanceled(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	// ruleID、err 用于本次流程后续判断的规则ID、err
	ruleID, err := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "", "buyer_reviewed", true, 100,
		AutomationActionInput{ActionType: "send_text", MessageTemplate: "x", Enabled: true}))
	if err != nil {
		t.Fatal(err)
	}
	// runID、started、err 用于本次流程后续判断的运行ID、started、err
	runID, started, err := s.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: cid,
		TriggerType: "buyer_reviewed", TriggerKey: "invalid-snapshot", RawEventJSON: `{}`, LeaseExpiresAt: 1})
	if err != nil || !started {
		t.Fatalf("start=%v err=%v", started, err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.QuarantineRun(ctx, runID, 1, "历史运行数据无法安全解析，已移入人工检查"); err != nil {
		t.Fatal(err)
	}
	// runs、err 用于本次流程后续判断的runs、err
	runs, _, err := s.Automation.ListIssues(ctx, uid)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if runs[0].IssueKind != "invalid_snapshot" || len(runs[0].AllowedResolutions) != 1 || runs[0].AllowedResolutions[0] != "cancel" {
		t.Fatalf("policy=%+v", runs[0])
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.ResolveRunIssue(ctx, uid, runID, "retry"); err == nil {
		t.Fatal("invalid snapshot must reject retry")
	}
	// run 用于本次流程后续判断的运行
	run, _ := s.Automation.GetRun(ctx, runID)
	if run.Status != "needs_review" {
		t.Fatalf("rejected resolution changed run: %+v", run)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.ResolveRunIssue(ctx, uid, runID, "cancel"); err != nil {
		t.Fatal(err)
	}
}

// TestAutomationIssuePolicyForDisabledRuleRequiresReenableBeforeRetry 封装Test自动化问题PolicyForDisabled规则RequiresReenableBefore重试业务协调。
func TestAutomationIssuePolicyForDisabledRuleRequiresReenableBeforeRetry(t *testing.T) {
	// rawBytes、err 用于本次流程后续判断的原始Bytes、err
	rawBytes, err := json.Marshal(struct{ AccountID string }{AccountID: "acc1"})
	if err != nil {
		t.Fatal(err)
	}
	// raw 用于本次流程后续判断的原始
	raw := string(rawBytes)
	// kind、allowed 用于本次流程后续判断的kind、allowed
	kind, allowed := automationIssuePolicy(raw, false, 0, false, 0, "自动化规则不存在或已停用，无法恢复")
	if kind != "rule_unavailable" || containsString(allowed, "retry") || !containsString(allowed, "cancel") {
		t.Fatalf("disabled policy kind=%q allowed=%v", kind, allowed)
	}
	kind, allowed = automationIssuePolicy(raw, false, 0, true, 0, "自动化规则不存在或已停用，无法恢复")
	if kind != "rule_unavailable" || !containsString(allowed, "retry") || containsString(allowed, "continue") {
		t.Fatalf("reenabled policy kind=%q allowed=%v", kind, allowed)
	}
}

// TestAutomationIssuePolicyRejectsHistoricalPartialRetry 验证历史记录丢失动作占用标志但已有发送数量时只能人工取消。
func TestAutomationIssuePolicyRejectsHistoricalPartialRetry(t *testing.T) {
	// raw 是包含有效账号和动作计划的历史任务快照。
	raw := `{"AccountID":"acc1","ActionPlan":[{"ActionType":"send_card"},{"ActionType":"confirm_shipment"}]}`
	// kind、allowed 保存历史部分发送记录的恢复策略。
	kind, allowed := automationIssuePolicy(raw, false, 0, true, 1, "历史版本补发失败")
	if kind != "partial_failure" || len(allowed) != 1 || allowed[0] != "cancel" {
		t.Fatalf("历史部分发送不应开放重试: kind=%q allowed=%v", kind, allowed)
	}
}

// TestAutomationIssuePolicyRejectsManualReplayContinue 验证人工补发失败后不能用 continue 跳过确认发货动作。
func TestAutomationIssuePolicyRejectsManualReplayContinue(t *testing.T) {
	// raw 是包含卡密发送和确认发货动作的人工补发历史计划。
	raw := `{"AccountID":"acc1","ActionPlan":[{"ActionType":"send_card"},{"ActionType":"confirm_shipment"}]}`
	// kind、allowed 保存人工补发未知结果的恢复策略。
	kind, allowed := automationIssuePolicy(raw, true, 1, true, 1, "人工补发失败，外部结果可能未知: 确认发货失败")
	if kind != "external_result_unknown" || len(allowed) != 1 || allowed[0] != "cancel" {
		t.Fatalf("人工补发失败不应开放 continue: kind=%q allowed=%v", kind, allowed)
	}
}

// TestDeferTaskRevivesDeadLetterWithFreshAttemptBudget 封装TestDefer任务RevivesDeadLetterWithFresh尝试次数Budget业务协调。
func TestDeferTaskRevivesDeadLetterWithFreshAttemptBudget(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// cid 用于本次流程后续判断的cid
	_, cid := seedAccount(t, s)
	// task 用于本次流程后续判断的任务
	task := DeferredAutomationTask{TaskKey: "same", CookieID: cid, TriggerType: "buyer_reviewed", TaskJSON: `{"v":1}`, DueAt: 0}
	if // err 用于本次流程后续判断的err
	err := s.Automation.DeferTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE automation_pending_tasks SET status='dead_letter',attempt_count=5 WHERE task_key='same'`)
	task.TaskJSON = `{"v":2}`
	if // err 用于本次流程后续判断的err
	err := s.Automation.DeferTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	// claimed、err 用于本次流程后续判断的claimed、err
	claimed, err := s.Automation.ClaimDueDeferredTasks(ctx, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claimed=%+v err=%v", claimed, err)
	}
}

// TestDeferredRetryBackoffAndCredentialWake 封装TestDeferred重试BackoffAndCredentialWake业务协调。
func TestDeferredRetryBackoffAndCredentialWake(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// cid 用于本次流程后续判断的cid
	_, cid := seedAccount(t, s)
	if // err 用于本次流程后续判断的err
	err := s.Automation.DeferTask(ctx, DeferredAutomationTask{TaskKey: "wake-task", CookieID: cid, TriggerType: "order_paid", TaskJSON: `{}`, DueAt: 0, ErrorMessage: "FAIL_SYS_SESSION_EXPIRED"}); err != nil {
		t.Fatal(err)
	}
	// claimed、err 用于本次流程后续判断的claimed、err
	claimed, err := s.Automation.ClaimDueDeferredTasks(ctx, 1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim=%v err=%v", claimed, err)
	}
	// before 用于本次流程后续判断的before
	before := time.Now().UTC().Unix()
	if // err 用于本次流程后续判断的err
	err := s.Automation.FinishDeferredTask(ctx, claimed[0].ID, claimed[0].ClaimVersion, false, "session expired"); err != nil {
		t.Fatal(err)
	}
	// dueAt 用于本次流程后续判断的dueAt
	var dueAt int64
	if // err 用于本次流程后续判断的err
	err := s.DB.QueryRowContext(ctx, `SELECT due_at FROM automation_pending_tasks WHERE id=?`, claimed[0].ID).Scan(&dueAt); err != nil {
		t.Fatal(err)
	}
	if dueAt < before+int64((5*time.Minute)/time.Second)-1 {
		t.Fatalf("first retry due_at=%d before=%d", dueAt, before)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.WakeCredentialBlocked(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.DeferTask(ctx, DeferredAutomationTask{TaskKey: "ws-wake", CookieID: cid, TriggerType: "buyer_reviewed", TaskJSON: `{}`, DueAt: before + 3600, ErrorMessage: "当前没有可用 WebSocket 连接"}); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.WakeCredentialBlocked(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.DB.QueryRowContext(ctx, `SELECT due_at FROM automation_pending_tasks WHERE task_key='ws-wake'`).Scan(&dueAt); err != nil || dueAt != 0 {
		t.Fatalf("WS 恢复必须立即唤醒任务: due_at=%d err=%v", dueAt, err)
	}
	if // err 用于本次流程后续判断的err
	err := s.DB.QueryRowContext(ctx, `SELECT due_at FROM automation_pending_tasks WHERE id=?`, claimed[0].ID).Scan(&dueAt); err != nil || dueAt != 0 {
		t.Fatalf("wake due_at=%d err=%v", dueAt, err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.DeferTask(ctx, DeferredAutomationTask{TaskKey: "intentional-delay", CookieID: cid, TriggerType: "buyer_reviewed", TaskJSON: `{}`, DueAt: before + 3600}); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.WakeCredentialBlocked(ctx, cid); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	err := s.DB.QueryRowContext(ctx, `SELECT due_at FROM automation_pending_tasks WHERE task_key='intentional-delay'`).Scan(&dueAt); err != nil || dueAt != before+3600 {
		t.Fatalf("intentional delay must not be woken: due_at=%d err=%v", dueAt, err)
	}
}

// TestDeferredTaskFencingRejectsStaleWorker 封装TestDeferred任务FencingRejectsStale工作器业务协调。
func TestDeferredTaskFencingRejectsStaleWorker(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// cid 用于本次流程后续判断的cid
	_, cid := seedAccount(t, s)
	if // err 用于本次流程后续判断的err
	err := s.Automation.DeferTask(ctx, DeferredAutomationTask{
		TaskKey: "fenced-task", CookieID: cid, TriggerType: "buyer_reviewed", TaskJSON: `{}`, DueAt: 0,
	}); err != nil {
		t.Fatal(err)
	}
	// first、err 用于本次流程后续判断的first、err
	first, err := s.Automation.ClaimDueDeferredTasks(ctx, 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first claim=%+v err=%v", first, err)
	}
	if // err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_pending_tasks SET lease_expires_at=0 WHERE id=?`, first[0].ID); err != nil {
		t.Fatal(err)
	}
	// second、err 用于本次流程后续判断的second、err
	second, err := s.Automation.ClaimDueDeferredTasks(ctx, 1)
	if err != nil || len(second) != 1 {
		t.Fatalf("second claim=%+v err=%v", second, err)
	}
	if second[0].ClaimVersion <= first[0].ClaimVersion {
		t.Fatalf("claim versions first=%d second=%d", first[0].ClaimVersion, second[0].ClaimVersion)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.FinishDeferredTask(ctx, first[0].ID, first[0].ClaimVersion, true, ""); !errors.Is(err, ErrDeferredTaskLeaseLost) {
		t.Fatalf("stale finish err=%v want ErrDeferredTaskLeaseLost", err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.RenewDeferredTaskLease(ctx, second[0].ID, second[0].ClaimVersion, time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatalf("current renew: %v", err)
	}
	if // err 用于本次流程后续判断的err
	err := s.Automation.FinishDeferredTask(ctx, second[0].ID, second[0].ClaimVersion, true, ""); err != nil {
		t.Fatalf("current finish: %v", err)
	}
}

// TestAutomationRuleDeleteRejectsActiveRun 封装Test自动化规则DeleteRejectsActive运行业务协调。
func TestAutomationRuleDeleteRejectsActiveRun(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// uid、cid 用于本次流程后续判断的uid、cid
	uid, cid := seedAccount(t, s)
	// ruleID 用于本次流程后续判断的规则ID
	ruleID, _ := s.Automation.Create(ctx, makeAutomationRule(cid, uid, "", "buyer_reviewed", true, 100,
		AutomationActionInput{ActionType: "send_text", MessageTemplate: "x", Enabled: true}))
	_, _, _ = s.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: cid, TriggerType: "buyer_reviewed",
		TriggerKey: "active", RawEventJSON: `{}`, LeaseExpiresAt: 1})
	if // err 用于本次流程后续判断的err
	err := s.Automation.Delete(ctx, uid, ruleID); !errors.Is(err, ErrAutomationRunActive) {
		t.Fatalf("delete err=%v", err)
	}
	// ruleCount、actionCount 保存被保护规则及其动作的数量，确认运行中规则不会被物理删除。
	var ruleCount, actionCount int
	if // err 表示查询受保护规则数量的数据库错误。
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_rules WHERE id=?`, ruleID).Scan(&ruleCount); err != nil {
		t.Fatalf("query active rule: %v", err)
	}
	if // err 表示查询受保护规则动作数量的数据库错误。
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_rule_actions WHERE rule_id=?`, ruleID).Scan(&actionCount); err != nil {
		t.Fatalf("query active rule actions: %v", err)
	}
	if ruleCount != 1 || actionCount != 1 {
		t.Fatalf("active rule was deleted: rule_count=%d action_count=%d", ruleCount, actionCount)
	}
}

// TestNullInt64 nullInt64 的 <=0 → nil。
func TestNullInt64(t *testing.T) {
	if nullInt64(0) != nil {
		t.Error("nullInt64(0) 应 nil")
	}
	if nullInt64(-1) != nil {
		t.Error("nullInt64(-1) 应 nil")
	}
	if nullInt64(5) != int64(5) {
		t.Error("nullInt64(5) 应 5")
	}
}
