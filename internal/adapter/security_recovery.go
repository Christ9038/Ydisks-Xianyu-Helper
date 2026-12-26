package adapter

import (
	"context"
	"errors"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// securityRecoveryCloseWait 是停机时等待在途续期的上限；它小于应用组件共用的关闭预算，避免一次慢续期耗尽其他组件的收束时间。
const securityRecoveryCloseWait = 3 * time.Second

// SecurityRecovery 在后台执行安全中心触发的登录续期，使扫描和页面响应不必等待续期完成。
// goroutine 由本类型拥有并由 SecurityMonitor.Close 收束；续期自身由账号运行时限时，同一账号的并发续期也由其合并。
type SecurityRecovery struct {
	// store 读取最新凭证，用于识别请求期间用户已重新登录。
	store *db.Store
	// recover 请求账号运行时续期，可能阻塞到续期结束；为空时不续期。
	recover func(context.Context, string, error)
	// mu 保护 closed，并保证 wg.Add 不与 Close 的等待并发。
	mu sync.Mutex
	// closed 表示已开始停机，不再接受新的续期。
	closed bool
	// wg 等待在途续期结束。
	wg sync.WaitGroup
}

// NewSecurityRecovery 创建由页面查询与违规扫描共用的后台续期执行器。
func NewSecurityRecovery(store *db.Store, recoverSession func(context.Context, string, error)) *SecurityRecovery {
	return &SecurityRecovery{store: store, recover: recoverSession}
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
		r.recover(recoverCtx, used.ID, err)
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
