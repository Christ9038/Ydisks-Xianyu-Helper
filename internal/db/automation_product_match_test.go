package db

import (
	"context"
	"testing"
)

// TestAutomationProductNameOwnerScope 验证可选账号、同名同 ID 隔离、规格与旧精确规则优先级。
func TestAutomationProductNameOwnerScope(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 仓储及清理动作。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制夹具和查询生命周期；userID、accountID 为规则属主及账号。
	ctx := context.Background()
	// userID、accountID 保存本测试唯一规则属主及其首个账号。
	userID, accountID := seedAccount(t, store)
	// execute 使用参数化 SQL 建立无外部账号的确定性夹具，失败立即终止。
	execute := func(query string, args ...any) {
		t.Helper()
		if /* err 是夹具 SQL 执行错误。 */ _, err := store.DB.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	execute(`INSERT INTO users(username,email,password_hash) SELECT 'other','other@example.invalid',password_hash FROM users WHERE id=?`, userID)
	execute(`INSERT INTO cookies(id,value,user_id) SELECT 'other-account','fixture',id FROM users WHERE username='other'`)
	execute(`INSERT INTO cookies(id,value,user_id) VALUES ('second-account','fixture',?)`, userID)
	execute(`INSERT INTO item_info(cookie_id,item_id,item_title,is_multi_spec) VALUES (?,?,?,?)`, accountID, "same-id", "专业会员", 0)
	execute(`INSERT INTO item_info(cookie_id,item_id,item_title,is_multi_spec) VALUES ('other-account','same-id','专业会员',0)`)
	execute(`INSERT INTO item_info(cookie_id,item_id,item_title,is_multi_spec) VALUES ('second-account','same-id','专业会员',1)`)
	// ruleID、createErr 保存未绑定账号的标题规则及写入结果。
	ruleID, createErr := store.Automation.Create(ctx, AutomationRuleInput{UserID: userID, Name: "名称规则", TriggerType: "order_paid", Enabled: true, ConfigJSON: `{"product_match_mode":"name","product_name":"会员","product_spec":"single"}`})
	if createErr != nil {
		t.Fatal(createErr)
	}
	// assertMatch 按真实账号和商品双键检查唯一匹配规则；want 为零时预期没有候选。
	assertMatch := func(account, item string, want int64) {
		t.Helper()
		// rules、matchErr 保存安全匹配候选及仓储错误。
		rules, matchErr := store.Automation.Match(ctx, account, item, "order_paid")
		if matchErr != nil {
			t.Fatal(matchErr)
		}
		if want == 0 {
			if len(rules) != 0 {
				t.Fatal("不应跨范围匹配")
			}
			return
		}
		if len(rules) != 1 || rules[0].ID != want {
			t.Fatalf("规则匹配结果不符，期望 %d", want)
		}
	}
	assertMatch(accountID, "same-id", ruleID)
	assertMatch("other-account", "same-id", 0)
	assertMatch("second-account", "same-id", 0)
	assertMatch(accountID, "missing", 0)
	// saved、readErr 验证空账号读写契约不向 API 泄漏 SQL NULL。
	saved, readErr := store.Automation.Get(ctx, ruleID)
	if readErr != nil || saved.CookieID != "" {
		t.Fatal("未选账号规则未能往返读取")
	}
	// legacyID、legacyErr 保存旧商品规则，精确规则仍优先于名称规则。
	legacyID, legacyErr := store.Automation.Create(ctx, AutomationRuleInput{UserID: userID, CookieID: accountID, ItemID: "same-id", Name: "旧规则", TriggerType: "order_paid", Enabled: true, Priority: 999})
	if legacyErr != nil {
		t.Fatal(legacyErr)
	}
	assertMatch(accountID, "same-id", legacyID)
	execute(`UPDATE cookies SET user_id=(SELECT id FROM users WHERE username='other') WHERE id=?`, accountID)
	assertMatch(accountID, "same-id", 0)
}

// TestAdjustPriceRuleWithoutAccountCountsForOwnerAccounts 验证未绑定账号的改价规则计入其属主名下账号的 AI 议价互斥检查，且不影响其他用户。
func TestAdjustPriceRuleWithoutAccountCountsForOwnerAccounts(t *testing.T) {
	// store、cleanup 保存隔离 SQLite 仓储及清理动作。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制夹具和查询生命周期。
	ctx := context.Background()
	// userID、accountID 是规则属主及其首个账号。
	userID, accountID := seedAccount(t, store)
	// execute 使用参数化 SQL 建立确定性夹具。
	execute := func(query string, args ...any) {
		t.Helper()
		if /* err 是夹具 SQL 执行错误。 */ _, err := store.DB.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	execute(`INSERT INTO users(username,email,password_hash) SELECT 'other','other@example.invalid',password_hash FROM users WHERE id=?`, userID)
	execute(`INSERT INTO cookies(id,value,user_id) SELECT 'other-account','fixture',id FROM users WHERE username='other'`)
	execute(`INSERT INTO cookies(id,value,user_id) VALUES ('second-account','fixture',?)`, userID)
	// ruleID、createErr 保存未绑定账号的启用改价规则。
	ruleID, createErr := store.Automation.Create(ctx, AutomationRuleInput{UserID: userID, Name: "通用改价", TriggerType: "order_created", Enabled: true,
		Actions: []AutomationActionInput{{ActionType: "adjust_price", Enabled: true, SortOrder: 1}}})
	if createErr != nil {
		t.Fatal(createErr)
	}
	// account、want 是待检查账号及预期结果：属主名下账号均为真，其他用户账号为假。
	for account, want := range map[string]bool{accountID: true, "second-account": true, "other-account": false} {
		// got、err 是互斥检查结果。
		got, err := store.Automation.HasEnabledAdjustPriceRule(ctx, account)
		if err != nil || got != want {
			t.Fatalf("账号 %s 互斥检查=%v err=%v，期望 %v", account, got, err, want)
		}
	}
	execute(`UPDATE automation_rules SET enabled=0 WHERE id=?`, ruleID)
	// disabledGot 验证停用后不再计入。
	if disabledGot, err := store.Automation.HasEnabledAdjustPriceRule(ctx, accountID); err != nil || disabledGot {
		t.Fatalf("停用规则不应计入：%v %v", disabledGot, err)
	}
}
