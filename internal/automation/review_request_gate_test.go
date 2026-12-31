package automation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestReviewRequestRefundGate 用本地订单和假发送器验证关闭终态、入队后退款、重试与正常提醒，绝不访问平台。
func TestReviewRequestRefundGate(t *testing.T) {
	// scenario 是订单变更发生的阶段；每个子测试有独立数据库和发送记录。
	for _, scenario := range []string{"before_queue", "after_queue", "delayed", "retry", "legitimate"} {
		// t 是隔离场景的测试生命周期。
		t.Run(scenario, func(t *testing.T) {
			// fixture、cleanup 提供真实运行协调器及本地假发送器。
			fixture, cleanup := newPaidGateFixture(t)
			defer cleanup()
			fixture.seedOrder(t, "review-refund", "shipped", true)
			// ctx 控制本次同步测试；task 固化退款前的入队快照。
			ctx := context.Background()
			// task 固化退款前的账号与收件身份，后续不得借此绕过最新订单事实。
			task := Task{Source: "scheduler", AccountID: "gate-acc", OrderID: "review-refund", ItemID: "gate-item", BuyerID: "gate-buyer", ChatID: "gate-chat", TriggerType: TriggerReviewMissingTimeout, Raw: map[string]any{"attempt": 1}}
			// action 是唯一允许触达假发送器的求评价文本动作。
			action := db.AutomationAction{ActionType: ActionSendText, MessageTemplate: "请评价", Enabled: true}
			// rule、readErr 读取夹具属主身份，用于创建独立的真实求评价规则。
			rule, readErr := fixture.store.Automation.Get(ctx, fixture.ruleID)
			if readErr != nil {
				t.Fatal(readErr)
			}
			// delaySeconds 仅在延迟场景中配置真实持久化延迟动作。
			delaySeconds := 0
			if scenario == "delayed" {
				delaySeconds = 60
			}
			// reviewID、createErr 保存求评价规则身份和写入错误，保证延期重放读取相同规则。
			reviewID, createErr := fixture.store.Automation.Create(ctx, db.AutomationRuleInput{UserID: rule.UserID, CookieID: task.AccountID, ItemID: task.ItemID, Name: "退款求评价回归", TriggerType: TriggerReviewMissingTimeout, Enabled: true, Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "请评价", Enabled: true, DelaySeconds: delaySeconds}}})
			if createErr != nil {
				t.Fatal(createErr)
			}
			rule, readErr = fixture.store.Automation.Get(ctx, reviewID)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if scenario == "delayed" {
				// delayErr 必须证明任务实际进入延迟队列而尚未发送。
				if delayErr := fixture.center.executeRule(ctx, task, *rule); !errors.Is(delayErr, errAutomationDeferred) {
					t.Fatalf("expected delayed run: %v", delayErr)
				}
			}
			if scenario == "retry" {
				fixture.sender.err = ErrMessageNotSent
				// retryErr 证明首次外部动作明确失败，后续旧事件可进入重试链路。
				if retryErr := fixture.center.executeRule(ctx, task, *rule); retryErr == nil {
					t.Fatal("expected first attempt to fail")
				}
				fixture.sender.err = nil
			}
			if scenario != "legitimate" {
				// writeErr 模拟退款成功的权威状态持久化，保留历史发货事实。
				if writeErr := fixture.store.Orders.Upsert(ctx, task.OrderID, db.OrderUpsertOpts{CookieID: task.AccountID, OrderStatus: "cancelled", PlatformSnapshot: true}); writeErr != nil {
					t.Fatal(writeErr)
				}
				// intakeErr 验证统一事件入口在写入旧事实及账号暂停入队前也拒绝退款任务。
				if intakeErr := fixture.center.HandleTask(ctx, task); !errors.Is(intakeErr, errActionNotPerformed) {
					t.Fatalf("expected blocked event intake: %v", intakeErr)
				}
			}
			if scenario == "after_queue" || scenario == "delayed" {
				if scenario == "delayed" {
					// dueErr 把真实延迟队列推进到可领取时刻，不等待墙钟，也不访问平台。
					if _, dueErr := fixture.store.DB.ExecContext(ctx, `UPDATE automation_pending_tasks SET due_at=0`); dueErr != nil {
						t.Fatal(dueErr)
					}
					NewScheduler(fixture.center).scanDeferredTasks(ctx)
				}
				// sendErr 验证即使绕过准备阶段，最终发送边界仍读取退款后的事实。
				_, sendErr := fixture.center.runs.executeActionNow(ctx, task, action, shipmentDeliveryProof{})
				if !errors.Is(sendErr, errActionNotPerformed) {
					t.Fatalf("expected blocked dispatch: %v", sendErr)
				}
			} else {
				// runErr 验证新任务与旧事件重试都通过同一准备门禁。
				runErr := fixture.center.executeRule(ctx, task, *rule)
				if scenario == "legitimate" && runErr != nil {
					t.Fatal(runErr)
				}
				if scenario != "legitimate" && !errors.Is(runErr, errActionNotPerformed) {
					t.Fatalf("expected blocked run: %v", runErr)
				}
			}
			// want 是本场景允许的真实假发送次数；退款场景必须为零。
			want := 0
			if scenario == "legitimate" {
				want = 1
			}
			if len(fixture.sender.texts) != want {
				t.Fatalf("fake sends=%d want=%d", len(fixture.sender.texts), want)
			}
		})
	}
}

// TestReviewRequestClosedRuleNotDue 验证已关闭和历史数字退款终态即使保留发货时间也不再成为计划候选。
func TestReviewRequestClosedRuleNotDue(t *testing.T) {
	// status 覆盖现行状态与所有映射到已关闭的历史平台码。
	for _, status := range []string{"cancelled", "6", "8", "10", "12"} {
		if reviewRequestRuleDue(db.Order{OrderStatus: status, SystemShipped: true, ShippedAt: time.Now().UTC().Format(time.RFC3339)}, db.AutomationRule{ConfigJSON: `{"after_shipped_hours":0}`}) {
			t.Fatalf("closed order must not be due: %s", status)
		}
	}
}

// TestReviewRequestStoredStateBoundary 验证状态兼容、未知状态失败即停、账号与收件身份隔离，以及读取失败不会放行。
func TestReviewRequestStoredStateBoundary(t *testing.T) {
	// fixture、cleanup 提供仅使用本地 SQLite 的运行协调器。
	fixture, cleanup := newPaidGateFixture(t)
	defer cleanup()
	fixture.seedOrder(t, "review-boundary", "shipped", true)
	// ctx 是同步读取生命周期；task 是发送前需要匹配的收件快照。
	ctx := context.Background()
	// task 不携带凭证，订单身份必须与仓储一致。
	task := Task{AccountID: "gate-acc", OrderID: "review-boundary", BuyerID: "gate-buyer", ChatID: "gate-chat", TriggerType: TriggerReviewMissingTimeout}
	// status 覆盖已知非关闭状态及历史数字码，退款中和部分处理不在本次修改范围。
	for _, status := range []string{"processing", "pending_ship", "shipped", "completed", "refunding", "partial_success", "partial_pending_finalize", "3", "4", "5", "unknown", "future", "cancelled", "6", "8", "10", "12"} {
		// writeErr 直接设置原始库内状态，覆盖历史数字码与未知外部取值。
		if _, writeErr := fixture.store.DB.ExecContext(ctx, `UPDATE orders SET order_status=? WHERE order_id=?`, status, task.OrderID); writeErr != nil {
			t.Fatal(writeErr)
		}
		// blocked 表示不能证明订单可继续索评。
		blocked := status == "unknown" || status == "future" || db.NormalizeOrderStatus(status) == "cancelled"
		// gateErr 验证所有已知和未知状态都按既有归一契约判定。
		if gateErr := fixture.center.runs.validateReviewRequestOrder(ctx, task); (gateErr != nil) != blocked {
			t.Fatalf("status=%s blocked=%v err=%v", status, blocked, gateErr)
		}
	}
	// changed 是账号、买家、会话分别被替换及订单缺失的过期任务。
	for _, changed := range []Task{
		{AccountID: "other", OrderID: task.OrderID, BuyerID: task.BuyerID, ChatID: task.ChatID, TriggerType: task.TriggerType},
		{AccountID: task.AccountID, OrderID: task.OrderID, BuyerID: "other", ChatID: task.ChatID, TriggerType: task.TriggerType},
		{AccountID: task.AccountID, OrderID: task.OrderID, BuyerID: task.BuyerID, ChatID: "other", TriggerType: task.TriggerType},
		{AccountID: task.AccountID, OrderID: "missing", TriggerType: task.TriggerType},
	} {
		// gateErr 验证身份变化不会把消息发送给快照中的旧买家。
		if gateErr := fixture.center.runs.validateReviewRequestOrder(ctx, changed); !errors.Is(gateErr, errActionNotPerformed) {
			t.Fatalf("identity or missing order must block: %v", gateErr)
		}
	}
	// gateErr 确保非求评价流程不新增订单读取或状态限制。
	if gateErr := fixture.center.runs.validateReviewRequestOrder(ctx, Task{TriggerType: TriggerOrderPaid}); gateErr != nil {
		t.Fatalf("unrelated automation must remain unchanged: %v", gateErr)
	}
	// closeErr 制造确定性的本地仓储故障，验证失败不会默认放行。
	if closeErr := fixture.store.DB.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	// gateErr 必须保留明确未执行语义，数据库故障绝不能放行。
	if gateErr := fixture.center.runs.validateReviewRequestOrder(ctx, task); !errors.Is(gateErr, errActionNotPerformed) {
		t.Fatalf("read failure must block: %v", gateErr)
	}
	if len(fixture.sender.texts) != 0 {
		t.Fatal("boundary validation must never send")
	}
}

// TestReviewedOrderCancelsReviewRequestRun 验证买家已评价或订单有退款后，等待中的求评价运行被取消收口，任务按跳过返回且不再发送。
func TestReviewedOrderCancelsReviewRequestRun(t *testing.T) {
	// entry 是携带运行主键的任务进入系统的两条路径：延期重放与恢复扫描。
	for _, entry := range []string{"deferred", "recovery", "refunded_deferred", "refunded_recovery"} {
		t.Run(entry, func(t *testing.T) {
			// fixture、cleanup 提供真实协调器与本地假发送器。
			fixture, cleanup := newPaidGateFixture(t)
			defer cleanup()
			fixture.seedOrder(t, "reviewed", "completed", true)
			// ctx 是同步测试上下文。
			ctx := context.Background()
			// base、readErr 是夹具规则及读取错误，用于取得属主。
			base, readErr := fixture.store.Automation.Get(ctx, fixture.ruleID)
			if readErr != nil {
				t.Fatal(readErr)
			}
			// task 是求评价任务。
			task := Task{Source: "scheduler", AccountID: "gate-acc", OrderID: "reviewed", ItemID: "gate-item", BuyerID: "gate-buyer", ChatID: "gate-chat", TriggerType: TriggerReviewMissingTimeout, Raw: map[string]any{"attempt": 1}}
			// reviewID、createErr 是带延迟的求评价规则及创建错误。
			reviewID, createErr := fixture.store.Automation.Create(ctx, db.AutomationRuleInput{UserID: base.UserID, CookieID: task.AccountID, ItemID: task.ItemID, Name: "已评价收口", TriggerType: TriggerReviewMissingTimeout, Enabled: true, Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "请评价", Enabled: true, DelaySeconds: 60}}})
			if createErr != nil {
				t.Fatal(createErr)
			}
			// rule、ruleErr 是完整规则及读取错误。
			rule, ruleErr := fixture.store.Automation.Get(ctx, reviewID)
			if ruleErr != nil {
				t.Fatal(ruleErr)
			}
			if delayErr := fixture.center.executeRule(ctx, task, *rule); !errors.Is(delayErr, errAutomationDeferred) { // delayErr 应表明运行已进入延迟队列。
				t.Fatalf("expected delayed run: %v", delayErr)
			}
			// fact 是使求评价不再需要的订单事实：买家已评价，或订单标注有退款。
			fact := `buyer_reviewed_at='2026-12-23 00:00:00'`
			if strings.HasPrefix(entry, "refunded") {
				fact = `has_refund=1`
			}
			// reviewErr 是写入该事实的错误。
			if _, reviewErr := fixture.store.DB.ExecContext(ctx, `UPDATE orders SET `+fact+` WHERE order_id=?`, task.OrderID); reviewErr != nil {
				t.Fatal(reviewErr)
			}
			// runID 是等待中的运行主键。
			var runID int64
			if scanErr := fixture.store.DB.QueryRowContext(ctx, `SELECT id FROM automation_runs WHERE rule_id=?`, reviewID).Scan(&runID); scanErr != nil { // scanErr 是运行读取错误。
				t.Fatal(scanErr)
			}
			task.Raw["automation_run_id"] = runID
			// resultErr 是重放结果，已评价必须视为正常跳过。
			var resultErr error
			if strings.HasSuffix(entry, "deferred") {
				resultErr = fixture.center.HandleTask(ctx, task)
			} else {
				resultErr = fixture.center.executeRule(ctx, task, *rule)
			}
			// run、runErr 是收口后的运行及读取错误。
			run, runErr := fixture.store.Automation.GetRun(ctx, runID)
			if resultErr != nil || runErr != nil || run.Status != "canceled" || len(fixture.sender.texts) != 0 {
				t.Fatalf("result=%v run=%+v runErr=%v sends=%d", resultErr, run, runErr, len(fixture.sender.texts))
			}
			// repeatErr 验证运行已收口后重复投递仍安全跳过。
			if repeatErr := fixture.center.HandleTask(ctx, task); repeatErr != nil {
				t.Fatal(repeatErr)
			}
			delete(task.Raw, "automation_run_id")
			if freshErr := fixture.center.HandleTask(ctx, task); freshErr != nil { // freshErr 验证没有既有运行的新任务同样跳过。
				t.Fatal(freshErr)
			}
			task.Raw["automation_run_id"] = runID + 999
			if missingErr := fixture.center.HandleTask(ctx, task); missingErr == nil { // missingErr 验证运行读取失败不会被当作已收口。
				t.Fatal("运行不存在时应返回错误")
			}
		})
	}
}
