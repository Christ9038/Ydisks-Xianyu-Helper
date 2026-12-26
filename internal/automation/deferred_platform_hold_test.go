package automation

import (
	"context"
	"encoding/json"
	"errors"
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

// TestNoteDeferredPlatformBlockByKind 验证会话失效以执行前指纹为准且无最短时长，指纹不可读时保持阻断，普通错误不登记。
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
	tasks.noteDeferredPlatformBlock(ctx, "cid", "", errors.New("temporary"))
	if scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("普通错误不应阻断")
	}
	// expired 是会话失效错误。
	expired := &mtop.SessionExpiredError{API: "测试接口", Ret: []string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}}
	tasks.noteDeferredPlatformBlock(ctx, "cid", tasks.loginCredentialFingerprint(ctx, "cid"), expired)
	if !scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("凭证未变化应保持暂停")
	}
	tasks.noteDeferredPlatformBlock(ctx, "cid", "执行前的旧指纹", expired)
	if scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("执行中已续期应放行")
	}
	// risk 是风控错误；账号不存在时指纹不可读。
	risk := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")
	tasks.noteDeferredPlatformBlock(ctx, "missing", tasks.loginCredentialFingerprint(ctx, "missing"), risk)
	if !scheduler.deferredAccountHeld(ctx, "missing") {
		t.Fatal("指纹不可读应保持暂停")
	}
	tasks.deferredBlocked.Store("missing", accountTaskRiskBlock{fingerprint: "x"})
	if !scheduler.deferredAccountHeld(ctx, "missing") {
		t.Fatal("复核时凭证不可读应保持暂停")
	}
}
