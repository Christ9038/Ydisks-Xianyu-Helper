package db

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

// foreignKeyQueries 按方言读取实际生效的外键，列依次为子表、子列、父表、父列和删除动作。
var foreignKeyQueries = map[Dialect]string{
	DialectSQLite: `SELECT m.name, f."from", f."table", COALESCE(f."to",'id'), f.on_delete
		FROM sqlite_master m, pragma_foreign_key_list(m.name) f WHERE m.type='table'`,
	DialectMySQL: `SELECT k.table_name, k.column_name, k.referenced_table_name, k.referenced_column_name, r.delete_rule
		FROM information_schema.key_column_usage k JOIN information_schema.referential_constraints r
		ON r.constraint_schema=k.constraint_schema AND r.constraint_name=k.constraint_name AND r.table_name=k.table_name
		WHERE k.table_schema=DATABASE() AND k.referenced_table_name IS NOT NULL`,
	DialectPostgres: `SELECT c.conrelid::regclass::text, a.attname, c.confrelid::regclass::text, b.attname,
		CASE c.confdeltype WHEN 'c' THEN 'CASCADE' WHEN 'n' THEN 'SET NULL' WHEN 'r' THEN 'RESTRICT' ELSE 'NO ACTION' END
		FROM pg_constraint c CROSS JOIN LATERAL unnest(c.conkey,c.confkey) AS k(x,y)
		JOIN pg_attribute a ON a.attrelid=c.conrelid AND a.attnum=k.x
		JOIN pg_attribute b ON b.attrelid=c.confrelid AND b.attnum=k.y WHERE c.contype='f'`,
}

// readForeignKeys 返回目标库的外键描述，按文本排序便于比较。
func readForeignKeys(t *testing.T, target testTarget) []string {
	t.Helper()
	// rows、err 是元数据查询结果。
	rows, err := target.store.DB.QueryContext(context.Background(), foreignKeyQueries[target.dialect])
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	// keys 收集外键描述。
	var keys []string
	for rows.Next() {
		// parts 是一条外键的五个字段。
		parts := make([]string, 5)
		// err 是扫描错误。
		if err := rows.Scan(&parts[0], &parts[1], &parts[2], &parts[3], &parts[4]); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, strings.ToLower(strings.Join(parts, "|")))
	}
	// err 是游标错误。
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(keys)
	return keys
}

// TestMultiDB_ForeignKeyParity 验证各方言实际生效的外键集合一致，防止某一方言漏建级联关系。
func TestMultiDB_ForeignKeyParity(t *testing.T) {
	// reference 是首个目标（SQLite）的外键集合。
	var reference string
	// target 是当前方言目标。
	for _, target := range allTestTargets(t) {
		// keys 是该方言的外键集合。
		keys := strings.Join(readForeignKeys(t, target), "\n")
		target.cleanup()
		if !strings.Contains(keys, "sessions|user_id|users|id|cascade") {
			t.Errorf("%s 缺少会话的用户级联外键", target.name)
		}
		if reference == "" {
			reference = keys
		} else if keys != reference {
			t.Errorf("%s 外键与 SQLite 不一致:\n%s\n--- sqlite:\n%s", target.name, keys, reference)
		}
	}
}

// TestMultiDB_SessionForeignKeyAndReconciliationUpgrade 验证 00072 的升级、回滚与历史数据修正，
// 以及删除账号、删除用户后待补偿记录停止重试但仍保留。
func TestMultiDB_SessionForeignKeyAndReconciliationUpgrade(t *testing.T) {
	// target 是当前方言目标。
	for _, target := range allTestTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本用例上下文。
			ctx := context.Background()
			// store 是当前方言仓储。
			store := target.store
			// exec 执行夹具语句。
			exec := func(query string, args ...any) {
				t.Helper()
				// err 是执行错误。
				if _, err := store.DB.ExecContext(ctx, query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			// count 返回计数查询结果。
			count := func(query string) (total int) {
				t.Helper()
				// err 是查询错误。
				if err := store.DB.QueryRowContext(ctx, query).Scan(&total); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
				return total
			}
			// pending 创建一条待补偿记录。
			pending := func(order, cookie string) {
				t.Helper()
				// err 是写入错误。
				if _, err := store.Reconciliations.CreatePending(ctx, order, cookie, "manual_status_ship", "本地写入失败"); err != nil {
					t.Fatal(err)
				}
			}
			// subdir、gooseDialect 是迁移目录与 Goose 方言。
			subdir, gooseDialect := migrationTestSubdir(t, target.dialect)
			goose.SetBaseFS(migrationsFS)
			// err 是设置方言错误。
			if err := goose.SetDialect(gooseDialect); err != nil {
				t.Fatal(err)
			}
			exec(`INSERT INTO users (id, username, email, password_hash) VALUES (901, 'u901', 'u901@example.invalid', 'x')`)
			exec(`INSERT INTO users (id, username, email, password_hash) VALUES (902, 'u902', 'u902@example.invalid', 'x')`)
			exec(`INSERT INTO cookies (id, value, user_id) VALUES ('c901', 'v', 901)`)
			exec(`INSERT INTO cookies (id, value, user_id) VALUES ('c902', 'v', 902)`)
			// err 是回退到上一版本的错误。
			if err := goose.DownTo(store.DB, "migrations/"+subdir, 71); err != nil {
				t.Fatalf("down: %v", err)
			}
			exec(`INSERT INTO sessions (session_id, user_id, username, expires_at, created_at) VALUES ('keep', 901, 'u901', 1, 1)`)
			if target.dialect == DialectSQLite {
				// 升级前的 SQLite 允许无主会话，升级时应丢弃。
				exec(`INSERT INTO sessions (session_id, user_id, username, expires_at, created_at) VALUES ('orphan', 999999, 'gone', 1, 1)`)
			}
			pending("o-live", "c901")
			pending("o-orphan", "no-such-account")
			// err 是重新升级错误。
			if err := goose.UpTo(store.DB, "migrations/"+subdir, 72); err != nil {
				t.Fatalf("up: %v", err)
			}
			if count(`SELECT COUNT(*) FROM sessions`) != 1 || count(`SELECT COUNT(*) FROM sessions WHERE session_id='keep'`) != 1 {
				t.Fatal("升级应保留有主会话并丢弃无主会话")
			}
			if count(`SELECT COUNT(*) FROM order_reconciliations WHERE status='abandoned' AND order_id='o-orphan'`) != 1 ||
				count(`SELECT COUNT(*) FROM order_reconciliations WHERE status='pending' AND order_id='o-live'`) != 1 {
				t.Fatal("升级应只终止无主补偿记录")
			}
			// err 是删除账号错误。
			if err := store.Cookies.Delete(ctx, "c901"); err != nil {
				t.Fatal(err)
			}
			pending("o-user", "c902")
			// err 是删除用户错误。
			if err := store.Users.Delete(ctx, 902); err != nil {
				t.Fatal(err)
			}
			if count(`SELECT COUNT(*) FROM order_reconciliations WHERE status='pending'`) != 0 ||
				count(`SELECT COUNT(*) FROM order_reconciliations WHERE status='abandoned'`) != 3 {
				t.Fatal("删除账号或用户后补偿记录应保留并停止重试")
			}
			exec(`DELETE FROM users WHERE id=901`)
			if count(`SELECT COUNT(*) FROM sessions`) != 0 {
				t.Fatal("删除用户应级联删除会话")
			}
		})
	}
}
