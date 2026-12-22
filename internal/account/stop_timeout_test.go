package account

import (
	"context"
	"strings"
	"testing"

	"xianyu-go/internal/engine"
)

// TestStartReplacesInstanceAfterTimedOutStop 验证停止超时后：旧实例仍存活时拒绝启动，完全结束后可直接启动。
func TestStartReplacesInstanceAfterTimedOutStop(t *testing.T) {
	// manager、cleanup 是带数据库账号的管理器。
	manager, _, cleanup := newManagerWithAccount(t, "stop-timeout", "unb=1; _m_h5_tk=t_1;")
	defer cleanup()
	// old 是运行协程尚未退出的旧实例。
	old := &managedAccount{cookieID: "stop-timeout", acc: engine.New(engine.Config{CookieID: "stop-timeout", CookieStr: "unb=1"}), cancel: func() {}, done: make(chan struct{})}
	manager.accounts[old.cookieID] = old
	// expired、cancel 是已耗尽的停止预算。
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	// stopErr 是停止超时错误。
	if stopErr := manager.StopContext(expired, old.cookieID); stopErr == nil {
		t.Fatal("停止应超时")
	}
	// runCtx、stopRun 是新实例的生命周期。
	runCtx, stopRun := context.WithCancel(context.Background())
	defer stopRun()
	// blockedErr 证明旧协程存活时不能并存两个实例。
	if blockedErr := manager.Start(runCtx, old.cookieID, "unb=1"); blockedErr == nil || !strings.Contains(blockedErr.Error(), "正在停止") {
		t.Fatalf("旧实例存活时应拒绝启动: %v", blockedErr)
	}
	close(old.done)
	// startErr 是旧实例结束后的启动结果。
	if startErr := manager.Start(runCtx, old.cookieID, "unb=1"); startErr != nil {
		t.Fatalf("旧实例已结束，应允许启动: %v", startErr)
	}
	manager.mu.Lock()
	// replaced 表示登记的已是新实例。
	replaced := manager.accounts[old.cookieID] != old
	manager.mu.Unlock()
	if !replaced {
		t.Fatal("旧实例未被替换")
	}
	stopRun()
	manager.Stop(old.cookieID)
}
