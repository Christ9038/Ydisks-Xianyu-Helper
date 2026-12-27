package automation

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// TestDeferredHoldStopsProbingAcrossScans 验证风控后反复扫描不再换任务探测平台，只通知一次，且仅在凭证变化并满最短时长后放行。
func TestDeferredHoldStopsProbingAcrossScans(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// admin 是规则所有者。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// createErr 是规则创建错误。
	if _, createErr := store.Automation.Create(ctx, db.AutomationRuleInput{UserID: admin.ID, CookieID: "cid", Name: "hold", TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "x", Enabled: true}}}); createErr != nil {
		t.Fatal(createErr)
	}
	// orderID 是同账号排队的订单。
	for _, orderID := range []string{"h1", "h2", "h3"} {
		// raw 是任务快照。
		raw, _ := json.Marshal(Task{AccountID: "cid", TriggerType: TriggerBuyerReviewed, OrderID: orderID, ChatID: "chat", BuyerID: "buyer", Raw: map[string]any{"delays_elapsed": true}})
		// deferErr 是入队错误。
		if deferErr := store.Automation.DeferTask(ctx, db.DeferredAutomationTask{TaskKey: orderID, CookieID: "cid", TriggerType: TriggerBuyerReviewed, TaskJSON: string(raw)}); deferErr != nil {
			t.Fatal(deferErr)
		}
	}
	// notifier 记录人工处理通知。
	notifier := &triggerAwareNotificationProbe{}
	// center 的发送器始终返回风控错误。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{err: errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")}}, nil, CenterDependencies{Notifier: notifier})
	// scheduler 是被测调度器。
	scheduler := &Scheduler{center: center}
	// attempts 让全部任务立即到期后扫描一轮，返回累计真正执行的运行数。
	attempts := func() int {
		execGapSQL(t, store, `UPDATE automation_pending_tasks SET due_at=0`)
		_ = scheduler.runDeferredTasks(ctx)
		// total 是已创建的自动化运行数，每条运行对应一次平台探测。
		var total int
		// scanErr 是统计错误。
		if scanErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_runs`).Scan(&total); scanErr != nil {
			t.Fatal(scanErr)
		}
		return total
	}
	// holdKey 是首次暂停的通知键，同一次阻断内必须保持不变以便通知器去重。
	var holdKey string
	// round 模拟多个冷却周期。
	for round := 0; round < 4; round++ {
		// total 必须始终停留在首次探测。
		if total := attempts(); total != 1 {
			t.Fatalf("第 %d 轮累计执行=%d，阻断期间不得继续探测", round, total)
		}
		if round == 0 {
			holdKey = notifier.manualKey
		}
		if holdKey == "" || notifier.manualKey != holdKey || notifier.manualAction != "延期自动化任务暂停" {
			t.Fatalf("暂停通知异常: action=%q key=%q want=%q", notifier.manualAction, notifier.manualKey, holdKey)
		}
		if notifier.manualCalls != 1 {
			t.Fatalf("同一次阻断通知了 %d 次", notifier.manualCalls)
		}
	}
	// saveErr 是模拟用户更新凭证的写入错误。
	if saveErr := store.Cookies.Save(ctx, "cid", "unb=123; _m_h5_tk=tk_2;", admin.ID); saveErr != nil {
		t.Fatal(saveErr)
	}
	// total 证明仅凭证变化、未满最短时长时仍不放行。
	if total := attempts(); total != 1 {
		t.Fatalf("未满最短时长被放行: %d", total)
	}
	// stored 是当前阻断；把登记时间提前以模拟时间流逝。
	stored, _ := center.taskRunner.deferredBlocked.Load("cid")
	// block 是可修改的阻断副本。
	block := stored.(accountTaskRiskBlock)
	block.blockedAt = time.Now().Add(-2 * accountTaskRiskMinHold)
	center.taskRunner.deferredBlocked.Store("cid", block)
	// total 证明满最短时长但只有签名令牌轮换时不放行：违规扫描等请求会自行换发令牌。
	if total := attempts(); total != 1 {
		t.Fatalf("签名令牌轮换被当成凭证更新: %d", total)
	}
	// verifiedErr 是用户通过验证后更新完整 Cookie 的写入错误。
	if verifiedErr := store.Cookies.Save(ctx, "cid", "unb=123; _m_h5_tk=tk_3; x5sec=passed;", admin.ID); verifiedErr != nil {
		t.Fatal(verifiedErr)
	}
	// total 证明满足两个条件后只再探测一次。
	if total := attempts(); total != 2 {
		t.Fatalf("放行后累计执行=%d", total)
	}
}

// TestNoteDeferredPlatformBlockByKind 验证会话失效以执行前的登录记录为准且无最短时长，指纹不可读时保持阻断，普通错误不登记。
func TestNoteDeferredPlatformBlockByKind(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// scheduler 是被测调度器。
	scheduler := &Scheduler{center: New(store, nil, nil)}
	// tasks 是保存阻断表的协调器。
	tasks := &scheduler.center.taskRunner
	tasks.noteDeferredPlatformBlock(ctx, "cid", time.Now(), errors.New("temporary"))
	if scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("普通错误不应阻断")
	}
	// expired 是会话失效错误。
	expired := &mtop.SessionExpiredError{API: "测试接口", Ret: []string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}}
	tasks.noteDeferredPlatformBlock(ctx, "cid", time.Now(), expired)
	if !scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("凭证未变化应保持暂停")
	}
	// started 是任务开始时间，续期在其后完成。
	started := time.Now()
	// renewErr 是记录续期成功的错误。
	if renewErr := store.Cookies.MarkSessionRenewed(ctx, "cid"); renewErr != nil {
		t.Fatal(renewErr)
	}
	tasks.noteDeferredPlatformBlock(ctx, "cid", started, expired)
	if scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("执行中已续期应放行")
	}
	// risk 是风控错误；账号不存在时指纹不可读。
	risk := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")
	tasks.noteDeferredPlatformBlock(ctx, "missing", time.Now(), risk)
	if !scheduler.deferredAccountHeld(ctx, "missing") {
		t.Fatal("指纹不可读应保持暂停")
	}
	tasks.deferredBlocked.Store("missing", accountTaskRiskBlock{fingerprint: "x"})
	if !scheduler.deferredAccountHeld(ctx, "missing") {
		t.Fatal("复核时凭证不可读应保持暂停")
	}
}

// TestRiskHoldsCountLoginDuringTask 验证任务执行期间完成的登录在满最短时长后解除两类风控阻断，任务开始前的登录不解除。
func TestRiskHoldsCountLoginDuringTask(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// tasks 是被测协调器。
	tasks := &New(store, nil, nil).taskRunner
	// before 是登录前的任务开始时间。
	before := time.Now()
	// oldBaseline 是登录前的风控证据摘要。
	oldBaseline := tasks.taskRiskBaseline(ctx, "cid")
	// loginErr 是记录用户重新登录的错误。
	if loginErr := store.Cookies.MarkManualUpdated(ctx, "cid"); loginErr != nil {
		t.Fatal(loginErr)
	}
	// risk 是平台风控错误。
	risk := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")
	// startedAt 依次为登录后与登录前的任务开始时间。
	for _, startedAt := range []time.Time{time.Now(), before} {
		// baseline 是与 startedAt 对应的风控证据摘要。
		baseline := oldBaseline
		if !startedAt.Equal(before) {
			baseline = tasks.taskRiskBaseline(ctx, "cid")
		}
		tasks.noteAccountTaskRisk("cid", baseline, risk)
		tasks.noteDeferredPlatformBlock(ctx, "cid", startedAt, risk)
		// holds 是待检查的阻断表。
		for _, holds := range []*sync.Map{&tasks.riskBlocked, &tasks.deferredBlocked} {
			// stored、found 是已登记的阻断。
			stored, found := holds.Load("cid")
			if !found {
				t.Fatal("应登记风控阻断")
			}
			// block 是最短时长已过的副本。
			block := stored.(accountTaskRiskBlock)
			block.blockedAt = time.Now().Add(-accountTaskRiskMinHold)
			holds.Store("cid", block)
			// held、err 是阻断判断结果。
			held, err := tasks.platformHoldActive(ctx, holds, "cid")
			if err != nil || held == startedAt.Equal(before) {
				t.Fatalf("开始早于登录=%v 时阻断=%v err=%v", startedAt.Equal(before), held, err)
			}
		}
	}
}

// TestDeferredHoldEvidenceRules 验证规则执行期间的续期不解除风控，登录失效只接受阻断满最短时长后发起的登录检查。
func TestDeferredHoldEvidenceRules(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// tasks 是被测协调器。
	tasks := &New(store, nil, nil).taskRunner
	// held 登记 blockErr 并把登记时间拨到 elapsed 之前，执行 after 后返回是否仍阻断。
	held := func(startedAt time.Time, blockErr error, elapsed time.Duration, after func(blockedAt time.Time) error) bool {
		t.Helper()
		tasks.noteDeferredPlatformBlock(ctx, "cid", startedAt, blockErr)
		// stored、found 是已登记的阻断。
		stored, found := tasks.deferredBlocked.Load("cid")
		if !found {
			t.Fatal("应登记阻断")
		}
		// block 是改写登记时间后的副本。
		block := stored.(accountTaskRiskBlock)
		block.blockedAt = block.blockedAt.Add(-elapsed)
		tasks.deferredBlocked.Store("cid", block)
		// afterErr 是登记后更新凭证记录的错误。
		if afterErr := after(block.blockedAt); afterErr != nil {
			t.Fatal(afterErr)
		}
		// active、err 是阻断判断结果。
		active, err := tasks.platformHoldActive(ctx, &tasks.deferredBlocked, "cid")
		if err != nil {
			t.Fatal(err)
		}
		return active
	}
	// risk、expired 是风控与登录失效错误。
	risk, expired := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR"), &mtop.SessionExpiredError{API: "测试接口"}
	// started 是任务开始时间，续期在其后完成。
	started := time.Now()
	// renew 记录一次续期成功。
	renew := func(time.Time) error { return store.Cookies.MarkSessionRenewed(ctx, "cid") }
	// renewErr 是任务期间续期的记录错误。
	if renewErr := renew(started); renewErr != nil {
		t.Fatal(renewErr)
	}
	// nothing 不更新任何记录。
	nothing := func(time.Time) error { return nil }
	if !held(started, risk, time.Hour, nothing) {
		t.Fatal("规则执行期间的续期不得解除风控")
	}
	if held(started, risk, time.Hour, renew) {
		t.Fatal("风控后续期成功且满最短时长应解除")
	}
	// offset 是登录检查相对阻断登记的发起时间；want 表示之后是否仍阻断。
	for offset, want := range map[time.Duration]bool{-time.Minute: true, time.Minute: true, accountTaskRiskMinHold + time.Minute: false} {
		// confirm 记录相对登记时间 offset 发起的登录检查。
		confirm := func(blockedAt time.Time) error {
			return store.Cookies.MarkLoginConfirmed(ctx, "cid", blockedAt.Add(offset))
		}
		if got := held(time.Now(), expired, time.Hour, confirm); got != want { // got 是实际阻断状态。
			t.Errorf("登录检查偏移 %v：阻断=%v，应为 %v", offset, got, want)
		}
	}
	if !held(time.Now(), risk, time.Hour, func(blockedAt time.Time) error {
		return store.Cookies.MarkLoginConfirmed(ctx, "cid", blockedAt.Add(accountTaskRiskMinHold+time.Minute))
	}) {
		t.Fatal("登录检查正常不得解除风控")
	}
}

// TestBatchRiskCountsVerificationDuringRun 验证整批任务执行期间通过的安全验证或续期，在满最短时长后解除两类风控阻断。
func TestBatchRiskCountsVerificationDuringRun(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// tasks 是被测协调器。
	tasks := &New(store, nil, nil).taskRunner
	// risk 是平台风控错误。
	risk := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")
	// change 依次为执行期间保存放行票据与续期成功。
	for name, change := range map[string]func() error{
		"安全验证": func() error { return store.Cookies.UpdateValueExisting(ctx, "cid", "unb=1; x5sec=passed") },
		"续期":   func() error { return store.Cookies.MarkSessionRenewed(ctx, "cid") },
	} {
		// startedAt、baseline 是执行前的时间与风控证据摘要。
		startedAt, baseline := time.Now(), tasks.taskRiskBaseline(ctx, "cid")
		// changeErr 是更新凭证的错误。
		if changeErr := change(); changeErr != nil {
			t.Fatal(changeErr)
		}
		tasks.deferredBlocked.Store("cid", accountTaskRiskBlock{blockedAt: startedAt, minHold: accountTaskRiskMinHold})
		tasks.noteAccountTaskRisk("cid", baseline, risk)
		tasks.settleDeferredHoldAfterManualRun(ctx, "cid", startedAt, baseline, risk)
		// holds 是待检查的阻断表。
		for _, holds := range []*sync.Map{&tasks.riskBlocked, &tasks.deferredBlocked} {
			// stored、found 是已登记的阻断。
			stored, found := holds.Load("cid")
			if !found {
				t.Fatal("应登记风控阻断")
			}
			// block 是最短时长已过的副本。
			block := stored.(accountTaskRiskBlock)
			block.blockedAt = time.Now().Add(-accountTaskRiskMinHold)
			holds.Store("cid", block)
			// held、err 是阻断判断结果。
			if held, err := tasks.platformHoldActive(ctx, holds, "cid"); err != nil || held {
				t.Errorf("%s 后应解除阻断：held=%v err=%v", name, held, err)
			}
		}
	}
}
