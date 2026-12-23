package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

// TestOrderPaidDeliveriesMigrationBackfill 验证 00084 只为已产生发货副作用的历史付款运行回填独立发货事实。
func TestOrderPaidDeliveriesMigrationBackfill(t *testing.T) {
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
	if /* migrateErr 是建立旧版本结构的结果。 */ migrateErr := goose.UpTo(raw, "migrations/sqlite", 82); migrateErr != nil {
		t.Fatal(migrateErr)
	}
	// store 包装旧版本仓储；userID、accountID 是历史运行所属身份。
	store := NewStore(raw, DialectSQLite)
	// userID、accountID 由固定夹具建立，整个测试只访问临时数据库。
	userID, accountID := seedAccount(t, store)
	// ctx 限定迁移夹具和验证查询的生命周期。
	ctx := context.Background()
	// ruleID、createErr 保存历史付款规则及创建结果。
	ruleID, createErr := store.Automation.Create(ctx, AutomationRuleInput{UserID: userID, CookieID: accountID, Name: "历史付款规则", TriggerType: "order_paid", Enabled: true})
	if createErr != nil {
		t.Fatal(createErr)
	}
	// fixture 列出历史运行：成功、待核对、已发送的失败会回填；零副作用失败和非付款触发不回填。
	for _, fixture := range []struct {
		// orderID 是历史运行的订单号。
		orderID string
		// triggerType 是历史运行触发类型。
		triggerType string
		// status 是历史运行状态。
		status string
		// sent 是历史运行已发送数量。
		sent int
	}{
		{"paid-success", "order_paid", "success", 1},
		{"paid-review", "order_paid", "needs_review", 0},
		{"paid-sent-failed", "order_paid", "failed", 1},
		{"paid-inert-failed", "order_paid", "failed", 0},
		{"review-success", "buyer_reviewed", "success", 1},
	} {
		if /* insertErr 是历史运行夹具写入结果。 */ _, insertErr := raw.ExecContext(ctx, `INSERT INTO automation_runs(rule_id,cookie_id,order_id,trigger_type,trigger_key,status,sent_count) VALUES (?,?,?,?,?,?,?)`,
			ruleID, accountID, fixture.orderID, fixture.triggerType, fixture.triggerType+":"+fixture.orderID, fixture.status, fixture.sent); insertErr != nil {
			t.Fatal(insertErr)
		}
	}
	if /* migrateErr 是升级到最新结构的结果。 */ migrateErr := Migrate(ctx, raw, DialectSQLite); migrateErr != nil {
		t.Fatal(migrateErr)
	}
	// want 是每个订单是否应有独立发货事实。
	want := map[string]bool{"paid-success": true, "paid-review": true, "paid-sent-failed": true, "paid-inert-failed": false, "review-success": false}
	// orderID、expected 表示当前核对的订单及期望。
	for orderID, expected := range want {
		// count 保存该订单的发货事实数量。
		var count int
		if /* readErr 是发货事实查询结果。 */ readErr := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM order_paid_deliveries WHERE order_id=? AND cookie_id=?`, orderID, accountID).Scan(&count); readErr != nil || (count == 1) != expected {
			t.Fatalf("回填不符: order=%s count=%d want=%v err=%v", orderID, count, expected, readErr)
		}
	}
}
