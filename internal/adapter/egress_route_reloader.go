package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/egress"
)

const (
	// routeRetryInitialDelay 是路由刷新失败后的首次重试间隔。
	routeRetryInitialDelay = 5 * time.Second
	// routeRetryMaxDelay 是指数退避的上限。
	routeRetryMaxDelay = 5 * time.Minute
)

// EgressRouteReloader 把数据库中的代理绑定整体刷新到进程内路由表，并负责刷新失败后的隔离与重试。
//
// 生命周期：Start 先同步完成首次载入（失败即启动失败），再启动唯一的重试 goroutine；Close 取消它并等待退出。
// 并发：mu 串行化“读库→替换路由表”，避免较早读到的旧结果在较新结果之后覆盖路由表；trigger 容量为 1，合并重复触发。
type EgressRouteReloader struct {
	// store 提供路由读取。
	store *db.Store
	// registry 是进程级路由表。
	registry *egress.Registry
	// logger 记录重试结果；不得写入凭证。
	logger *slog.Logger
	// mu 串行化整个“读库→替换路由表”过程。
	mu sync.Mutex
	// holds 是扫码绑定窗口内的账号隔离（账号 ID → 到期时间）：Reload 会在新路由表上重新应用未到期的隔离，
	// 到期或被 Release 后失效；有 TTL 保证任何提前返回的路径都不会让账号永久被隔离。holdMu 保护它，不与 mu 嵌套持有以外的锁。
	holdMu sync.Mutex
	holds  map[string]time.Time
	// trigger 通知重试 goroutine 刷新路由；容量 1，发送方不阻塞。
	trigger chan struct{}
	// initialDelay、maxDelay 是重试退避参数，测试可缩短。
	initialDelay, maxDelay time.Duration
	// cancel 取消重试 goroutine 的 Context；done 在其退出后关闭；二者由 Start 创建、Close 使用，startMu 保护。
	startMu sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewEgressRouteReloader 构造路由刷新器；store 与 registry 均为必需依赖，logger 可为空。
func NewEgressRouteReloader(store *db.Store, registry *egress.Registry, logger *slog.Logger) (*EgressRouteReloader, error) {
	if store == nil || store.AccountProxies == nil || registry == nil {
		return nil, errors.New("出站路由刷新器依赖不完整")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &EgressRouteReloader{store: store, registry: registry, logger: logger, trigger: make(chan struct{}, 1), holds: map[string]time.Time{}, initialDelay: routeRetryInitialDelay, maxDelay: routeRetryMaxDelay}, nil
}

// Reload 读取全部绑定并整体替换路由表。读取失败时不改动现有路由。
//
// 单个账号的绑定无法使用时（代理不存在、密码无法解密、参数非法）该账号被隔离而不是让整体失败。
func (r *EgressRouteReloader) Reload(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	// routes、err 是数据库返回的账号路由及其读取错误。
	routes, err := r.store.AccountProxies.EgressRoutes(ctx)
	if err != nil {
		return fmt.Errorf("读取账号代理路由: %w", err)
	}
	// converted 是转换后的内存路由；非法端点在 Registry.Replace 中同样被隔离。
	converted := make([]egress.Route, 0, len(routes))
	// route 是遍历 routes 时的当前元素。
	for _, route := range routes {
		converted = append(converted, egress.Route{
			AccountID: route.AccountID, Blocked: route.Blocked,
			Endpoint: egress.Endpoint{ID: route.ProxyID, Scheme: route.Scheme, Host: route.Host, Port: route.Port, Username: route.Username, Password: route.Password},
		})
	}
	// 在新路由表上重新应用仍有效的扫码绑定隔离，避免刷新把窗口内的隔离冲掉。
	r.holdMu.Lock()
	// now 是本次刷新判断隔离是否到期的时刻。
	now := time.Now()
	// expires 是该账号窗口隔离的到期时间。 id 是遍历到的账号 ID，只在本次循环体内使用。
	for id, expires := range r.holds {
		if now.After(expires) {
			delete(r.holds, id)
			continue
		}
		converted = append(converted, egress.Route{AccountID: id, Blocked: "代理绑定生效前暂停出站"})
	}
	// Replace 与 Hold 的 Block 都在 holdMu 内完成，避免并发 Hold 的隔离被基于旧快照的 Replace 覆盖。
	r.registry.Replace(converted)
	r.holdMu.Unlock()
	return nil
}

// Hold 立即隔离账号出站并在 ttl 内抵御路由刷新（刷新会重新应用隔离），直到 Release 或到期。
func (r *EgressRouteReloader) Hold(accountIDs []string, ttl time.Duration) {
	r.holdMu.Lock()
	// id 是遍历到的账号 ID，只在本次循环体内使用。
	for _, id := range accountIDs {
		r.holds[id] = time.Now().Add(ttl)
	}
	r.registry.Block(accountIDs, "代理绑定生效前暂停出站")
	r.holdMu.Unlock()
}

// Release 解除 Hold；下一次成功的 Reload 才会真正放行账号。
func (r *EgressRouteReloader) Release(accountIDs []string) {
	r.holdMu.Lock()
	// id 是遍历到的账号 ID，只在本次循环体内使用。
	for _, id := range accountIDs {
		delete(r.holds, id)
	}
	r.holdMu.Unlock()
}

// Block 立即隔离账号的全部出站（纯内存、立刻生效），并安排后台重试以恢复路由；用于刷新失败或绑定生效前的空窗期。
func (r *EgressRouteReloader) Block(accountIDs []string, reason string) {
	r.registry.Block(accountIDs, reason)
	r.Schedule()
}

// Schedule 请求后台重试刷新路由；重复请求被合并，永不阻塞调用方。
func (r *EgressRouteReloader) Schedule() {
	select {
	case r.trigger <- struct{}{}:
	default:
	}
}

// Start 同步完成首次路由载入（失败时返回错误，调用方应让启动失败），然后启动重试 goroutine。重复调用是空操作。
func (r *EgressRouteReloader) Start(ctx context.Context) error {
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := r.Reload(ctx); err != nil {
		return err
	}
	r.startMu.Lock()
	defer r.startMu.Unlock()
	if r.cancel != nil {
		return nil
	}
	// workerCtx 独立于启动 ctx：启动 ctx 在 Start 返回后可能被取消，而重试 goroutine 要活到 Close。
	workerCtx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan struct{})
	go r.retryLoop(workerCtx, r.done)
	return nil
}

// Close 停止重试 goroutine 并等待其退出，然后关闭路由表；幂等。
func (r *EgressRouteReloader) Close(context.Context) error {
	r.startMu.Lock()
	// cancel 取消派生 Context，调用方必须保证调用。 done 在后台 goroutine 结束时关闭，用于等待其退出。
	cancel, done := r.cancel, r.done
	r.cancel = nil
	r.startMu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	r.registry.Close()
	return nil
}

// retryLoop 等待触发后反复刷新路由直到成功（指数退避），成功后回到等待状态；ctx 取消时退出并关闭 done。
func (r *EgressRouteReloader) retryLoop(ctx context.Context, done chan struct{}) {
	defer close(done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.trigger:
		}
		// delay 是当前退避间隔。
		delay := r.initialDelay
		for {
			// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
			if err := r.Reload(ctx); err == nil {
				r.logger.Info("出站路由已恢复")
				break
			} else if ctx.Err() != nil {
				return
			} else {
				r.logger.Warn("出站路由刷新失败，稍后重试", "error", err.Error(), "retry_in", delay.String())
			}
			// timer 在退避间隔后触发下一次重试；ctx 取消时立即退出。
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			delay = min(delay*2, r.maxDelay)
		}
	}
}
