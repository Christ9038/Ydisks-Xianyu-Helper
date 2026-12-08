package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// alwaysRiskTokenMtop 每次请求消息 Token 都返回风控验证错误，并统计平台请求次数。
type alwaysRiskTokenMtop struct {
	fakeRunMtop
	// mu 保护 calls，账号运行循环与断言可能在不同 goroutine。
	mu sync.Mutex
	// calls 是已发起的 Token 请求次数，用于证明阻断期间没有平台请求。
	calls int
}

// RefreshTokenWithDeviceIDContext 记录一次 Token 请求并返回风控验证错误。
func (m *alwaysRiskTokenMtop) RefreshTokenWithDeviceIDContext(context.Context, string, string) (*mtop.RefreshResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	return nil, &mtop.RiskVerificationError{Ret: []string{"FAIL_SYS_USER_VALIDATE"}}
}

// tokenCalls 返回已发起的 Token 请求次数。
func (m *alwaysRiskTokenMtop) tokenCalls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// riskEventHandler 在 recordingHandler 基础上记录账号事件，用于断言告警级别与正文。
type riskEventHandler struct {
	recordingHandler
	// eventsMu 保护 events。
	eventsMu sync.Mutex
	// events 按顺序保存 "级别|标题|正文" 形式的账号事件。
	events []string
}

// OnAccountEvent 记录一次账号事件。
func (h *riskEventHandler) OnAccountEvent(_ context.Context, _, _, level, title, body string) {
	h.eventsMu.Lock()
	defer h.eventsMu.Unlock()
	h.events = append(h.events, level+"|"+title+"|"+body)
}

// recorded 返回已记录事件的副本。
func (h *riskEventHandler) recorded() []string {
	h.eventsMu.Lock()
	defer h.eventsMu.Unlock()
	return append([]string(nil), h.events...)
}

// newRiskRunAccount 基于共享数据库构造一个新的账号运行实例，模拟续期后重启或进程重启。
func newRiskRunAccount(store *db.Store, client mtop.Client, handler Handler) (*Account, *fakeDialer) {
	// acc 是新的账号运行实例；dialer 返回可关闭的假连接，不触网。
	acc := New(Config{CookieID: "cid", CookieStr: "unb=123; _m_h5_tk=tk_1;", Store: store, Handler: handler, MTop: client})
	// dialer 统计拨号次数，阻断时不得拨号。
	dialer := &fakeDialer{results: []dialResult{{conn: &fakeWSConn{}}}}
	acc.wsDialer = dialer
	return acc, dialer
}

// TestTokenRiskBlockSurvivesRestartAndHardBlocks 验证首次风控写入冷却、冷却期内重启零平台请求、
// 冷却结束后允许一次、连续第二次风控进入硬阻断且之后的自动启动都不请求平台。
func TestTokenRiskBlockSurvivesRestartAndHardBlocks(t *testing.T) {
	// store、cleanup 是各运行实例共享的数据库及清理函数；辅助函数返回的账号实例本用例不使用。
	_, _, store, cleanup := newRunAccount(t, &fakeRunMtop{})
	defer cleanup()
	// ctx 是所有运行实例共用的测试上下文。
	ctx := context.Background()
	// client 是始终返回风控的 MTOP 替身。
	client := &alwaysRiskTokenMtop{}
	// handler 记录告警。
	handler := &riskEventHandler{}

	// acc1 触发第一次风控。
	acc1, _ := newRiskRunAccount(store, client, handler)
	// started 是首次风控前的时刻，用于校验冷却截止时间。
	started := time.Now()
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := acc1.Run(ctx); !mtop.IsRiskVerificationErr(err) {
		t.Fatalf("首次风控应返回风控错误，got %v", err)
	}
	if client.tokenCalls() != 1 {
		t.Fatalf("首次运行应请求一次 Token，got %d", client.tokenCalls())
	}
	// risk、found、err 是首次风控后的持久化记录。
	risk, found, err := store.TokenRisks.Get(ctx, "cid")
	if err != nil || !found || risk.Fails != 1 || risk.HardBlocked {
		t.Fatalf("首次风控记录 risk=%+v found=%v err=%v", risk, found, err)
	}
	if // wantMin 是按测试开始时刻推算的冷却截止时间下限。
	wantMin := started.Add(tokenRiskCooldown).Unix(); risk.NextTryAt < wantMin || risk.NextTryAt > wantMin+5 {
		t.Fatalf("冷却截止时间=%d，应约为 %d", risk.NextTryAt, wantMin)
	}
	// events 是首次风控后的告警。
	events := handler.recorded()
	if len(events) == 0 || !strings.HasPrefix(events[len(events)-1], AlertLevelWarn+"|闲鱼要求安全验证|") || !strings.Contains(events[len(events)-1], "30 分钟内") {
		t.Fatalf("首次风控告警不符合预期: %v", events)
	}

	// acc2 模拟冷却期内的续期后重启或进程重启。
	acc2, dialer2 := newRiskRunAccount(store, client, handler)
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := acc2.Run(ctx); err != nil {
		t.Fatalf("冷却期内启动应静默结束，got %v", err)
	}
	if client.tokenCalls() != 1 || dialer2.calls != 0 {
		t.Fatalf("冷却期内不得请求平台：token=%d dial=%d", client.tokenCalls(), dialer2.calls)
	}
	if // status 是本次启动结束后的运行状态快照。
	status := acc2.RuntimeStatus(); status.State != RuntimeVerificationRequired || !strings.Contains(status.Message, "风控冷却中") {
		t.Fatalf("冷却期运行状态不符合预期: %+v", status)
	}

	// 把冷却截止时间拨到过去，模拟 30 分钟已过。
	risk.NextTryAt = time.Now().Add(-time.Minute).Unix()
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := store.TokenRisks.Save(ctx, risk); err != nil {
		t.Fatalf("save expired cooldown: %v", err)
	}
	// acc3 在冷却结束后自动启动，允许再请求一次。
	acc3, _ := newRiskRunAccount(store, client, handler)
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := acc3.Run(ctx); !mtop.IsRiskVerificationErr(err) {
		t.Fatalf("冷却结束后的第二次风控应返回风控错误，got %v", err)
	}
	if client.tokenCalls() != 2 {
		t.Fatalf("冷却结束后应恰好再请求一次 Token，got %d", client.tokenCalls())
	}
	if risk, found, err = store.TokenRisks.Get(ctx, "cid"); err != nil || !found || risk.Fails != 2 || !risk.HardBlocked || risk.NextTryAt != 0 {
		t.Fatalf("第二次风控应硬阻断 risk=%+v found=%v err=%v", risk, found, err)
	}
	if // status 是本次启动结束后的运行状态快照。
	status := acc3.RuntimeStatus(); status.State != RuntimeVerificationRequired || !strings.Contains(status.Message, "连续 2 次") {
		t.Fatalf("硬阻断运行状态不符合预期: %+v", status)
	}
	events = handler.recorded()
	if !strings.HasPrefix(events[len(events)-1], AlertLevelCritical+"|风控连续失败，已停止自动重连|") {
		t.Fatalf("硬阻断应发送严重告警: %v", events)
	}
	// criticalCount 统计严重告警条数，硬阻断只能告警一次。
	criticalCount := 0
	// event 是当前检查的告警。
	for _, event := range events {
		if strings.HasPrefix(event, AlertLevelCritical+"|") {
			criticalCount++
		}
	}
	if criticalCount != 1 {
		t.Fatalf("硬阻断严重告警应只发一次，got %d: %v", criticalCount, events)
	}

	// 硬阻断后即使时间流逝也不放行。
	acc4, dialer4 := newRiskRunAccount(store, client, handler)
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := acc4.Run(ctx); err != nil {
		t.Fatalf("硬阻断启动应静默结束，got %v", err)
	}
	if client.tokenCalls() != 2 || dialer4.calls != 0 {
		t.Fatalf("硬阻断期间不得请求平台：token=%d dial=%d", client.tokenCalls(), dialer4.calls)
	}
	if // status 是本次启动结束后的运行状态快照。
	status := acc4.RuntimeStatus(); !strings.Contains(status.Message, "已停止自动重连") {
		t.Fatalf("硬阻断启动状态不符合预期: %+v", status)
	}
}

// TestTokenRiskBlockClearedAfterTokenSuccess 验证成功获取消息 Token 后删除阻断记录，下次风控重新从第 1 次计数。
func TestTokenRiskBlockClearedAfterTokenSuccess(t *testing.T) {
	// acc、store、cleanup 是成功返回 Token 的账号、数据库与清理函数。
	acc, _, store, cleanup := newRunAccount(t, &fakeRunMtop{token: "tok-ok"})
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := store.TokenRisks.Save(ctx, db.AccountTokenRisk{CookieID: "cid", Fails: 1, LastFailedAt: 1, NextTryAt: 2}); err != nil {
		t.Fatalf("seed risk: %v", err)
	}
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	_, _, err := acc.refreshTokenWithMinGap(ctx, false); err != nil {
		t.Fatalf("refresh token: %v", err)
	}
	if // found、err 表示阻断记录是否存在以及查询错误。
	_, found, err := store.TokenRisks.Get(ctx, "cid"); err != nil || found {
		t.Fatalf("成功获取 Token 后应清除阻断 found=%v err=%v", found, err)
	}
}

// TestTokenRiskBlockWithoutStoreOrOnStoreFailure 验证未装配数据库时整体跳过，数据库故障时放行而不是永久卡住。
func TestTokenRiskBlockWithoutStoreOrOnStoreFailure(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// bare 是未装配数据库的账号。
	bare := New(Config{CookieID: "cid", CookieStr: "unb=1;"})
	if // message 是阻断检查返回的提示文本，空字符串表示放行。
	message := bare.tokenRiskBlockMessage(ctx, time.Now()); message != "" {
		t.Fatalf("无数据库时不应阻断: %q", message)
	}
	if // recorded 表示是否成功写入了阻断记录。
	_, recorded := bare.recordTokenRiskFailure(ctx, time.Now()); recorded {
		t.Fatal("无数据库时不应报告已记录")
	}
	bare.clearTokenRiskBlock(ctx)

	// acc、cleanup 是带数据库的账号及关闭函数；立即关闭连接以模拟数据库故障。
	acc, _, _, cleanup := newRunAccount(t, &fakeRunMtop{})
	cleanup()
	if // message 是阻断检查返回的提示文本，空字符串表示放行。
	message := acc.tokenRiskBlockMessage(ctx, time.Now()); message != "" {
		t.Fatalf("读库失败时应放行: %q", message)
	}
	if // recorded 表示是否成功写入了阻断记录。
	_, recorded := acc.recordTokenRiskFailure(ctx, time.Now()); recorded {
		t.Fatal("写库失败时不应报告已记录")
	}
	acc.clearTokenRiskBlock(ctx)
}

// TestHandleTokenFailureKeepsLegacyAlertWhenRiskNotRecorded 验证阻断记录写入失败时仍按原有提示退出，不追加冷却说明。
func TestHandleTokenFailureKeepsLegacyAlertWhenRiskNotRecorded(t *testing.T) {
	// handler 记录告警；acc 未装配数据库，因而无法写入阻断。
	handler := &riskEventHandler{}
	// acc 是无数据库账号。
	acc := New(Config{CookieID: "cid", CookieStr: "unb=1;", Handler: handler})
	// riskErr 是平台风控错误。
	riskErr := &mtop.RiskVerificationError{Ret: []string{"FAIL_SYS_USER_VALIDATE"}}
	// retry、failure 是处理结果。
	retry, failure := (&connectionCoordinator{account: acc}).handleTokenAcquisitionFailure(context.Background(), &fakeWSConn{}, riskErr)
	if retry || !errors.Is(failure, riskErr) {
		t.Fatalf("风控应终止本次运行 retry=%v err=%v", retry, failure)
	}
	// events 是处理期间发出的告警。
	events := handler.recorded()
	if len(events) == 0 || strings.Contains(events[len(events)-1], "分钟内") {
		t.Fatalf("未记录阻断时不应承诺冷却: %v", events)
	}
}
