package automation

import (
	"context"
	"testing"
	"time"
)

// TestDeferredHoldBaselineRecovered 验证登记时读不到指纹的暂停会补记基准，之后更新凭证即可解除，且补记本身不放行。
func TestDeferredHoldBaselineRecovered(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// scheduler 是被测调度器。
	scheduler := &Scheduler{center: New(store, nil, nil)}
	scheduler.center.taskRunner.deferredBlocked.Store("cid", accountTaskRiskBlock{blockedAt: time.Now()})
	if !scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("补记基准不得直接解除暂停")
	}
	// admin 是账号所有者。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// saveErr 是更新凭证的错误。
	if saveErr := store.Cookies.Save(ctx, "cid", "unb=123; _m_h5_tk=renewed_1;", admin.ID); saveErr != nil {
		t.Fatal(saveErr)
	}
	if scheduler.deferredAccountHeld(ctx, "cid") {
		t.Fatal("更新凭证后应解除暂停")
	}
	scheduler.center.taskRunner.ensureDeferredHoldBaseline(ctx, "cid")
	// found 证明已解除的暂停不会被补记逻辑恢复。
	if _, found := scheduler.center.taskRunner.deferredBlocked.Load("cid"); found {
		t.Fatal("已解除的暂停被恢复")
	}
}
