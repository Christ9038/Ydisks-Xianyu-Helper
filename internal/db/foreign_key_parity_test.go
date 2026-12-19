package db

import (
	"context"
	"fmt"
	"slices"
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
			if target.dialect == DialectMySQL {
				// 复现缺陷遗留的数据：规则已不存在的动作行；关闭外键检查需要固定在同一连接上。
				// connection、err 是专用连接。
				connection, err := store.DB.Conn(ctx)
				if err != nil {
					t.Fatal(err)
				}
				// statement 依次写入孤儿动作并恢复检查。
				for _, statement := range []string{`SET FOREIGN_KEY_CHECKS=0`,
					`INSERT INTO automation_rule_actions (id, rule_id, action_type, message_template, config_json) VALUES (9001, 999999, 'send_text', '', '{}')`,
					`SET FOREIGN_KEY_CHECKS=1`} {
					// err 是执行错误。
					if _, err := connection.ExecContext(ctx, statement); err != nil {
						t.Fatal(err)
					}
				}
				_ = connection.Close()
			}
			pending("o-live", "c901")
			pending("o-orphan", "no-such-account")
			// err 是重新升级错误。
			if err := goose.UpTo(store.DB, "migrations/"+subdir, 79); err != nil {
				t.Fatalf("up: %v", err)
			}
			if count(`SELECT COUNT(*) FROM automation_rule_actions`) != 0 {
				t.Fatal("升级应清理规则已不存在的动作")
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

// handledCascadeChains 是“祖先>多行中间表>被引用的子表”链路清单。MySQL 上游缺陷 #121367 会让这类级联
// 漏删，每条都必须由应用先行删除数据来避开；新增外键使清单变化时，必须先补上处理与行为测试再登记。
var handledCascadeChains = []string{
	// 删账号时先显式删除规则动作。
	"cookies>automation_rules>automation_rule_actions",
	// 删用户时先以单条语句删除该用户的规则，直接删除不受缺陷影响。
	"users>automation_rules>automation_rule_actions",
	// 删用户时逐个删除账号，账号行删除前不会由用户级联到账号下级。
	"users>cookies>automation_rules",
	"users>cookies>chat_sessions",
	"users>cookies>item_greeting_rules",
	// 同上：删用户逐个删账号，账号删除时分组与成员关系由账号级联清理。
	"users>cookies>item_groups",
}

// TestMultiDB_ForeignKeyCascadeChainsAreHandled 验证受缺陷影响的级联链路与已处理清单完全一致。
func TestMultiDB_ForeignKeyCascadeChainsAreHandled(t *testing.T) {
	// target 是当前方言目标。
	for _, target := range allTestTargets(t) {
		// cascades 记录父表到级联子表；referenced 记录被任意外键引用的表。
		cascades, referenced := map[string]map[string]bool{}, map[string]bool{}
		// key 是一条外键描述。
		for _, key := range readForeignKeys(t, target) {
			// parts 依次为子表、子列、父表、父列、删除动作。
			parts := strings.Split(key, "|")
			referenced[parts[2]] = true
			if parts[4] == "cascade" || parts[4] == "set null" {
				if cascades[parts[2]] == nil {
					cascades[parts[2]] = map[string]bool{}
				}
				cascades[parts[2]][parts[0]] = true
			}
		}
		target.cleanup()
		// chains 收集暴露链路。
		var chains []string
		// root、middles 是祖先表及其级联子表。
		for root, middles := range cascades {
			// middle 是可能有多行的中间表。
			for middle := range middles {
				// leaf 是中间表的级联子表。
				for leaf := range cascades[middle] {
					if referenced[leaf] {
						chains = append(chains, root+">"+middle+">"+leaf)
					}
				}
			}
		}
		sort.Strings(chains)
		if !slices.Equal(chains, handledCascadeChains) {
			t.Errorf("%s 级联链路变化:\n%s", target.name, strings.Join(chains, "\n"))
		}
	}
}

// TestMultiDB_ForeignKeyCascadeUserWithMultipleAccounts 验证删除拥有多个账号、每个账号多条下级数据的用户后无残留。
func TestMultiDB_ForeignKeyCascadeUserWithMultipleAccounts(t *testing.T) {
	// target 是当前方言目标。
	for _, target := range allTestTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本用例上下文。
			ctx := context.Background()
			// exec 执行夹具语句。
			exec := func(query string, args ...any) {
				t.Helper()
				// err 是执行错误。
				if _, err := target.store.DB.ExecContext(ctx, query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			exec(`INSERT INTO users (id, username, email, password_hash) VALUES (903, 'u903', 'u903@example.invalid', 'x')`)
			exec(`INSERT INTO delivery_templates (id, user_id, name) VALUES (903, 903, 't')`)
			exec(`INSERT INTO cards (id, user_id, name, type) VALUES (903, 903, 'c', 'text')`)
			// next 是夹具行的递增标识。
			next := 9100
			// account 是用户的两个账号之一。
			for _, account := range []string{"m1", "m2"} {
				exec(`INSERT INTO cookies (id, value, user_id) VALUES (?, 'v', 903)`, account)
				// range 2 为每个账号写入两组下级数据。
				for range 2 {
					next++
					exec(`INSERT INTO automation_rules (id, user_id, cookie_id, name, trigger_type, config_json) VALUES (?, 903, ?, 'r', 'order_paid', '{}')`, next, account)
					exec(`INSERT INTO automation_rule_actions (id, rule_id, action_type, delivery_template_id, message_template, config_json) VALUES (?, ?, 'send_template', 903, '', '{}')`, next, next)
					exec(`INSERT INTO automation_action_template_bindings (action_id, variable_key, card_id) VALUES (?, 'k', 903)`, next)
					exec(`INSERT INTO chat_sessions (cookie_id, chat_id, buyer_avatar_url, last_message, created_at, updated_at) VALUES (?, ?, '', '', 1, 1)`, account, fmt.Sprint(next))
					exec(`INSERT INTO chat_messages (cookie_id, chat_id, message_key, direction, content, sent_at, created_at) VALUES (?, ?, ?, 'in', 'x', 1, 1)`, account, fmt.Sprint(next), fmt.Sprint(next))
					exec(`INSERT INTO item_greeting_rules (id, cookie_id, reply_content, reply_image_url) VALUES (?, ?, 'x', '')`, next, account)
					exec(`INSERT INTO item_greeting_rule_items (rule_id, cookie_id, item_id) VALUES (?, ?, ?)`, next, account, fmt.Sprint(next))
				}
			}
			// err 是删除用户错误。
			if err := target.store.Users.Delete(ctx, 903); err != nil {
				t.Fatal(err)
			}
			// table 是删除用户后必须为空的表。
			for _, table := range []string{"cookies", "automation_rules", "automation_rule_actions", "automation_action_template_bindings",
				"chat_sessions", "chat_messages", "item_greeting_rules", "item_greeting_rule_items", "cards", "delivery_templates"} {
				// total 是残留行数。
				var total int
				// err 是查询错误。
				if err := target.store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&total); err != nil {
					t.Fatal(err)
				}
				if total != 0 {
					t.Errorf("%s 残留 %d 行", table, total)
				}
			}
		})
	}
}
