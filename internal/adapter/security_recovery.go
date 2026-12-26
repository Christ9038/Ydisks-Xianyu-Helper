package adapter

import (
	"context"
	"errors"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/protocol"
)

// securityRecoveryCloseWait 是停机时等待在途续期的上限；它小于应用组件共用的关闭预算，避免一次慢续期耗尽其他组件的收束时间。
const securityRecoveryCloseWait = 3 * time.Second

// SecurityRecovery 在后台执行安全中心触发的登录续期，使扫描和页面响应不必等待续期完成。
// goroutine 由本类型拥有，SecurityMonitor.Close 先等待其自然结束；超过上限仍未结束的续期由账号管理器停止时取消并等待，
// 续期时限与同账号并发合并也由账号运行时负责。
type SecurityRecovery struct {
	// store 读取最新凭证，用于识别请求期间用户已重新登录。
	store *db.Store
	// hold 是续期失败时需要更新比较基准的阻断记录，可为空。
	hold *SecurityHold
	// recover 请求账号运行时续期并返回是否成功，可能阻塞到续期结束；为空时不续期。
	recover func(context.Context, string, error) bool
	// mu 保护 closed，并保证 wg.Add 不与 Close 的等待并发。
	mu sync.Mutex
	// closed 表示已开始停机，不再接受新的续期。
	closed bool
	// wg 等待在途续期结束。
	wg sync.WaitGroup
}

// NewSecurityRecovery 创建由页面查询与违规扫描共用的后台续期执行器。
func NewSecurityRecovery(store *db.Store, hold *SecurityHold, recoverSession func(context.Context, string, error) bool) *SecurityRecovery {
	return &SecurityRecovery{store: store, hold: hold, recover: recoverSession}
}

// Request 在平台报告登录失效时后台发起一次续期并立即返回；其他错误忽略。
// used 是失败请求对应的凭证：登录态已被扫码登录或其他续期更新时跳过，避免对刚登录的账号误续期并误报需要扫码。
func (r *SecurityRecovery) Request(ctx context.Context, used db.CookiePlatformRuntimeData, err error) {
	if r == nil || r.recover == nil || !mtop.IsSessionExpiredErr(err) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	// recoverCtx 不受页面关闭或本轮扫描结束影响。
	recoverCtx := context.WithoutCancel(ctx)
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		// latest、loadErr 是当前凭证及读取错误；读取失败时无法证明已重新登录，仍按失效续期。
		latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(recoverCtx, used.ID)
		if errors.Is(loadErr, db.ErrNotFound) {
			return
		}
		if loadErr == nil && uploadCredentialFingerprint(latest, credentialScopeLogin) != uploadCredentialFingerprint(used, credentialScopeLogin) {
			return
		}
		if r.recover(recoverCtx, used.ID, err) || r.hold == nil {
			return
		}
		// after、afterErr 是续期失败后的凭证及读取错误；读取失败时保留原基准。
		if after, afterErr := r.store.Cookies.GetCookiePlatformRuntimeData(recoverCtx, used.ID); afterErr == nil {
			r.hold.rebaseLogin(used, after)
		}
	}()
}

// Close 拒绝新的续期，并在 ctx 与固定上限内等待在途续期结束；超时返回错误，可重复调用。
func (r *SecurityRecovery) Close(ctx context.Context) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	// waitCtx、cancel 是本次等待的时限。
	waitCtx, cancel := context.WithTimeout(ctx, securityRecoveryCloseWait)
	defer cancel()
	return waitGroupContext(waitCtx, &r.wg)
}

// waitGroupContext 等待 group 归零，ctx 先结束时返回其错误；等待 goroutine 随 group 归零退出。
func waitGroupContext(ctx context.Context, group *sync.WaitGroup) error {
	// done 在 group 归零后关闭。
	done := make(chan struct{})
	go func() {
		group.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// loginSessionCookie 是平台登录会话 Cookie，重新登录后必定换成新值。
const loginSessionCookie = "cookie2"

// credentialCookie 返回 credential 中名为 name 的 Cookie 值；Cookie 头没有时从快照查找，都没有时返回空串。
func credentialCookie(credential db.CookiePlatformRuntimeData, name string) string {
	// value 是 Cookie 头中的值。
	if value := protocol.TransCookies(credential.Value)[name]; value != "" {
		return value
	}
	// cookie 是快照中的单个 Cookie。
	for _, cookie := range cookierefresh.SnapshotFromMetadata(credential.MetadataJSON) {
		if cookie.Name == name && cookie.Value != "" {
			return cookie.Value
		}
	}
	return ""
}
