package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

// TestMigrateAgentAccessKeepsChannelBindings 验证 00071 重建 SQLite 通知渠道表时，
// 存量渠道、账号绑定与待发通知不会被级联删除，且升级后外键检查保持开启。
func TestMigrateAgentAccessKeepsChannelBindings(t *testing.T) {
	// ctx 是本用例的数据库上下文。
	ctx := context.Background()
	// raw、err 是尚未执行任何迁移的 SQLite 连接池及打开错误。
	raw, err := sql.Open("sqlite", sqliteDSN(filepath.Join(t.TempDir(), "upgrade.db")))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	goose.SetBaseFS(migrationsFS)
	// err 是设置方言的错误。
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	// err 是升级到上一版本的错误。
	if err := goose.UpTo(raw, "migrations/sqlite", 70); err != nil {
		t.Fatal(err)
	}
	// statement 依次写入存量用户、账号、渠道、绑定与待发通知。
	for _, statement := range []string{
		`INSERT INTO users (id, username, email, password_hash) VALUES (900, 'u900', 'u900@example.invalid', 'x')`,
		`INSERT INTO cookies (id, value, user_id) VALUES ('c900', 'v', 900)`,
		`INSERT INTO notification_channels (id, name, type, config, user_id) VALUES (900, 'n', 'webhook', '{}', 900)`,
		`INSERT INTO message_notifications (cookie_id, channel_id) VALUES ('c900', 900)`,
		`INSERT INTO notification_outbox (channel_id, body) VALUES (900, 'b')`,
	} {
		// err 是写入存量数据的错误。
		if _, err := raw.ExecContext(ctx, statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	// err 是升级到当前版本的错误。
	if err := Migrate(ctx, raw, DialectSQLite); err != nil {
		t.Fatal(err)
	}
	// table 是升级后必须仍保留一行存量数据的表。
	for _, table := range []string{"notification_channels", "message_notifications", "notification_outbox"} {
		// count 是该表的行数。
		var count int
		// err 是查询错误。
		if err := raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s 升级后行数=%d err=%v", table, count, err)
		}
	}
	// err 是删除渠道的错误；级联应仍然生效。
	if _, err := raw.ExecContext(ctx, `DELETE FROM notification_channels WHERE id=900`); err != nil {
		t.Fatal(err)
	}
	// bindings 是级联删除后剩余的绑定数。
	var bindings int
	// err 是查询错误。
	if err := raw.QueryRowContext(ctx, `SELECT COUNT(*) FROM message_notifications`).Scan(&bindings); err != nil || bindings != 0 {
		t.Fatalf("升级后外键级联失效: bindings=%d err=%v", bindings, err)
	}
}
