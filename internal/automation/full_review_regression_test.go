package automation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// TestDeliveryFullyHandedOver 覆盖不确定发货后是否允许确认发货的完整性判定。
func TestDeliveryFullyHandedOver(t *testing.T) {
	// message 是一条已生成的发货原文。
	message := []db.AutomationDeliveryMessage{{Kind: "text", Content: "x"}}
	// cases 描述已确认与待核对凭证的组合及期望结论。
	cases := []struct {
		name          string
		proof, review shipmentDeliveryProof
		want          bool
	}{
		{"全部交出", shipmentDeliveryProof{expectedUnits: 2, preparedUnits: 1}, shipmentDeliveryProof{unknownUnits: 1, messages: message}, true},
		{"仍有未发份数", shipmentDeliveryProof{expectedUnits: 3, preparedUnits: 1}, shipmentDeliveryProof{unknownUnits: 1, messages: message}, false},
		{"取卡结果未知没有原文", shipmentDeliveryProof{expectedUnits: 1}, shipmentDeliveryProof{unknownUnits: 1}, false},
		{"没有不确定单位", shipmentDeliveryProof{expectedUnits: 1, preparedUnits: 1}, shipmentDeliveryProof{messages: message}, false},
		{"补取占用中", shipmentDeliveryProof{expectedUnits: 1, refillPending: true}, shipmentDeliveryProof{unknownUnits: 1, messages: message}, false},
		{"计划份数未知", shipmentDeliveryProof{}, shipmentDeliveryProof{unknownUnits: 1, messages: message}, false},
		{"跳过的模板消息计入", shipmentDeliveryProof{expectedUnits: 2, skippedTemplateMessages: []db.AutomationDeliverySkip{{}}}, shipmentDeliveryProof{unknownUnits: 1, messages: message}, true},
	}
	// tc 是当前用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got 是判定结论。
			if got := deliveryFullyHandedOver(actionExecutionResult{proof: tc.proof, reviewProof: tc.review}); got != tc.want {
				t.Fatalf("got=%v want=%v", got, tc.want)
			}
		})
	}
}

// TestRestoreFrozenRunPlan 验证重领运行只使用创建时冻结的动作计划。
func TestRestoreFrozenRunPlan(t *testing.T) {
	// frozen 是运行创建时的任务快照。
	frozen, marshalErr := json.Marshal(Task{AccountID: "acc", OrderID: "o", ActionPlan: []db.AutomationAction{{ActionType: ActionSendCard, CardID: 1}, {ActionType: ActionConfirmShipment}}})
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	// current 返回按现行规则重新生成的任务。
	current := func() Task {
		return Task{AccountID: "acc", OrderID: "o", ActionPlan: []db.AutomationAction{{ActionType: ActionSendCard, CardID: 9}}}
	}
	// task 是恢复冻结计划的任务。
	task := current()
	if err := restoreFrozenRunPlan(&task, &db.AutomationRun{CookieID: "acc", OrderID: "o", ActionCursor: 1, RawEventJSON: string(frozen)}); err != nil || len(task.ActionPlan) != 2 || task.ActionPlan[0].CardID != 1 { // err 保存恢复错误。
		t.Fatalf("应使用冻结计划: plan=%+v err=%v", task.ActionPlan, err)
	}
	task = current()
	if err := restoreFrozenRunPlan(&task, &db.AutomationRun{CookieID: "acc", OrderID: "o", RawEventJSON: "{}"}); err != nil || task.ActionPlan[0].CardID != 9 { // err 保存恢复错误。
		t.Fatalf("零进度运行应沿用现行计划: %v", err)
	}
	task = current()
	if err := restoreFrozenRunPlan(&task, &db.AutomationRun{CookieID: "acc", OrderID: "o", RawEventJSON: string(frozen)}); err != nil || task.ActionPlan[0].CardID != 9 { // err 保存恢复错误。
		t.Fatalf("零进度运行不得沿用改正前的计划: %+v err=%v", task.ActionPlan, err)
	}
	task = current()
	// prepared 是已取得卡密但尚未发出的运行，更换计划会让已扣减的卡密作废。
	prepared := &db.AutomationRun{CookieID: "acc", OrderID: "o", RawEventJSON: string(frozen), DeliveryProof: db.AutomationDeliveryProof{PreparedUnits: 1}}
	if err := restoreFrozenRunPlan(&task, prepared); err != nil || task.ActionPlan[0].CardID != 1 { // err 保存恢复错误。
		t.Fatalf("已取得卡密的运行应使用冻结计划: %+v err=%v", task.ActionPlan, err)
	}
	// raw 是无法用于已有进度运行的快照。
	for _, raw := range []string{"{}", "{broken", strings.Replace(string(frozen), `"acc"`, `"other"`, 1)} {
		task = current()
		if err := restoreFrozenRunPlan(&task, &db.AutomationRun{CookieID: "acc", OrderID: "o", ActionCursor: 1, SentCount: 1, RawEventJSON: raw}); err == nil { // err 保存恢复错误。
			t.Fatalf("已有进度但快照不可用时必须报错: %s", raw)
		}
	}
}

// TestDelayedActionPersistsCursorInRunSnapshot 验证延迟动作把延迟游标写入运行快照，恢复扫描不会重新等待整段延迟。
func TestDelayedActionPersistsCursorInRunSnapshot(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	// admin、adminErr 是规则所属管理员。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// ruleID 是仅含发卡动作的规则。
	ruleID := uncertainTailRule(t, store, admin.ID, "snap-acc", []db.AutomationActionInput{{ActionType: ActionSendCard, DeliveryCount: 1, Enabled: true}})
	// runID 是待执行运行。
	runID := uncertainTailRun(t, store, ruleID, "snap-acc", "o-snap")
	// run 是执行前的运行。
	run := uncertainTailRunningRun(t, store, runID)
	// executed 统计动作执行次数。
	executed := 0
	// coordinator 给所有动作配置十分钟延迟。
	coordinator := newUncertainTailCoordinatorWithDelay(store, func(context.Context, Task, db.AutomationAction) (actionExecutionResult, error) {
		executed++
		return actionExecutionResult{sent: 1}, nil
	}, func(db.AutomationAction) int { return 600 }, nil)
	// actions 是动作计划。
	actions := []db.AutomationAction{{ActionType: ActionSendCard, Enabled: true, CardID: 1, DeliveryCount: 1}}
	// task 是携带敏感 Cookie 的内存任务。
	task := Task{TriggerType: TriggerOrderPaid, AccountID: "snap-acc", OrderID: "o-snap", ChatID: "c", BuyerID: "b", ItemID: "item-uncertain", CookieStr: "secret-cookie"}
	// deferred、err 是首轮执行结论。
	if _, deferred, err := coordinator.executeRunActions(ctx, task, ruleID, run, actions, false); err != nil || !deferred {
		t.Fatalf("首轮应延期: deferred=%v err=%v", deferred, err)
	}
	// saved、savedErr 是延期后的运行。
	saved, savedErr := store.Automation.GetRun(ctx, runID)
	if savedErr != nil {
		t.Fatal(savedErr)
	}
	if strings.Contains(saved.RawEventJSON, "secret-cookie") {
		t.Fatal("运行快照不得包含 Cookie")
	}
	// restored 是从快照恢复的任务。
	var restored Task
	if err := json.Unmarshal([]byte(saved.RawEventJSON), &restored); err != nil { // err 保存解析错误。
		t.Fatal(err)
	}
	// deferred、err 是用快照重试的结论，不得再次延期。
	if _, deferred, err := coordinator.executeRunActions(ctx, restored, ruleID, saved, actions, false); err != nil || deferred || executed != 1 {
		t.Fatalf("快照重试应直接执行: deferred=%v executed=%d err=%v", deferred, executed, err)
	}
}

// TestSettleRecoveryPreparationFailure 验证前置失败的恢复运行先推迟，达到上限后转人工核对，平台阻断不计入上限。
func TestSettleRecoveryPreparationFailure(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	// admin、adminErr 是规则所属管理员。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// ruleID 是测试规则。
	ruleID := uncertainTailRule(t, store, admin.ID, "prep-acc", []db.AutomationActionInput{{ActionType: ActionSendCard, DeliveryCount: 1, Enabled: true}})
	// runID 是执行中的运行。
	runID := uncertainTailRun(t, store, ruleID, "prep-acc", "o-prep")
	uncertainTailRunningRun(t, store, runID)
	// scheduler 是被测恢复调度器。
	scheduler := NewScheduler(New(store, nil, nil))
	// cancelled 是已经取消的扫描上下文，收口不得受其影响。
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := scheduler.settleRecoveryPreparationFailure(cancelled, runID, errors.New("订单详情缺失")); err != nil { // err 保存推迟错误。
		t.Fatal(err)
	}
	// postponed、postponedErr 是推迟后的运行。
	postponed, postponedErr := store.Automation.GetRun(ctx, runID)
	if postponedErr != nil || postponed.Status != "running" || postponed.LeaseExpiresAt < time.Now().Add(9*time.Minute).Unix() || postponed.LeaseExpiresAt > time.Now().Add(11*time.Minute).Unix() {
		t.Fatalf("应推迟约十分钟: %+v err=%v", postponed, postponedErr)
	}
	if _, err := store.DB.ExecContext(ctx, `UPDATE automation_runs SET attempt_count=? WHERE id=?`, recoveryPreparationMaxAttempts, runID); err != nil { // err 保存夹具改写错误。
		t.Fatal(err)
	}
	// 平台阻断由账号级暂停处理，不得消耗上限。
	if err := scheduler.settleRecoveryPreparationFailure(ctx, runID, &mtop.RiskVerificationError{}); err != nil { // err 保存推迟错误。
		t.Fatal(err)
	}
	if err := scheduler.settleRecoveryPreparationFailure(ctx, runID, errors.New("订单详情缺失")); err != nil { // err 保存隔离错误。
		t.Fatal(err)
	}
	// settled、settledErr 是达到上限后的运行。
	settled, settledErr := store.Automation.GetRun(ctx, runID)
	if settledErr != nil || settled.Status != "needs_review" {
		t.Fatalf("达到上限应转人工核对: %+v err=%v", settled, settledErr)
	}
	// 已离开执行中的运行不再处理。
	if err := scheduler.settleRecoveryPreparationFailure(ctx, runID, errors.New("x")); err != nil { // err 应为空。
		t.Fatal(err)
	}
	if err := scheduler.settleRecoveryPreparationFailure(ctx, 999999, errors.New("x")); err == nil { // err 应提示运行读取失败。
		t.Fatal("运行不存在应报错")
	}
}

// TestManualDeliveryCanRestartAfterZeroSendFailure 验证零发送失败的人工发货可以立即重新执行，且不会被恢复扫描转为人工核对。
func TestManualDeliveryCanRestartAfterZeroSendFailure(t *testing.T) {
	// ctx、store、center、sender、platform、order、cleanup 是人工发货夹具。
	ctx, store, center, sender, platform, order, cleanup := newManualDeliveryFixture(t, "manual-restart")
	defer cleanup()
	sender.err = ErrMessageNotSent
	if sent, err := center.ManualFullDelivery(ctx, order); err == nil || sent != 0 { // sent、err 是首次发货结果。
		t.Fatalf("首次应确定未发送: sent=%d err=%v", sent, err)
	}
	execGapSQL(t, store, `UPDATE automation_runs SET next_retry_at=0`)
	// due、dueErr 是恢复扫描候选，不得包含人工运行。
	due, dueErr := store.Automation.DueRecoveryRuns(ctx, 10)
	if dueErr != nil || len(due) != 0 {
		t.Fatalf("人工运行不得由恢复扫描接管: %+v err=%v", due, dueErr)
	}
	sender.err = nil
	sender.texts = nil
	if sent, err := center.ManualFullDelivery(ctx, order); err != nil || sent != 1 || len(sender.texts) != 1 || platform.consignCalls != 1 { // sent、err 是重新发货结果。
		t.Fatalf("重新发货应成功且只发一次: sent=%d texts=%v err=%v", sent, sender.texts, err)
	}
	if _, err := center.ManualFullDelivery(ctx, order); err == nil { // err 应拒绝重复发货。
		t.Fatal("成功后不得再次发货")
	}
}

// TestReviewRequestSkipsReviewedOrder 验证订单在执行前已评价时不再求评价。
func TestReviewRequestSkipsReviewedOrder(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	if err := store.Orders.Upsert(ctx, "o-reviewed", db.OrderUpsertOpts{CookieID: "cid", BuyerID: "b", ChatID: "c", OrderStatus: "completed"}); err != nil { // err 保存夹具写入错误。
		t.Fatal(err)
	}
	// gate 是只依赖存储的求评价门禁。
	gate := automationRunCoordinator{store: store}
	// task 是求评价任务。
	task := Task{TriggerType: TriggerReviewMissingTimeout, AccountID: "cid", OrderID: "o-reviewed", BuyerID: "b", ChatID: "c"}
	if err := gate.validateReviewRequestOrder(ctx, task); err != nil { // err 应为空。
		t.Fatal(err)
	}
	execGapSQL(t, store, `UPDATE orders SET buyer_reviewed_at='2026-01-01T00:00:00Z' WHERE order_id='o-reviewed'`)
	if err := gate.validateReviewRequestOrder(ctx, task); !errors.Is(err, errActionNotPerformed) { // err 应为确定未执行。
		t.Fatalf("已评价订单应跳过: %v", err)
	}
}

// TestPolishStopsWhenAccountPaused 验证首个商品失败后账号已暂停时，不再尝试下一个商品。
func TestPolishStopsWhenAccountPaused(t *testing.T) {
	// repository 在第一件商品之后报告账号已暂停。
	repository := &accountTaskFlowRepository{immediateClaimed: true, value: "cookie", pausedAfter: 1}
	// client 返回三件在售商品并让每次擦亮失败。
	client := &accountTaskFlowClient{itemResult: &mtop.ItemListResult{Items: []mtop.ItemListItem{{ID: "1"}, {ID: "2"}, {ID: "3"}}}, polishResult: &mtop.AccountTaskResult{Message: "商品暂不可擦亮"}}
	// summary、err 是被中止的擦亮结果。
	summary, err := newAccountTaskFlowCoordinator(repository, client).runAutoPolish(context.Background(), db.AccountTaskSettings{CookieID: "account"}, time.Now(), true)
	if err == nil || !strings.Contains(err.Error(), "已暂停") || summary.Success != 0 || repository.markPolishCalls != 0 {
		t.Fatalf("暂停后应停止: summary=%+v err=%v", summary, err)
	}
}

// TestReclaimedRunUsesCorrectedRule 验证发送前失败的运行在规则改正后重领，按新规则执行并同步运行快照。
func TestReclaimedRunUsesCorrectedRule(t *testing.T) {
	// fixture、cleanup 提供真实协调器与本地假发送器。
	fixture, cleanup := newPaidGateFixture(t)
	defer cleanup()
	fixture.seedOrder(t, "corrected", "completed", true)
	// ctx 是同步测试上下文。
	ctx := context.Background()
	// base、readErr 是夹具规则及读取错误，用于取得属主。
	base, readErr := fixture.store.Automation.Get(ctx, fixture.ruleID)
	if readErr != nil {
		t.Fatal(readErr)
	}
	// task 是求评价任务，动作计划由规则生成。
	task := Task{Source: "scheduler", AccountID: "gate-acc", OrderID: "corrected", ItemID: "gate-item", BuyerID: "gate-buyer", ChatID: "gate-chat", TriggerType: TriggerReviewMissingTimeout, Raw: map[string]any{"attempt": 1}}
	// ruleID、createErr 是文案有误的规则及创建错误。
	ruleID, createErr := fixture.store.Automation.Create(ctx, db.AutomationRuleInput{UserID: base.UserID, CookieID: task.AccountID, ItemID: task.ItemID, Name: "改正规则", TriggerType: TriggerReviewMissingTimeout, Enabled: true, Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "旧文案", Enabled: true}}})
	if createErr != nil {
		t.Fatal(createErr)
	}
	// rule、ruleErr 是完整规则及读取错误。
	rule, ruleErr := fixture.store.Automation.Get(ctx, ruleID)
	if ruleErr != nil {
		t.Fatal(ruleErr)
	}
	fixture.sender.err = ErrMessageNotSent
	if firstErr := fixture.center.executeRule(ctx, task, *rule); firstErr == nil { // firstErr 是首次发送失败。
		t.Fatal("首次发送应失败")
	}
	fixture.sender.err = nil
	// sentBefore 是首次失败时假发送器已记录的次数。
	sentBefore := len(fixture.sender.texts)
	if _, dueErr := fixture.store.DB.ExecContext(ctx, `UPDATE automation_runs SET next_retry_at=0 WHERE rule_id=?`, ruleID); dueErr != nil { // dueErr 是提前重试时间的写入错误。
		t.Fatal(dueErr)
	}
	rule.Actions[0].MessageTemplate = "新文案"
	if retryErr := fixture.center.executeRule(ctx, task, *rule); retryErr != nil { // retryErr 是重领执行错误。
		t.Fatal(retryErr)
	}
	// snapshot 是重领后保存的运行快照。
	var snapshot string
	if scanErr := fixture.store.DB.QueryRowContext(ctx, `SELECT raw_event_json FROM automation_runs WHERE rule_id=?`, ruleID).Scan(&snapshot); scanErr != nil { // scanErr 是快照读取错误。
		t.Fatal(scanErr)
	}
	if len(fixture.sender.texts) != sentBefore+1 || !strings.Contains(snapshot, "新文案") || strings.Contains(snapshot, "旧文案") {
		t.Fatalf("sends=%d before=%d snapshot=%s", len(fixture.sender.texts), sentBefore, snapshot)
	}
}
