package db

import (
	"context"
	"errors"
	"testing"

	"github.com/pressly/goose/v3"
)

// itemRuleFixture 在 t 中为账号 cookieID 的商品 itemID 建立引用独立卡密的规则；userID 是归属用户。
// useBinding 为真时改由发货模板变量绑定引用卡密。返回规则 ID 与卡密 ID，内容均为虚构数据。
func itemRuleFixture(t *testing.T, store *Store, userID int64, cookieID, itemID string, useBinding bool) (int64, int64) {
	t.Helper()
	// ctx 是本地同步夹具的上下文。
	ctx := context.Background()
	// err 保存商品夹具写入错误。
	if err := store.Items.UpsertBasic(ctx, &ItemInfoRow{CookieID: cookieID, ItemID: itemID, ItemTitle: itemID}); err != nil {
		t.Fatal(err)
	}
	// cardID、err 是被规则引用的虚构卡密组。
	cardID, err := insertLegacyTextCard(ctx, store, itemID, "fixture", userID)
	if err != nil {
		t.Fatal(err)
	}
	// action 默认直接引用卡密。
	action := AutomationActionInput{ActionType: "send_card", CardID: cardID, Enabled: true}
	if useBinding {
		action = AutomationActionInput{ActionType: "send_card", Enabled: true}
	}
	// ruleID、err 是商品级规则。
	ruleID, err := store.Automation.Create(ctx, makeAutomationRule(cookieID, userID, itemID, "paid", true, 100, action))
	if err != nil {
		t.Fatal(err)
	}
	if useBinding {
		// err 保存模板变量绑定写入错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO automation_action_template_bindings(action_id,variable_key,card_id)
			SELECT id,'key',? FROM automation_rule_actions WHERE rule_id=?`, cardID, ruleID); err != nil {
			t.Fatal(err)
		}
	}
	return ruleID, cardID
}

// insertReviewRun 在 t 中给规则 ruleID 写入一条需人工核对的运行，使规则不可物理删除。
func insertReviewRun(t *testing.T, store *Store, ruleID int64, cookieID, key string) {
	t.Helper()
	// err 保存运行夹具写入错误。
	if _, err := store.DB.ExecContext(context.Background(), `INSERT INTO automation_runs
		(rule_id,cookie_id,order_id,trigger_type,trigger_key,status,error_message,raw_event_json,delivery_proof)
		VALUES(?,?,?,'paid',?,'needs_review','','{}','')`, ruleID, cookieID, key, key); err != nil {
		t.Fatal(err)
	}
}

// assertCardInUse 在 t 中断言删除 cardID 被拒绝，且可见与已删除引用规则数分别为 active、deleted。
func assertCardInUse(t *testing.T, store *Store, cardID int64, active, deleted int) {
	t.Helper()
	// inUse 接收引用冲突详情。
	var inUse *CardInUseError
	// err 是删除结果。
	err := store.Cards.Delete(context.Background(), cardID)
	if !errors.As(err, &inUse) || inUse.ActiveRules != active || inUse.DeletedRules != deleted || inUse.Error() == "" {
		t.Fatalf("引用冲突 err=%v，期望 active=%d deleted=%d", err, active, deleted)
	}
}

// TestMultiDB_ItemRemovalReleasesCards 为 t 验证单个删除与全量同步（含空列表）都解除卡密引用，并保留待处理运行。
func TestMultiDB_ItemRemovalReleasesCards(t *testing.T) {
	// target 是当前可用的隔离数据库。
	for _, target := range allTestTargets(t) {
		// t 管理当前方言的资源与断言。
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// store、ctx 提供仓储和同步上下文。
			store, ctx := target.store, context.Background()
			// userID、cookieID 是虚构账号归属。
			userID, cookieID := seedAccount(t, store)
			// singleRule、singleCard 走单个商品删除路径。
			singleRule, singleCard := itemRuleFixture(t, store, userID, cookieID, "single", false)
			// keptRule、keptCard 对应带人工核对运行的待删商品。
			keptRule, keptCard := itemRuleFixture(t, store, userID, cookieID, "kept", false)
			insertReviewRun(t, store, keptRule, cookieID, "kept")
			// syncRule、syncCard 经模板变量绑定引用，走同步清理路径。
			syncRule, syncCard := itemRuleFixture(t, store, userID, cookieID, "synced", true)
			// liveRule、liveCard 对应远端仍存在的商品。
			liveRule, liveCard := itemRuleFixture(t, store, userID, cookieID, "live", false)
			assertCardInUse(t, store, singleCard, 1, 0)
			assertCardInUse(t, store, syncCard, 1, 0)

			// err 保存单个商品删除错误。
			if err := store.Items.Delete(ctx, cookieID, "single"); err != nil {
				t.Fatal(err)
			}
			assertCleanupCount(t, store, 0, `SELECT COUNT(*) FROM automation_rules WHERE id=?`, singleRule)
			assertCleanupCount(t, store, 1, `SELECT COUNT(*) FROM automation_rules WHERE id=?`, syncRule)
			// err 保存解除引用后的卡密删除错误。
			if err := store.Cards.Delete(ctx, singleCard); err != nil {
				t.Fatal(err)
			}

			// err 保存只保留 live 商品的同步错误。
			if _, err := store.Items.SyncFromRemote(ctx, cookieID, []ItemInfoRow{{ItemID: "live"}}); err != nil {
				t.Fatal(err)
			}
			assertCleanupCount(t, store, 0, `SELECT COUNT(*) FROM automation_rules WHERE id=?`, syncRule)
			assertCleanupCount(t, store, 0, `SELECT COUNT(*) FROM automation_action_template_bindings WHERE card_id=?`, syncCard)
			assertCleanupCount(t, store, 1, `SELECT COUNT(*) FROM automation_rules WHERE id=? AND deleted_at IS NULL AND enabled=1`, liveRule)
			assertCleanupCount(t, store, 1, `SELECT COUNT(*) FROM automation_rules WHERE id=? AND deleted_at IS NOT NULL AND enabled=0`, keptRule)
			// err 保存同步清理后的卡密删除错误。
			if err := store.Cards.Delete(ctx, syncCard); err != nil {
				t.Fatal(err)
			}
			assertCardInUse(t, store, keptCard, 0, 1)

			// err 保存运行收尾写入错误。
			if _, err := store.DB.ExecContext(ctx, `UPDATE automation_runs SET status='success' WHERE rule_id=?`, keptRule); err != nil {
				t.Fatal(err)
			}
			// err 保存空远端列表的同步错误；空列表是合法的全量清理。
			if _, err := store.Items.SyncFromRemote(ctx, cookieID, nil); err != nil {
				t.Fatal(err)
			}
			assertCleanupCount(t, store, 0, `SELECT COUNT(*) FROM automation_rules WHERE id IN (?,?)`, keptRule, liveRule)
			// cardID 遍历应全部解除引用的卡密。
			for _, cardID := range []int64{keptCard, liveCard} {
				// err 保存最终卡密删除错误。
				if err := store.Cards.Delete(ctx, cardID); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestMultiDB_ItemDeletedRulesUpgrade 为 t 验证迁移 00070 清理 00043 之后的残留，并保留待处理运行。
func TestMultiDB_ItemDeletedRulesUpgrade(t *testing.T) {
	// target 是当前可用的隔离数据库。
	for _, target := range allTestTargets(t) {
		// t 管理当前方言的升级场景，不并行修改 Goose 配置。
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// store、ctx 提供仓储和同步上下文。
			store, ctx := target.store, context.Background()
			// subdir、gooseDialect 指定当前方言迁移位置。
			subdir, gooseDialect := migrationTestSubdir(t, target.dialect)
			// err 保存 Goose 方言设置错误。
			if err := goose.SetDialect(gooseDialect); err != nil {
				t.Fatal(err)
			}
			goose.SetBaseFS(migrationsFS)
			// err 保存回退到清理迁移之前的错误。
			if err := goose.DownTo(store.DB, "migrations/"+subdir, 69); err != nil {
				t.Fatal(err)
			}
			// userID、cookieID 是虚构账号归属。
			userID, cookieID := seedAccount(t, store)
			// staleRule、staleCard 是旧版商品删除遗留的残留。
			staleRule, staleCard := itemRuleFixture(t, store, userID, cookieID, "stale", false)
			// keptRule、keptCard 是带人工核对运行的残留。
			keptRule, keptCard := itemRuleFixture(t, store, userID, cookieID, "kept", false)
			insertReviewRun(t, store, keptRule, cookieID, "kept")
			// err 模拟旧版本只做逻辑删除。
			if _, err := store.DB.ExecContext(ctx, `UPDATE automation_rules SET deleted_at=CURRENT_TIMESTAMP,enabled=0`); err != nil {
				t.Fatal(err)
			}
			// err 保存启动迁移错误。
			if err := Migrate(ctx, store.DB, target.dialect); err != nil {
				t.Fatal(err)
			}
			assertCleanupCount(t, store, 0, `SELECT COUNT(*) FROM automation_rules WHERE id=?`, staleRule)
			assertCleanupCount(t, store, 1, `SELECT COUNT(*) FROM automation_rules WHERE id=?`, keptRule)
			// err 保存升级后卡密删除错误。
			if err := store.Cards.Delete(ctx, staleCard); err != nil {
				t.Fatal(err)
			}
			assertCardInUse(t, store, keptCard, 0, 1)
		})
	}
}

// TestMultiDB_DeletedRuleIssuesCanOnlyBeCancelled 为 t 验证已删除规则的人工核对运行可见、只能终止，
// 终止后在最后一条待处理运行处理完时清除规则并解除卡密引用。
func TestMultiDB_DeletedRuleIssuesCanOnlyBeCancelled(t *testing.T) {
	// target 是当前可用的隔离数据库。
	for _, target := range allTestTargets(t) {
		// t 管理当前方言的资源与断言。
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// store、ctx 提供仓储和同步上下文。
			store, ctx := target.store, context.Background()
			// userID、cookieID 是虚构账号归属。
			userID, cookieID := seedAccount(t, store)
			// ruleID、cardID 是带两条待处理运行的商品级规则及其卡密。
			ruleID, cardID := itemRuleFixture(t, store, userID, cookieID, "pending", false)
			// runIDs 保存两条待处理运行主键。
			var runIDs []int64
			// key 区分两条运行的订单。
			for _, key := range []string{"first", "second"} {
				// runID、started、err 经真实入口创建运行与独立执行守卫。
				runID, started, err := store.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: cookieID, OrderID: key, TriggerType: "paid", TriggerKey: key})
				if err != nil || !started {
					t.Fatal(started, err)
				}
				// err 保存把运行置为人工核对的写入错误。
				if _, err := store.DB.ExecContext(ctx, `UPDATE automation_runs SET status='needs_review' WHERE id=?`, runID); err != nil {
					t.Fatal(err)
				}
				runIDs = append(runIDs, runID)
			}
			// err 保存商品删除错误。
			if err := store.Items.Delete(ctx, cookieID, "pending"); err != nil {
				t.Fatal(err)
			}
			// issues、err 是删除后的人工核对列表。
			issues, _, err := store.Automation.ListIssues(ctx, userID)
			if err != nil || len(issues) != 2 {
				t.Fatalf("issues=%+v err=%v", issues, err)
			}
			// issue 逐条验证删除标记和受限处理方式。
			for _, issue := range issues {
				if !issue.RuleDeleted || len(issue.AllowedResolutions) != 1 || issue.AllowedResolutions[0] != "cancel" {
					t.Fatalf("已删除规则的异常=%+v", issue)
				}
			}
			// resolution 是会让运行重新依赖已删除规则的处理方式。
			for _, resolution := range []string{"retry", "continue"} {
				// err 保存应被拒绝的处理结果。
				if err := store.Automation.ResolveRunIssue(ctx, userID, runIDs[0], resolution); err == nil {
					t.Fatalf("%s 应被拒绝", resolution)
				}
			}
			// err 保存跨用户终止结果。
			if err := store.Automation.ResolveRunIssue(ctx, userID+999, runIDs[0], "cancel"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("跨用户终止 err=%v", err)
			}
			// err 保存终止第一条运行的错误。
			if err := store.Automation.ResolveRunIssue(ctx, userID, runIDs[0], "cancel"); err != nil {
				t.Fatal(err)
			}
			assertCardInUse(t, store, cardID, 0, 1)
			// err 保存终止最后一条运行的错误。
			if err := store.Automation.ResolveRunIssue(ctx, userID, runIDs[1], "cancel"); err != nil {
				t.Fatal(err)
			}
			assertCleanupCount(t, store, 0, `SELECT COUNT(*) FROM automation_rules WHERE id=?`, ruleID)
			assertCleanupCount(t, store, 0, `SELECT COUNT(*) FROM automation_runs WHERE rule_id=?`, ruleID)
			assertCleanupCount(t, store, 2, `SELECT COUNT(*) FROM order_automation_guards WHERE cookie_id=?`, cookieID)
			// err 保存解除引用后的卡密删除错误。
			if err := store.Cards.Delete(ctx, cardID); err != nil {
				t.Fatal(err)
			}
		})
	}
}
