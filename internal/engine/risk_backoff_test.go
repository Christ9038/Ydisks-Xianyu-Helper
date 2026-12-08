package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/mtop"
)

// TestRiskDelayForSchedule 验证退避档位：第 1 次冷却 30 分钟，第 2 次起不再自动重试。
func TestRiskDelayForSchedule(t *testing.T) {
	// cases 保存连续失败次数与预期退避时长的测试用例表。
	cases := []struct {
		fails int
		want  time.Duration
	}{
		{fails: 0, want: 0},
		{fails: -3, want: 0},
		{fails: 1, want: 30 * time.Minute},
		{fails: 2, want: 0},
		{fails: 5, want: 0},
		{fails: 12, want: 0},
	}
	// c 是当前测试的失败次数与预期时长样本。
	for _, c := range cases {
		if // got 是实际计算得到的退避时长。
		got := riskDelayFor(c.fails); got != c.want {
			t.Fatalf("riskDelayFor(%d)=%s want %s", c.fails, got, c.want)
		}
	}
}

// TestHumanDuration 验证冷却时长的人类可读格式。
func TestHumanDuration(t *testing.T) {
	// cases 保存输入时长与格式化文本的验证表。
	cases := []struct {
		in   time.Duration
		want string
	}{
		{in: 0, want: "0 秒"},
		{in: 30 * time.Minute, want: "30 分钟"},
		{in: 90 * time.Minute, want: "1 小时 30 分钟"},
		{in: 24 * time.Hour, want: "24 小时"},
		{in: 20 * time.Second, want: "1 分钟"},
	}
	// c 是当前测试的时长格式化样本。
	for _, c := range cases {
		if // got 是实际生成的中文可读时长文本。
		got := humanDuration(c.in); got != c.want {
			t.Fatalf("humanDuration(%s)=%q want %q", c.in, got, c.want)
		}
	}
}

// TestRiskBackoffSurvivesAccountRestart 验证冷却状态落在数据库，账号重建后依然生效。
// 避免只存在内存里时账号一停一启就清零冷却状态。
func TestRiskBackoffSurvivesAccountRestart(t *testing.T) {
	// acc、store、cleanup 分别是被测账号运行时、测试数据库及资源释放函数。
	acc, _, store, cleanup := newRunAccount(t, &riskCountingMTop{})
	defer cleanup()
	// ctx 是单测数据库操作上下文。
	ctx := context.Background()

	if // remaining 是初始状态查询到的风控冷却剩余时长。
	remaining := acc.riskCooldownRemaining(ctx); remaining != 0 {
		t.Fatalf("初始不应有冷却，实际 %s", remaining)
	}
	// fails、wait 分别为首次风控失败后的累计次数与冷却时长。
	fails, wait := acc.noteRiskFailure(ctx)
	if fails != 1 || wait != riskCooldownBase {
		t.Fatalf("首次失败 fails=%d wait=%s want 1/%s", fails, wait, riskCooldownBase)
	}

	// restarted 模拟进程或账号实例重建：同库不同实例。
	restarted := New(Config{CookieID: acc.CookieID, CookieStr: acc.CookieStr, Store: store})
	// remaining 保存重建账号实例后读回的剩余冷却时长。
	remaining := restarted.riskCooldownRemaining(ctx)
	if remaining <= 0 {
		t.Fatal("重启后冷却状态丢失，应仍处于冷却中")
	}
	if remaining > riskCooldownBase {
		t.Fatalf("重启后冷却剩余 %s，不应超过首档 %s", remaining, riskCooldownBase)
	}
	if // st 是重建后从数据库读回的持久化状态快照。
	st := restarted.loadRiskBackoff(ctx); st.Fails != 1 {
		t.Fatalf("重启后累计失败次数=%d want 1", st.Fails)
	}

	// 第二次失败达到停机阈值：不再安排自动重试。
	fails, wait = restarted.noteRiskFailure(ctx)
	if fails != riskFailureCap || wait != 0 {
		t.Fatalf("二次失败 fails=%d wait=%s want %d/0", fails, wait, riskFailureCap)
	}
	if // remaining 是达到停机阈值后查到的自动重试冷却剩余时长。
	remaining := restarted.riskCooldownRemaining(ctx); remaining != 0 {
		t.Fatalf("达到停机阈值后不应再有冷却，实际 %s", remaining)
	}

	// token 成功获取后清零。
	restarted.clearRiskBackoff(ctx)
	if // st 是清零退避状态后读回的数据库快照。
	st := restarted.loadRiskBackoff(ctx); st.Fails != 0 {
		t.Fatalf("清零后累计失败次数=%d want 0", st.Fails)
	}
}

// riskRecordedEvent 保存一条被记录下来的账号事件。
type riskRecordedEvent struct {
	eventType string
	level     string
	title     string
	body      string
}

// riskEventRecorder 在通用测试 Handler 之上记录账号事件，用于断言停机提醒确实发出。
type riskEventRecorder struct {
	*recordingHandler
	mu     sync.Mutex
	events []riskRecordedEvent
}

// OnAccountEvent 记录事件类型、级别与文案。
func (r *riskEventRecorder) OnAccountEvent(_ context.Context, _, eventType, level, title, body string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, riskRecordedEvent{eventType: eventType, level: level, title: title, body: body})
}

// snapshot 返回当前已记录事件的副本。
func (r *riskEventRecorder) snapshot() []riskRecordedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	// out 保存事件切片的线程安全拷贝结果。
	out := make([]riskRecordedEvent, len(r.events))
	copy(out, r.events)
	return out
}

// TestStopForRiskDisablesAccountAndAlerts 验证第 2 次风控失败会停机：
// 停用账号、清空冷却、推送提醒，而不是继续自动重试。
func TestStopForRiskDisablesAccountAndAlerts(t *testing.T) {
	// acc、base、store、cleanup 分别是测试账号、基础处理器、存储及清理函数。
	acc, base, store, cleanup := newRunAccount(t, &riskCountingMTop{})
	defer cleanup()
	// rec 包装基础处理器以捕获账号安全验证告警。
	rec := &riskEventRecorder{recordingHandler: base}
	acc.handler = rec
	// ctx 是单测数据库操作上下文。
	ctx := context.Background()

	// 第 1 次失败：只冷却，不停机。
	acc.credentials.markTokenCaptchaFailureWithContext(ctx)
	if acc.riskStopActive() {
		t.Fatal("第 1 次失败不应停机")
	}
	if // enabled 表示首次失败后账号在数据库中的启用状态。
	enabled, _ := store.Cookies.Status(ctx, acc.CookieID); !enabled {
		t.Fatal("第 1 次失败不应停用账号")
	}
	if // remaining 是首次失败后落库的冷却剩余时长。
	remaining := acc.riskCooldownRemaining(ctx); remaining <= 0 {
		t.Fatal("第 1 次失败应留下冷却")
	}

	// 第 2 次失败：停机。
	acc.credentials.markTokenCaptchaFailureWithContext(ctx)
	if !acc.riskStopActive() {
		t.Fatal("第 2 次失败后应停机")
	}
	// enabled、reason、err 分别保存二次失败停机后查出的账号状态、原因与错误。
	enabled, reason, err := store.Cookies.StatusWithReason(ctx, acc.CookieID)
	if err != nil {
		t.Fatalf("读取账号状态: %v", err)
	}
	if enabled {
		t.Fatal("停机后账号应为停用状态")
	}
	if reason != "risk" {
		t.Fatalf("停用原因=%q want \"risk\"", reason)
	}
	// 冷却状态要清空，避免人工重新启用后被旧冷却挡住。
	if remaining := acc.riskCooldownRemaining(ctx); remaining != 0 {
		t.Fatalf("停机后冷却应清零，实际 %s", remaining)
	}
	// events 保存触发停机流程期间记录到的全部告警事件。
	events := rec.snapshot()
	if len(events) == 0 {
		t.Fatal("停机应推送提醒")
	}
	// last 是停机后发出的最后一条告警事件。
	last := events[len(events)-1]
	if last.eventType != EventSecurityVerification || last.level != AlertLevelCritical {
		t.Fatalf("停机提醒 event=%q level=%q，应为 %q/%q",
			last.eventType, last.level, EventSecurityVerification, AlertLevelCritical)
	}
}

// TestRiskStopEndsConnectionLoop 验证停机后连接循环干净退出，不再进入冷却等待。
func TestRiskStopEndsConnectionLoop(t *testing.T) {
	// acc、base、cleanup 分别是测试账号、基础处理器及清理函数。
	acc, base, _, cleanup := newRunAccount(t, &riskCountingMTop{})
	defer cleanup()
	acc.handler = &riskEventRecorder{recordingHandler: base}
	// ctx 是单测连接循环上下文。
	ctx := context.Background()
	// 连撞两次触发停机。
	acc.credentials.markTokenCaptchaFailureWithContext(ctx)
	acc.credentials.markTokenCaptchaFailureWithContext(ctx)

	// 停机后即使还有风控错误返回，也不应再重试。
	riskErr := &mtop.RiskVerificationError{Ret: []string{"FAIL_SYS_USER_VALIDATE"}}
	// retry、err 分别为连接协调器返回的继续重试标志和退出错误。
	retry, err := (&connectionCoordinator{account: acc}).handleTokenAcquisitionFailure(ctx, &fakeWSConn{}, riskErr)
	if retry || err != nil {
		t.Fatalf("停机后应干净退出：retry=%v err=%v", retry, err)
	}
}

// TestResetRiskStopAfterManualEnable 验证人工重新启用后按全新一轮重新计数。
func TestResetRiskStopAfterManualEnable(t *testing.T) {
	// acc、base、cleanup 分别是测试账号、基础处理器及清理函数。
	acc, base, _, cleanup := newRunAccount(t, &riskCountingMTop{})
	defer cleanup()
	acc.handler = &riskEventRecorder{recordingHandler: base}
	// ctx 是单测数据库操作上下文。
	ctx := context.Background()
	acc.credentials.markTokenCaptchaFailureWithContext(ctx)
	acc.credentials.markTokenCaptchaFailureWithContext(ctx)
	if !acc.riskStopActive() {
		t.Fatal("应处于停机状态")
	}
	acc.resetRiskStop()
	if acc.riskStopActive() {
		t.Fatal("重置后不应再处于停机状态")
	}
	// 重新计数：第一次失败回到冷却，而不是立即停机。
	fails, wait := acc.noteRiskFailure(ctx)
	if fails != 1 || wait != riskCooldownBase {
		t.Fatalf("重新计数 fails=%d wait=%s want 1/%s", fails, wait, riskCooldownBase)
	}
}

// TestParkRiskCooldownExitsWhenAccountDisabled 验证冷却等待期间停用账号能立即结束主循环。
func TestParkRiskCooldownExitsWhenAccountDisabled(t *testing.T) {
	// acc、store、cleanup 分别是测试账号、数据库及资源释放函数。
	acc, _, store, cleanup := newRunAccount(t, &riskCountingMTop{})
	defer cleanup()
	// ctx 是单测等待上下文。
	ctx := context.Background()
	if // err 保存预置停用账号状态时的数据库错误。
	err := store.Cookies.SetStatus(ctx, acc.CookieID, false); err != nil {
		t.Fatalf("停用账号: %v", err)
	}
	// err 保存冷却等待期间检测到账号停用后的返回错误。
	err := acc.parkRiskCooldown(ctx, 2*riskWaitSlice, "token 风控冷却中")
	if !errors.Is(err, errRiskWaitAborted) {
		t.Fatalf("停用后应返回 errRiskWaitAborted，实际 %v", err)
	}
}

// TestParkRiskCooldownHonoursContextCancel 验证父上下文取消能中断冷却等待。
func TestParkRiskCooldownHonoursContextCancel(t *testing.T) {
	// acc、cleanup 分别是测试账号与资源释放函数。
	acc, _, _, cleanup := newRunAccount(t, &riskCountingMTop{})
	defer cleanup()
	// ctx、cancel 保存可手动取消的父上下文及取消函数。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if // err 保存父上下文取消后冷却等待返回的中断原因。
	err := acc.parkRiskCooldown(ctx, 30*time.Minute, "token 风控冷却中"); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后应返回 context.Canceled，实际 %v", err)
	}
}

// TestTokenCooldownUsesPersistedState 验证内存冷却与持久化冷却取较大值。
func TestTokenCooldownUsesPersistedState(t *testing.T) {
	// acc、cleanup 分别是测试账号与资源释放函数。
	acc, _, _, cleanup := newRunAccount(t, &riskCountingMTop{})
	defer cleanup()
	// ctx 是单测数据库操作上下文。
	ctx := context.Background()
	acc.noteRiskFailure(ctx)
	// 内存冷却（5 分钟）小于持久化冷却（30 分钟），应取持久化值。
	if remaining := acc.tokenCaptchaCooldownRemaining(); remaining <= TokenCaptchaFailureCooldown {
		t.Fatalf("冷却剩余 %s，应大于内存档位 %s", remaining, TokenCaptchaFailureCooldown)
	}
}
