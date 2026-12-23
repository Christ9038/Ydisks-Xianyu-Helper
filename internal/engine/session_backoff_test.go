package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestShortSessionBackoffSequence 验证短连接退避按窗口内次数递增，频繁断线进入冷却，稳定连接只短暂等待。
func TestShortSessionBackoffSequence(t *testing.T) {
	// cases 覆盖稳定连接、递增序列、超出序列长度和频繁断线冷却。
	cases := []struct {
		// shortCount 是窗口内短连接次数。
		shortCount int
		// frequent 表示是否已达到频繁断线上限。
		frequent bool
		// base 是不含抖动的期望等待。
		base time.Duration
	}{
		{0, false, longSessionReconnectDelay},
		{1, false, 2 * time.Second},
		{2, false, 5 * time.Second},
		{3, false, 15 * time.Second},
		{4, false, 30 * time.Second},
		{9, false, 30 * time.Second},
		{5, true, FrequentDisconnectCooldown},
	}
	// tc 是当前退避场景。
	for _, tc := range cases {
		// got 是本次计算出的带抖动等待。
		got := shortSessionBackoff(tc.shortCount, tc.frequent)
		if got < tc.base || got > tc.base*13/10 {
			t.Fatalf("shortSessionBackoff(%d,%v)=%v，期望在 [%v,%v] 内", tc.shortCount, tc.frequent, got, tc.base, tc.base*13/10)
		}
	}
}

// TestSessionEndBackoffAlertsOncePerFrequentStreak 验证频繁断线每段只提醒一次，稳定连接后重新计数。
func TestSessionEndBackoffAlertsOncePerFrequentStreak(t *testing.T) {
	// acc 是只使用运行时状态的账号。
	acc := New(Config{CookieID: "cid"})
	// seen 记录测试替身收到的短连接次数与频繁标记。
	var seen []int
	acc.sessionRetryDelayFn = func(shortCount int, frequent bool) time.Duration {
		if frequent != (shortCount >= FrequentDisconnectLimit) {
			t.Fatalf("frequent=%v 与 shortCount=%d 不一致", frequent, shortCount)
		}
		seen = append(seen, shortCount)
		return 0
	}
	// alerts 统计提醒次数。
	alerts := 0
	// i 是第几次短连接。
	for i := 1; i <= FrequentDisconnectLimit+2; i++ {
		// alert 表示本次是否需要提醒。
		_, _, alert := acc.sessionEndBackoff(time.Second)
		if alert {
			alerts++
			if i != FrequentDisconnectLimit {
				t.Fatalf("第 %d 次短连接不应提醒", i)
			}
		}
	}
	if alerts != 1 {
		t.Fatalf("一段频繁断线应只提醒一次，实际 %d", alerts)
	}
	if seen[0] != 1 || seen[len(seen)-1] != FrequentDisconnectLimit+2 {
		t.Fatalf("短连接计数不符合预期: %v", seen)
	}
	// shortCount 是稳定连接结束后的计数。
	if _, shortCount, alert := acc.sessionEndBackoff(ShortConnectionThreshold); shortCount != 0 || alert {
		t.Fatalf("稳定连接应清零计数且不提醒: count=%d alert=%v", shortCount, alert)
	}
	// i 是稳定连接之后的第几次短连接。
	for i := 1; i <= FrequentDisconnectLimit; i++ {
		// alert 表示新一段频繁断线是否提醒。
		_, _, alert := acc.sessionEndBackoff(time.Second)
		if alert != (i == FrequentDisconnectLimit) {
			t.Fatalf("稳定连接后第 %d 次短连接提醒=%v", i, alert)
		}
	}
}

// TestWaitBeforeSessionReconnectAlertsAndHonorsCancel 验证冷却提醒内容不进入离线周期，并且等待可被取消。
func TestWaitBeforeSessionReconnectAlertsAndHonorsCancel(t *testing.T) {
	// handler 收集账号事件。
	handler := &retryNotificationHandler{}
	// acc 是使用事件替身的账号。
	acc := New(Config{CookieID: "cid", Handler: handler})
	acc.sessionRetryDelayFn = func(shortCount int, frequent bool) time.Duration {
		if frequent {
			return time.Hour
		}
		return 0
	}
	// i 是窗口内前几次短连接，不会触发冷却。
	for i := 1; i < FrequentDisconnectLimit; i++ {
		// err 是未取消上下文中的等待结果。
		if err := acc.waitBeforeSessionReconnect(context.Background(), time.Second); err != nil {
			t.Fatalf("第 %d 次短连接等待失败: %v", i, err)
		}
	}
	if len(handler.events) != 0 {
		t.Fatalf("未达到上限前不应提醒: %+v", handler.events)
	}
	// ctx、cancel 控制冷却等待。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// err 是被取消的冷却等待结果。
	if err := acc.waitBeforeSessionReconnect(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("冷却等待应随上下文取消，实际 %v", err)
	}
	if len(handler.events) != 1 || handler.events[0].kind != EventAccountOffline || !strings.Contains(handler.events[0].body, "同时打开了消息") {
		t.Fatalf("频繁断线提醒不符合预期: %+v", handler.events)
	}
	acc.runtimeMu.Lock()
	// offlineNotified 是提醒后离线周期标记，必须保持 false 以免每次重连都发恢复通知。
	offlineNotified := acc.offlineNotified
	acc.runtimeMu.Unlock()
	if offlineNotified {
		t.Fatal("频繁断线提醒不应进入离线周期")
	}
	if /* status 是冷却期间的运行状态 */ status := acc.RuntimeStatus(); !strings.Contains(status.Message, "频繁断开") {
		t.Fatalf("运行状态应说明冷却: %+v", status)
	}
}

// TestRunBacksOffAfterEarlySessionEnd 验证已注册连接过早断开后，主循环先按短连接次数退避再重新拨号。
func TestRunBacksOffAfterEarlySessionEnd(t *testing.T) {
	// acc、cleanup 是带数据库的账号及其释放函数。
	acc, _, _, cleanup := newRunAccount(t, &fakeRunMtop{token: "tok"})
	defer cleanup()
	// mu 保护 calls。
	var mu sync.Mutex
	// calls 记录主循环请求退避时的短连接次数。
	var calls []int
	acc.sessionRetryDelayFn = func(shortCount int, _ bool) time.Duration {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, shortCount)
		return time.Millisecond
	}
	// dialer 先给出立即断开的连接，再给出常驻阻塞连接。
	dialer := &fakeDialer{results: []dialResult{{conn: &fakeWSConn{recvErr: errors.New("unexpected EOF")}}, {conn: &fakeWSConn{recvBlock: true}}}}
	acc.wsDialer = dialer
	runAccountUntilDials(t, acc, dialer, 2)
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 1 || calls[0] != 1 {
		t.Fatalf("过早断开后应按第 1 次短连接退避一次，实际 %v", calls)
	}
}
