package db

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// seedManualRepair 在 t 的 store 中构造 #159 场景：真实卖家账号 repair-seller 的订单错挂在同用户账号 A 名下，
// A 已对它执行过自动发货（system_shipped=1、已发货时间、求评价计数、运行记录与守卫）。
// 返回管理用户、A 的运行标识、当前旧快照与卖家已售事实；全部为虚构数据，不发起平台请求。
func seedManualRepair(t *testing.T, store *Store) (int64, int64, OrderOwnership, OrderUpsertOpts) {
	t.Helper()
	// ctx 用于夹具初始化。
	ctx := context.Background()
	// userID、expected、options 复用自动恢复夹具，再改造成带发货痕迹的错挂订单。
	userID, expected, options := seedOwnershipRepair(t, store)
	if // err 保存改造旧订单的写入错误。
	_, err := store.DB.ExecContext(ctx, `UPDATE orders SET deleted_at=NULL,buyer_id='real-buyer',order_status='shipped',
		system_shipped=1,review_request_count=1,last_review_request_at='old-review-request' WHERE order_id='repair-order'`); err != nil {
		t.Fatal(err)
	}
	expected.Deleted, expected.BuyerID = false, "real-buyer"
	options.BuyerID = "real-buyer"
	// ruleID、ruleErr 提供 A 运行所需的规则外键。
	ruleID, ruleErr := store.Automation.Create(ctx, AutomationRuleInput{UserID: userID, CookieID: expected.CookieID, Name: "A 付款发货", TriggerType: "order_paid", Enabled: true})
	if ruleErr != nil {
		t.Fatal(ruleErr)
	}
	// runID、started、startErr 是 A 对该订单仍处于运行中的记录，同时写入 A 的守卫。
	runID, started, startErr := store.Automation.TryStartRun(ctx, AutomationRun{RuleID: ruleID, CookieID: expected.CookieID, OrderID: expected.OrderID, TriggerType: "order_paid", TriggerKey: "a-paid"})
	if startErr != nil || !started {
		t.Fatalf("创建 A 运行失败: %v", startErr)
	}
	return userID, runID, expected, options
}

// TestMultiDB_ApprovedOwnershipRecovery 验证三方言下人工确认后迁移保留发货痕迹、清空旧会话、停用旧运行、写审计并消费确认。
func TestMultiDB_ApprovedOwnershipRecovery(t *testing.T) {
	// target 是独立数据库目标。
	for _, target := range allTestTargets(t) {
		// t 接收当前方言的断言。
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// store、ctx 提供当前方言的仓储和操作生命周期。
			store, ctx := target.store, context.Background()
			// userID、runID、expected、options 是带发货痕迹的错挂夹具。
			userID, runID, expected, options := seedManualRepair(t, store)
			// 自动恢复必须仍然拒绝：旧账号不是平台买家且有发货痕迹。
			if err := store.Orders.RecoverSoldOwnership(ctx, userID, options.CookieID, expected, options); err == nil {
				t.Fatal("自动恢复不应放行带发货痕迹的错挂订单")
			}
			// 没有确认时人工迁移视为确认失效。
			if err := store.Orders.RecoverApprovedOwnership(ctx, userID, options.CookieID, expected, options); !errors.Is(err, ErrOwnershipApprovalStale) {
				t.Fatalf("无确认应失效: %v", err)
			}
			// approval、err 是保存后的确认快照。
			approval, err := store.Orders.SaveOwnershipApproval(ctx, userID, expected.OrderID, options.CookieID)
			if err != nil || approval.ExpectedCookieID != expected.CookieID || approval.ExpectedVersion != expected.Version || approval.ApprovedAt <= 0 {
				t.Fatalf("保存确认 approval=%+v err=%v", approval, err)
			}
			if // got、found、err 是读回的确认。
			got, found, err := store.Orders.GetOwnershipApproval(ctx, userID, expected.OrderID); err != nil || !found || got != approval {
				t.Fatalf("读回确认 got=%+v found=%v err=%v", got, found, err)
			}
			if // found、err 验证其他用户看不到确认。
			_, found, err := store.Orders.GetOwnershipApproval(ctx, userID+1000, expected.OrderID); err != nil || found {
				t.Fatalf("跨用户不应读到确认 found=%v err=%v", found, err)
			}
			if // err 是人工确认后的迁移结果。
			err := store.Orders.RecoverApprovedOwnership(ctx, userID, options.CookieID, expected, options); err != nil {
				t.Fatal(err)
			}
			// order、err 是迁移后的订单。
			order, err := store.Orders.Get(ctx, expected.OrderID)
			if err != nil || order.CookieID != options.CookieID || !order.SystemShipped || order.ShippedAt != "old-shipped" ||
				order.ChatID != "" || order.ReviewRequestCount != 1 || order.Amount != "12.50" || order.OrderStatus != "shipped" {
				t.Fatalf("迁移结果不正确 order=%+v err=%v", order, err)
			}
			// run、runErr 是 A 被停用的运行。
			run, runErr := store.Automation.GetRun(ctx, runID)
			if runErr != nil || run.Status != "canceled" || !strings.Contains(run.ErrorMessage, "人工确认改挂") {
				t.Fatalf("A 的运行应被停用 run=%+v err=%v", run, runErr)
			}
			// kind、audit 是审计记录的迁移类型与旧上下文。
			var kind, audit string
			if // err 保存审计读取错误。
			err := store.DB.QueryRowContext(ctx, `SELECT repair_kind,old_fields_json FROM order_ownership_repairs WHERE order_id=?`, expected.OrderID).Scan(&kind, &audit); err != nil {
				t.Fatal(err)
			}
			if kind != "manual_approved" || !strings.Contains(audit, "buyer-chat") || !strings.Contains(audit, `"approved_at"`) {
				t.Fatalf("审计不正确 kind=%s audit=%s", kind, audit)
			}
			if // found、err 验证确认已被消费。
			_, found, err := store.Orders.GetOwnershipApproval(ctx, userID, expected.OrderID); err != nil || found {
				t.Fatalf("迁移后确认应被删除 found=%v err=%v", found, err)
			}
			// 重放旧快照必须失效，不能二次迁移。
			if err := store.Orders.RecoverApprovedOwnership(ctx, userID, options.CookieID, expected, options); !errors.Is(err, ErrOwnershipApprovalStale) {
				t.Fatalf("重放应失效: %v", err)
			}
		})
	}
}

// TestOwnershipApprovalSaveRules 验证确认保存的归属校验、覆盖写入、撤销幂等与删除账号清理。
func TestOwnershipApprovalSaveRules(t *testing.T) {
	// store、cleanup 是隔离 SQLite 数据库。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本用例的数据库操作。
	ctx := context.Background()
	// userID、expected、options 是错挂夹具。
	userID, _, expected, options := seedManualRepair(t, store)
	if // err 验证目标是当前归属账号时拒绝。
	_, err := store.Orders.SaveOwnershipApproval(ctx, userID, expected.OrderID, expected.CookieID); !errors.Is(err, ErrOwnershipApprovalSameAccount) {
		t.Fatalf("同账号应拒绝: %v", err)
	}
	if // err 验证目标账号不存在或不属于该用户时拒绝。
	_, err := store.Orders.SaveOwnershipApproval(ctx, userID, expected.OrderID, "no-such-account"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("他人或不存在的账号应拒绝: %v", err)
	}
	if // err 验证其他用户不能确认本用户订单。
	_, err := store.Orders.SaveOwnershipApproval(ctx, userID+1000, expected.OrderID, options.CookieID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("越权确认应视为不存在: %v", err)
	}
	if // err 验证不存在的订单。
	_, err := store.Orders.SaveOwnershipApproval(ctx, userID, "absent", options.CookieID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在订单: %v", err)
	}
	if // err 保存第三个同用户账号创建错误。
	err := store.Cookies.CreateOwned(ctx, "repair-third", "fixture", userID); err != nil {
		t.Fatal(err)
	}
	if // err 是首次确认。
	_, err := store.Orders.SaveOwnershipApproval(ctx, userID, expected.OrderID, "repair-third"); err != nil {
		t.Fatal(err)
	}
	// 确认目标是 repair-third 时，repair-seller 的同步不能消费它。
	if err := store.Orders.RecoverApprovedOwnership(ctx, userID, options.CookieID, expected, options); !errors.Is(err, ErrOwnershipApprovalStale) {
		t.Fatalf("目标不符应失效: %v", err)
	}
	// overwritten、err 是覆盖为卖家账号后的确认。
	overwritten, err := store.Orders.SaveOwnershipApproval(ctx, userID, expected.OrderID, options.CookieID)
	if err != nil || overwritten.TargetCookieID != options.CookieID {
		t.Fatalf("覆盖确认 %+v err=%v", overwritten, err)
	}
	// rows 是同一订单的确认行数，覆盖后只能有一条。
	var rows int
	if // err 保存计数错误。
	err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM order_ownership_approvals WHERE order_id=?`, expected.OrderID).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("确认应只有一条 rows=%d err=%v", rows, err)
	}
	// 撤销后可重复撤销。
	for range 2 {
		if // err 保存本步骤的错误，用于断言预期的成功或拒绝
		err := store.Orders.DeleteOwnershipApproval(ctx, userID, expected.OrderID); err != nil {
			t.Fatal(err)
		}
	}
	if // found、err 验证已撤销。
	_, found, err := store.Orders.GetOwnershipApproval(ctx, userID, expected.OrderID); err != nil || found {
		t.Fatalf("撤销后不应存在 found=%v err=%v", found, err)
	}
	// 删除目标账号时清理确认。
	if _, err := store.Orders.SaveOwnershipApproval(ctx, userID, expected.OrderID, "repair-third"); err != nil {
		t.Fatal(err)
	}
	if // err 保存本步骤的错误，用于断言预期的成功或拒绝
	err := store.Cookies.Delete(ctx, "repair-third"); err != nil {
		t.Fatal(err)
	}
	if // found、err 验证删除账号后确认被清理。
	_, found, err := store.Orders.GetOwnershipApproval(ctx, userID, expected.OrderID); err != nil || found {
		t.Fatalf("删除目标账号后确认应被清理 found=%v err=%v", found, err)
	}
}

// TestApprovedOwnershipRecoveryRefusals 验证人工确认仍不能放行的情况，以及拒绝后订单与确认都保持原样。
func TestApprovedOwnershipRecoveryRefusals(t *testing.T) {
	// cases 是每种拒绝的夹具改造与期望错误。
	cases := []struct {
		// name 是子测试名。
		name string
		// mutate 在保存确认后改造数据库。
		mutate func(t *testing.T, store *Store, userID int64, expected OrderOwnership, sellerID string)
		// want 是期望的错误。
		want error
	}{
		{"未解决补偿", func(t *testing.T, store *Store, _ int64, expected OrderOwnership, _ string) {
			if // err 保存本步骤的错误，用于断言预期的成功或拒绝
			_, err := store.DB.Exec(`INSERT INTO order_reconciliations(id,order_id,cookie_id,kind,status,error_message) VALUES('r1',?,?,'ship','pending','')`, expected.OrderID, expected.CookieID); err != nil {
				t.Fatal(err)
			}
		}, ErrOrderRecoveryUnsafe},
		{"卖家账号已有运行", func(t *testing.T, store *Store, userID int64, expected OrderOwnership, sellerID string) {
			// ruleID、err 是卖家账号的规则。
			ruleID, err := store.Automation.Create(context.Background(), AutomationRuleInput{UserID: userID, CookieID: sellerID, Name: "B 付款发货", TriggerType: "order_paid", Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			// TryStartRun 会因订单归属 A 而拒绝 B，这里直接写入历史运行，模拟错挂前 B 已留下的痕迹。
			if _, err := store.DB.Exec(`INSERT INTO automation_runs(rule_id,cookie_id,order_id,trigger_type,trigger_key,status) VALUES(?,?,?,'order_paid','b-paid','success')`, ruleID, sellerID, expected.OrderID); err != nil {
				t.Fatal(err)
			}
		}, ErrOrderRecoveryUnsafe},
		{"卖家账号有待执行任务", func(t *testing.T, store *Store, _ int64, expected OrderOwnership, sellerID string) {
			if // err 保存本步骤的错误，用于断言预期的成功或拒绝
			_, err := store.DB.Exec(`INSERT INTO automation_pending_tasks(task_key,cookie_id,trigger_type,task_json,error_message) VALUES(?,?,'order_paid','{}','')`, "paid:"+expected.OrderID, sellerID); err != nil {
				t.Fatal(err)
			}
		}, ErrOrderRecoveryUnsafe},
		{"确认后订单被改写", func(t *testing.T, store *Store, _ int64, expected OrderOwnership, _ string) {
			if // err 保存本步骤的错误，用于断言预期的成功或拒绝
			_, err := store.DB.Exec(`UPDATE orders SET version=version+1 WHERE order_id=?`, expected.OrderID); err != nil {
				t.Fatal(err)
			}
		}, ErrOwnershipApprovalStale},
	}
	// tc 是当前拒绝场景。
	for _, tc := range cases {
		// t 接收当前场景的断言。
		t.Run(tc.name, func(t *testing.T) {
			// store、cleanup 是隔离 SQLite 数据库。
			store, cleanup := newTestDB(t)
			defer cleanup()
			// ctx 控制本用例的数据库操作。
			ctx := context.Background()
			// userID、expected、options 是错挂夹具。
			userID, _, expected, options := seedManualRepair(t, store)
			if // err 保存本步骤的错误，用于断言预期的成功或拒绝
			_, err := store.Orders.SaveOwnershipApproval(ctx, userID, expected.OrderID, options.CookieID); err != nil {
				t.Fatal(err)
			}
			tc.mutate(t, store, userID, expected, options.CookieID)
			if // err 是被拒绝的迁移结果。
			err := store.Orders.RecoverApprovedOwnership(ctx, userID, options.CookieID, expected, options); !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
			// order、err 是拒绝后的订单，归属与发货标记不得变化。
			order, err := store.Orders.Get(ctx, expected.OrderID)
			if err != nil || order.CookieID != expected.CookieID || !order.SystemShipped || order.ChatID != "buyer-chat" {
				t.Fatalf("拒绝后订单不应变化 order=%+v err=%v", order, err)
			}
			if // found、err 验证确认保留，用户处理后可再次同步。
			_, found, err := store.Orders.GetOwnershipApproval(ctx, userID, expected.OrderID); err != nil || !found {
				t.Fatalf("拒绝后确认应保留 found=%v err=%v", found, err)
			}
		})
	}
}
