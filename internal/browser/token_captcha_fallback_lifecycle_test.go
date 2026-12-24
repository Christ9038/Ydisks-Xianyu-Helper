package browser

import (
	"context"
	"errors"
	"testing"
	"time"
)

// managerInFlight 在生命周期锁内读取 manager 的活动调用数。
func managerInFlight(manager *Manager) int {
	manager.lifecycleMu.Lock()
	defer manager.lifecycleMu.Unlock()
	return manager.inFlight
}

// TestTokenCaptchaFallbackLockOrderAndLifecycle 验证备用引擎等待账号锁时不占全局槽位、关闭会等待它结束，且关闭后拒绝启动。
func TestTokenCaptchaFallbackLockOrderAndLifecycle(t *testing.T) {
	// manager 只有一个全局槽位，便于观察占用；本用例不会启动 Chromium。
	manager := NewManager(nil)
	manager.renewSlots = make(chan struct{}, 1)
	// ctx、cancel 控制备用引擎调用，用于让它在等待槽位时退出。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// accountLock 模拟主引擎正持有同一账号的浏览器配置。
	accountLock := manager.accountRenewLock("lock-order")
	accountLock.Lock()
	// done 由备用引擎协程写入一次结果，带缓冲以免测试提前失败时阻塞。
	done := make(chan error, 1)
	go func() {
		// err 是备用引擎的退出原因。
		_, err := manager.tokenCaptchaCDPFallback(ctx, "lock-order", "unb=1", "http://127.0.0.1/punish", true, nil)
		done <- err
	}()
	// deadline 限制等待备用引擎完成登记的时间。
	deadline := time.Now().Add(5 * time.Second)
	for managerInFlight(manager) != 1 {
		if time.Now().After(deadline) {
			accountLock.Unlock()
			t.Fatal("备用引擎未登记为活动调用")
		}
		time.Sleep(time.Millisecond)
	}
	// closeCtx、closeCancel 限定关闭等待时长；期间备用引擎始终停在账号锁上。
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer closeCancel()
	// closeErr 是关闭等待超时的错误，证明关闭没有越过进行中的验证。
	closeErr := manager.CloseContext(closeCtx)
	// slotsHeld 是等待账号锁期间被占用的槽位数。
	slotsHeld := len(manager.renewSlots)
	// 先占满槽位再放开账号锁，使备用引擎停在槽位等待处，由取消信号结束。
	select {
	case manager.renewSlots <- struct{}{}:
	default:
	}
	cancel()
	accountLock.Unlock()
	// fallbackErr 是备用引擎的退出原因。
	fallbackErr := <-done
	if !errors.Is(closeErr, context.DeadlineExceeded) || slotsHeld != 0 {
		t.Fatalf("关闭结果=%v 等待账号锁时占用槽位=%d", closeErr, slotsHeld)
	}
	if !errors.Is(fallbackErr, context.Canceled) || managerInFlight(manager) != 0 {
		t.Fatalf("取消后未完整释放: err=%v inFlight=%d", fallbackErr, managerInFlight(manager))
	}
	if !accountLock.TryLock() {
		t.Fatal("取消后账号锁未释放")
	}
	accountLock.Unlock()
	// 关闭已经开始，新的备用验证必须直接被拒绝。
	if _, err := manager.tokenCaptchaCDPFallback(context.Background(), "lock-order", "unb=1", "http://127.0.0.1/punish", true, nil); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("关闭后仍启动备用引擎: %v", err)
	}
}
