package db

import (
	"context"
	"database/sql"
	"github.com/pressly/goose/v3"
	"path/filepath"
	"testing"
)

// TestOptionalRuleAccountMigrationKeepsChildren 验证 00080 旧规则升级 00082 不丢动作和历史运行，外键继续有效。
func TestOptionalRuleAccountMigrationKeepsChildren(t *testing.T) {
	// raw、openErr 是独立旧版本 SQLite 连接池及打开错误。
	raw, openErr := sql.Open("sqlite", sqliteDSN(filepath.Join(t.TempDir(), "upgrade.db")))
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer raw.Close()
	goose.SetBaseFS(migrationsFS)
	if /* dialectErr 是迁移方言配置结果。 */ dialectErr := goose.SetDialect("sqlite3"); dialectErr != nil {
		t.Fatal(dialectErr)
	}
	if /* migrateErr 是建立旧版本结构的结果。 */ migrateErr := goose.UpTo(raw, "migrations/sqlite", 80); migrateErr != nil {
		t.Fatal(migrateErr)
	}
	// store 包装旧版本仓储；userID、accountID 是旧规则所属身份。
	store := NewStore(raw, DialectSQLite)
	// userID、accountID 由固定夹具建立，整个测试只访问临时数据库。
	userID, accountID := seedAccount(t, store)
	// ctx 限定迁移夹具和验证查询的生命周期。
	ctx := context.Background()
	// ruleID、createErr 保存带动作的旧规则及创建结果。
	ruleID, createErr := store.Automation.Create(ctx, AutomationRuleInput{UserID: userID, CookieID: accountID, ItemID: "old-item", Name: "旧配置", TriggerType: "order_paid", Priority: 37, Enabled: true, ConfigJSON: `{"legacy":true}`, Actions: []AutomationActionInput{{ActionType: "send_text", MessageTemplate: "原文", Enabled: true}}})
	if createErr != nil {
		t.Fatal(createErr)
	}
	if /* insertErr 是历史运行夹具写入结果。 */ _, insertErr := raw.ExecContext(ctx, `INSERT INTO automation_runs(rule_id,cookie_id,trigger_type,trigger_key,status) VALUES (?,?,'order_paid','old-key','succeeded')`, ruleID, accountID); insertErr != nil {
		t.Fatal(insertErr)
	}
	if /* migrateErr 是本分支独立升级结果，不引入 00081 依赖。 */ migrateErr := Migrate(ctx, raw, DialectSQLite); migrateErr != nil {
		t.Fatal(migrateErr)
	}
	// saved、readErr 保存完整旧配置和动作以核对升级保真。
	saved, readErr := store.Automation.Get(ctx, ruleID)
	if readErr != nil || saved.CookieID != accountID || saved.ItemID != "old-item" || saved.Priority != 37 || saved.ConfigJSON != `{"legacy":true}` || len(saved.Actions) != 1 || saved.Actions[0].MessageTemplate != "原文" {
		t.Fatal("升级改变旧规则或删除动作")
	}
	// runs 保存升级后历史运行数量。
	var runs int
	if /* readErr 是历史运行查询结果。 */ readErr := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_runs WHERE rule_id=?`, ruleID).Scan(&runs); readErr != nil || runs != 1 {
		t.Fatal("升级丢失历史运行")
	}
	// violations 保存 SQLite 外键检查游标，存在任何一行即表示关系损坏。
	violations, checkErr := raw.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if checkErr != nil {
		t.Fatal(checkErr)
	}
	if violations.Next() {
		t.Fatal("升级后存在外键损坏")
	}
	violations.Close()
	if /* deleteErr 是级联删除的验证结果。 */ _, deleteErr := raw.ExecContext(ctx, `DELETE FROM automation_rules WHERE id=?`, ruleID); deleteErr != nil {
		t.Fatal(deleteErr)
	}
	if /* readErr 是级联后运行查询结果。 */ readErr := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_runs WHERE rule_id=?`, ruleID).Scan(&runs); readErr != nil || runs != 0 {
		t.Fatal("升级后外键级联失效")
	}
}
