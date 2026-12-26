package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// heldBlock 返回一条最短时长未满、任何检查都不会放行的风控阻断。
func heldBlock() accountTaskRiskBlock {
	return accountTaskRiskBlock{fingerprint: "基准", blockedAt: time.Now(), minHold: accountTaskRiskMinHold}
}

// TestSessionHoldIgnoresRotatedTokens 验证登录失效的暂停不会因签名令牌轮换解除，登录态 Cookie 变化后才解除；Token 失效以执行后的指纹为准。
func TestSessionHoldIgnoresRotatedTokens(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// admin 是账号所有者。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// save 覆盖账号的虚构 Cookie。
	save := func(value string) {
		t.Helper()
		// saveErr 是写入错误。
		if saveErr := store.Cookies.Save(ctx, "cid", value, admin.ID); saveErr != nil {
			t.Fatal(saveErr)
		}
	}
	// scheduler 是被测调度器；tasks 是其阻断协调器。
	scheduler := &Scheduler{center: New(store, nil, nil)}
	// tasks 保存延期任务阻断。
	tasks := &scheduler.center.taskRunner
	save("unb=123; cookie2=old; _m_h5_tk=a_1;")
	// before 是任务开始时间。
	before := time.Now()
	save("unb=123; cookie2=old; _m_h5_tk=b_2;")
	tasks.noteDeferredPlatformBlock(ctx, "cid", before, &mtop.SessionExpiredError{API: "测试接口", Ret: []string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}})
	if !scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("失败响应轮换令牌不应解除暂停")
	}
	save("unb=123; cookie2=new; _m_h5_tk=b_2;")
	// markErr 是记录用户重新登录时间的错误。
	if markErr := store.Cookies.MarkManualUpdated(ctx, "cid"); markErr != nil {
		t.Fatal(markErr)
	}
	if scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("重新登录后应解除暂停")
	}
	// tokenErr 是令牌无法恢复的错误。
	tokenErr := &mtop.MTopResponseError{API: "测试接口", Kind: mtop.MTopErrorTokenExpired, HTTPStatus: 200}
	if !isPlatformBlockErr(tokenErr) {
		t.Fatal("夹具错误应属于 Token 阻断")
	}
	tasks.noteDeferredPlatformBlock(ctx, "cid", before, tokenErr)
	if !scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("Token 失效应以执行后的指纹保持暂停")
	}
}

// TestManualRunSettlesDeferredHold 验证手动执行再次命中阻断时保留暂停和已通知标记，恢复或普通失败时解除，且不新增登记。
func TestManualRunSettlesDeferredHold(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// tasks 是被测协调器。
	tasks := &New(store, nil, nil).taskRunner
	// risk、expired 是平台阻断错误。
	risk := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")
	// expired 是会话失效错误。
	expired := &mtop.SessionExpiredError{API: "测试接口", Ret: []string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}}
	tasks.settleDeferredHoldAfterManualRun(ctx, "cid", time.Now(), tasks.taskRiskBaseline(ctx, "cid"), risk)
	// created 证明没有暂停的账号不会被手动任务牵连。
	if _, created := tasks.deferredBlocked.Load("cid"); created {
		t.Fatal("手动任务不应新增延期暂停")
	}
	// tc 是手动执行结果与期望是否继续暂停。
	for _, tc := range []struct {
		name string
		err  error
		held bool
	}{
		{"执行成功", nil, false},
		{"普通业务失败", errors.New("没有商品"), false},
		{"续期成功", fmt.Errorf("%w；%w", errAccountTaskCredentialRenewed, expired), false},
		{"再次风控", risk, true},
		{"会话仍失效", expired, true},
		{"本地已知会话失效", errAccountTaskSessionInvalid, true},
	} {
		// block 是已通知过的暂停。
		block := heldBlock()
		block.notified = true
		tasks.deferredBlocked.Store("cid", block)
		tasks.settleDeferredHoldAfterManualRun(ctx, "cid", time.Now(), tasks.taskRiskBaseline(ctx, "cid"), tc.err)
		// stored、held 是处理后的暂停。
		stored, held := tasks.deferredBlocked.Load("cid")
		if held != tc.held || held && !stored.(accountTaskRiskBlock).notified {
			t.Errorf("%s: held=%v stored=%+v", tc.name, held, stored)
		}
	}
	tasks.deferredBlocked.Delete("cid")
	tasks.markDeferredHoldNotified("cid")
	// revived 证明标记通知不会恢复已解除的暂停。
	if _, revived := tasks.deferredBlocked.Load("cid"); revived {
		t.Fatal("标记通知恢复了已解除的暂停")
	}
}

// TestHeldAccountStillReportsBargainPending 验证账号暂停期间，待刀成的延期事件仍立即转人工，不被暂停压住。
func TestHeldAccountStillReportsBargainPending(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// raw 是待刀成事件快照。
	raw, _ := json.Marshal(Task{AccountID: "cid", TriggerType: TriggerBargainPending, OrderID: "bargain-held"})
	// deferErr 是入队错误。
	if deferErr := store.Automation.DeferTask(ctx, db.DeferredAutomationTask{TaskKey: "bargain-held", CookieID: "cid", TriggerType: TriggerBargainPending, TaskJSON: string(raw)}); deferErr != nil {
		t.Fatal(deferErr)
	}
	// notifier 记录人工处理通知。
	notifier := &triggerAwareNotificationProbe{}
	// scheduler 是账号处于暂停的调度器。
	scheduler := &Scheduler{center: NewWithDependencies(store, nil, nil, CenterDependencies{Notifier: notifier})}
	scheduler.center.taskRunner.deferredBlocked.Store("cid", heldBlock())
	// runErr 是扫描错误。
	if runErr := scheduler.runDeferredTasks(ctx); runErr != nil {
		t.Fatal(runErr)
	}
	// left 是剩余延期任务数。
	var left int
	// scanErr 是统计错误。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_pending_tasks`).Scan(&left); scanErr != nil {
		t.Fatal(scanErr)
	}
	if left != 0 || notifier.manualCalls != 1 || notifier.manualAction == "延期自动化任务暂停" {
		t.Fatalf("left=%d calls=%d action=%q", left, notifier.manualCalls, notifier.manualAction)
	}
}

// TestHeldAccountSkipsRecoveryAndResume 验证账号暂停期间，失败恢复与待发货续跑都不请求平台、不消耗次数，解除后才继续。
func TestHeldAccountSkipsRecoveryAndResume(t *testing.T) {
	// platform 首次确认发货被明确拒绝，留下可续跑的运行。
	platform := &fakeMTop{consignRet: []string{"FAIL_BIZ_TEST::凭证不合规"}}
	// ctx、store、center、orderID 来自端到端夹具。
	ctx, store, _, center, orderID := consignRejectionFixture(t, platform)
	_ = center.HandleTask(ctx, Task{Source: "ws", AccountID: "cid", OrderRole: OrderRoleSeller, TriggerType: TriggerOrderPaid, OrderID: orderID, ItemID: "10001", BuyerID: "20002", ChatID: "chat-1"})
	// baseline 是进入暂停前的平台调用次数。
	baseline := platform.consignCalls
	// attempts 返回运行的恢复次数。
	attempts := func() int {
		// value 是 attempt_count。
		var value int
		// scanErr 是读取错误。
		if scanErr := store.DB.QueryRowContext(ctx, `SELECT attempt_count FROM automation_runs WHERE order_id=?`, orderID).Scan(&value); scanErr != nil {
			t.Fatal(scanErr)
		}
		return value
	}
	// attemptBefore 是暂停前的恢复次数。
	attemptBefore := attempts()
	// candidates、candidateErr 证明夹具确实留下可续跑的运行。
	candidates, candidateErr := store.Automation.PendingShipResumableRunsAfter(ctx, "", 5, 200)
	if candidateErr != nil || len(candidates) != 1 {
		t.Fatalf("夹具没有续跑候选: %+v err=%v", candidates, candidateErr)
	}
	center.taskRunner.deferredBlocked.Store("cid", heldBlock())
	// scheduler 是被测调度器。
	scheduler := newResumeScheduler(center)
	scheduler.scanPendingShipResumes(ctx)
	execGapSQL(t, store, `UPDATE automation_runs SET status='running',action_started=0,lease_expires_at=0`)
	// recoveryErr 是恢复扫描错误。
	if recoveryErr := scheduler.runRecoveryTasks(ctx); recoveryErr != nil {
		t.Fatal(recoveryErr)
	}
	if platform.consignCalls != baseline || attempts() != attemptBefore {
		t.Fatalf("暂停期间仍执行: calls=%d/%d attempts=%d/%d", platform.consignCalls, baseline, attempts(), attemptBefore)
	}
	center.taskRunner.deferredBlocked.Delete("cid")
	execGapSQL(t, store, `UPDATE automation_runs SET lease_expires_at=0`)
	_ = scheduler.runRecoveryTasks(ctx)
	if platform.consignCalls != baseline+1 {
		t.Fatalf("解除后应继续恢复: calls=%d baseline=%d", platform.consignCalls, baseline)
	}
}
