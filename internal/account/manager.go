// Package account 实现多账号生命周期管理（supervisor）：
// 从 DB 加载启用的闲鱼账号，为每个账号起一个 engine.Account goroutine，
// 支持动态启停、状态查询、跨层 GetInstance（供 HTTP 手动发货等操作）。
//
// Manager 管理所有启用账号的运行实例。
package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

// ErrRestartIncomplete 表示账号重启在旧实例收束或新实例启动前被取消或失败，调用方可据此安排重试与状态展示。
var ErrRestartIncomplete = errors.New("账号重启未完成")

// legacyManagerShutdownTimeout 是兼容无 Context 停止入口时允许等待账号 worker 收束的最长预算。
const legacyManagerShutdownTimeout = 10 * time.Second

// credentialRecoveryTimeout 是一次由请求触发的共享协议续期的最长时间。
const credentialRecoveryTimeout = time.Minute

// Manager 管理所有账号运行时。
type Manager struct {
	store   *db.Store
	handler engine.Handler
	logger  *slog.Logger
	// replyDeliveryProvider 在每个账号运行实例构造时提供统一聊天应用发送端口。
	replyDeliveryProvider func() engine.ReplyDelivery
	// egress 是可选的账号级代理解析器；账号运行实例构造时读取并固定，代理变更通过重启账号生效。
	egress engine.EgressResolver

	mu       sync.Mutex
	accounts map[string]*managedAccount
	// stopping 保存正在执行删除/停止 fencing 的账号，阻止其被并发重新启动。
	stopping map[string]struct{}
	// stoppingAll 表示管理器正在执行全量关闭；关闭期间禁止新账号进入运行实例表。
	stoppingAll bool
	// recoveryClosed 表示已开始全量关闭，不再接受请求续期；关闭完成后仍保持，只由 StartAll 解除，由 mu 保护。
	recoveryClosed bool
	runCtx         context.Context
	// recoveries 按登记序号保存在途请求续期的取消函数，由 mu 保护；全量停止时统一取消。
	recoveries map[uint64]context.CancelFunc
	// recoverySeq 是下一个续期登记序号，由 mu 保护。
	recoverySeq uint64
	// recoveryGroup 等待在途请求续期结束；Add 只在持有 mu 且未全量停止时执行。
	recoveryGroup sync.WaitGroup
}

// managedAccount 用于本次流程后续判断的managed账号
type managedAccount struct {
	cookieID string
	acc      *engine.Account
	cancel   context.CancelFunc
	done     chan struct{} // Run 返回后关闭
	// stopping 表示该运行实例已经收到停止请求；保持为 true 直到完整收束，防止重启逃逸。
	stopping bool
	err      error
}

// NewManager 构造管理器。
func NewManager(store *db.Store, handler engine.Handler, logger *slog.Logger) *Manager {
	return NewManagerWithReplyDelivery(store, handler, logger, nil)
}

// NewManagerWithReplyDelivery 构造支持聊天应用完整回复发送端口的账号管理器。
// provider 只在账号实例创建时读取，组合根应在启动管理器前完成其闭包所引用的服务装配。
func NewManagerWithReplyDelivery(store *db.Store, handler engine.Handler, logger *slog.Logger, provider func() engine.ReplyDelivery) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	return &Manager{
		store:                 store,
		handler:               handler,
		logger:                logger,
		replyDeliveryProvider: provider,
		accounts:              make(map[string]*managedAccount),
		stopping:              make(map[string]struct{}),
		recoveries:            make(map[uint64]context.CancelFunc),
	}
}

// NewManagerWithEgress 构造同时支持聊天应用发送端口和账号级代理的账号管理器。
// egress 为空表示全部账号直连；非空时每个账号的 WebSocket 与协议续期按其绑定的代理出站。
func NewManagerWithEgress(store *db.Store, handler engine.Handler, logger *slog.Logger, provider func() engine.ReplyDelivery, egress engine.EgressResolver) *Manager {
	// manager 保存 NewManagerWithReplyDelivery 的返回值。
	manager := NewManagerWithReplyDelivery(store, handler, logger, provider)
	manager.egress = egress
	return manager
}

// StartAll 从 DB 加载所有启用的账号并启动。
// 已禁用的账号不启动；启动失败的账号记录错误但不影响其他账号。
// StartAll 启动All。
func (m *Manager) StartAll(ctx context.Context) error {
	if ctx == nil {
		return errors.New("启动全部账号需要生命周期 Context")
	}
	m.mu.Lock()
	m.runCtx = ctx
	m.recoveryClosed = false
	m.mu.Unlock()
	// credentials 是系统启动视角下已过滤启用状态、仅含 Cookie 的最小凭证集合。
	credentials, err := m.store.Cookies.ListEnabledRuntimeCredentials(ctx)
	if err != nil {
		return fmt.Errorf("加载账号失败: %w", err)
	}
	// credential 是当前允许启动的账号及其短暂 Cookie 明文，不得离开运行时边界。
	for _, credential := range credentials {
		if err := m.Start(ctx, credential.ID, credential.Value); err != nil { // err 表示当前账号运行实例启动失败，但不阻断其他账号。
			m.logger.Error("启动账号失败", "account", credential.ID, "err", err)
		}
	}
	return nil
}

/*
StartAll 只把启用账号交给运行时 supervisor。
凭证查询由 db repository 负责解密和范围收敛。
启动失败只记录当前账号错误，继续处理其他账号。
调用方负责提供进程级生命周期 Context。
*/

// Start 启动单个账号（若已在运行则跳过；若上次实例已退出则清理后重启）。
func (m *Manager) Start(ctx context.Context, cookieID, cookieValue string) error {
	if ctx == nil {
		return errors.New("启动账号需要生命周期 Context")
	}
	m.mu.Lock()
	if m.stoppingAll {
		m.mu.Unlock()
		return fmt.Errorf("账号管理器正在停止")
	}
	// stopping 表示当前账号是否已进入删除/停止 fencing。
	if _, stopping := m.stopping[cookieID]; stopping {
		m.mu.Unlock()
		return fmt.Errorf("账号 %s 正在停止", cookieID)
	}
	if m.runCtx != nil {
		ctx = m.runCtx
	}
	if // ma、ok 用于本次流程后续判断的ma、ok
	ma, ok := m.accounts[cookieID]; ok {
		// 停止曾超时的旧实例只有在运行协程和已登记任务都结束后才允许替换，否则仍可能并存两个运行实例。
		if ma.stopping && !ma.stopFinished() {
			m.mu.Unlock()
			return fmt.Errorf("账号 %s 正在停止", cookieID)
		}
		// 已存在：若已退出则清理后重启，否则跳过。select 非阻塞，持锁安全。
		select {
		case <-ma.done:
			delete(m.accounts, cookieID)
		default:
			m.mu.Unlock()
			m.logger.Info("账号已在运行，跳过", "account", cookieID)
			return nil
		}
	}
	// replyDelivery 保存构造该账号时固定的聊天应用完整回复端口。
	var replyDelivery engine.ReplyDelivery
	if m.replyDeliveryProvider != nil {
		replyDelivery = m.replyDeliveryProvider()
	}
	// acc 用于本次流程后续判断的acc
	acc := engine.New(engine.Config{
		CookieID:      cookieID,
		CookieStr:     cookieValue,
		Store:         m.store,
		Handler:       m.handler,
		Logger:        m.logger,
		ReplyDelivery: replyDelivery,
		Egress:        m.egress,
	})
	// accCtx、cancel 用于本次流程后续判断的accCtx、cancel
	accCtx, cancel := context.WithCancel(ctx)
	// ma 用于本次流程后续判断的ma
	ma := &managedAccount{
		cookieID: cookieID,
		acc:      acc,
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	m.accounts[cookieID] = ma
	m.mu.Unlock()

	m.logger.Info("启动账号", "account", cookieID)
	go func() {
		// err 用于本次流程后续判断的err
		err := acc.Run(accCtx)
		m.mu.Lock()
		ma.err = err
		m.mu.Unlock()
		close(ma.done)
		m.logger.Info("账号运行结束", "account", cookieID, "err", err)
	}()
	return nil
}

// stopFinished 非阻塞地报告旧实例的运行协程已退出且账号任务全部结束。
func (ma *managedAccount) stopFinished() bool {
	select {
	case <-ma.done:
		return ma.acc.StopCompleted()
	default:
		return false
	}
}

// BeginStopping 建立账号停止 fencing，阻止新的运行实例在删除流程中启动。
func (m *Manager) BeginStopping(cookieID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	// exists 表示当前账号是否已有其他删除流程建立 fencing。
	if _, exists := m.stopping[cookieID]; exists {
		return false
	}
	m.stopping[cookieID] = struct{}{}
	return true
}

// EndStopping 释放账号停止 fencing，供删除成功或失败后的收束路径调用。
func (m *Manager) EndStopping(cookieID string) {
	m.mu.Lock()
	delete(m.stopping, cookieID)
	m.mu.Unlock()
}

// Stop 停止单个账号，并兼容不需要错误返回值的旧调用方。
func (m *Manager) Stop(cookieID string) {
	// stopCtx、stopCancel 为兼容入口创建受限关闭预算，避免无 Context 调用无限等待账号 goroutine。
	stopCtx, stopCancel := context.WithTimeout(context.Background(), legacyManagerShutdownTimeout)
	defer stopCancel()
	_ = m.StopContext(stopCtx, cookieID)
}

// StopContext 在 ctx 约束内停止单个账号；超时后保留运行实例记录，避免误报已清理。
func (m *Manager) StopContext(ctx context.Context, cookieID string) error {
	if ctx == nil {
		return errors.New("停止账号需要关闭 Context")
	}
	m.mu.Lock()
	// ma、ok 用于本次流程后续判断的ma、ok
	ma, ok := m.accounts[cookieID]
	if ok {
		// stopping 标记会阻止 Start 在停止上下文超时后重新替换仍可能存活的运行实例。
		ma.stopping = true
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	// err 表示账号运行时停止失败或停止等待超时。
	if err := ma.acc.StopContext(ctx); err != nil {
		return fmt.Errorf("停止账号 %s 失败: %w", cookieID, err)
	}
	ma.cancel()
	select {
	case <-ma.done:
	case <-ctx.Done():
		return fmt.Errorf("等待账号 %s 运行协程退出失败: %w", cookieID, ctx.Err())
	}
	m.mu.Lock()
	if // current 用于本次流程后续判断的current
	current := m.accounts[cookieID]; current == ma {
		delete(m.accounts, cookieID)
	}
	m.mu.Unlock()
	m.logger.Info("账号已停止", "account", cookieID)
	return nil
}

// GetInstance 跨层获取账号运行时的消息发送句柄（供 HTTP 手动发货等操作）。
// 返回 automation.MessageSender 接口而非具体 *engine.Account，避免上层
// 直接依赖 engine 包内部类型；*engine.Account 实现该接口。
// GetInstance 读取Instance。
func (m *Manager) GetInstance(cookieID string) (automation.MessageSender, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// ma、ok 用于本次流程后续判断的ma、ok
	ma, ok := m.accounts[cookieID]
	if !ok {
		return nil, false
	}
	return ma.acc, true
}

// Sender 实现 automation.SenderProvider，供自动化中心复用当前在线账号的 WS 发送能力。
func (m *Manager) Sender(cookieID string) (automation.MessageSender, bool) {
	return m.GetInstance(cookieID)
}

// RecoverExpiredCredential 把上层 MTOP API 确认的 Session 失效
// 统一转交给账号 Handler 的协议续期流程。调用方必须先释放账号凭证锁。
// 续期不随调用方取消，只在 StopAllContext 时取消；开始停止后不接受新续期，直到再次 StartAll。
// RecoverExpiredCredential 封装RecoverExpiredCredential业务协调。
func (m *Manager) RecoverExpiredCredential(ctx context.Context, cookieID string) bool {
	if m == nil || m.handler == nil {
		return false
	}
	// renewCtx 脱离单个 HTTP 请求的取消：续期结果由所有等待者共享，某个页面关闭不能让运行中的账号被判定为续期失败。
	renewCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), credentialRecoveryTimeout)
	defer cancel()
	m.mu.Lock()
	if m.stoppingAll || m.recoveryClosed {
		m.mu.Unlock()
		return false
	}
	// seq 是本次续期的登记序号。
	seq := m.recoverySeq
	m.recoverySeq++
	m.recoveries[seq] = cancel
	m.recoveryGroup.Add(1)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.recoveries, seq)
		m.mu.Unlock()
		m.recoveryGroup.Done()
	}()
	return m.handler.OnPasswordLoginRefresh(renewCtx, cookieID)
}

// RuntimeStatuses 返回所有已启动账号的实时状态快照。
func (m *Manager) RuntimeStatuses() map[string]engine.RuntimeStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	// statuses 用于本次流程后续判断的statuses
	statuses := make(map[string]engine.RuntimeStatus, len(m.accounts))
	// id、ma 表示当前遍历过程中的id、ma
	for id, ma := range m.accounts {
		// status 用于本次流程后续判断的状态
		status := ma.acc.RuntimeStatus()
		select {
		case <-ma.done:
			if status.State != engine.RuntimeAuthExpired && status.State != engine.RuntimeVerificationRequired {
				status.State = engine.RuntimeError
				status.Connected = false
				status.Message = "账号服务已退出"
				if ma.err != nil && ma.err != context.Canceled {
					status.Message = ma.err.Error()
				}
				status.UpdatedAt = time.Now()
			}
		default:
		}
		statuses[id] = status
	}
	return statuses
}

// Restart 在同一个调用方 Context 内停止旧实例、读取最新 Cookie 并启动新实例。
// 取消发生在停止前时不改变现有实例；停止后的取消会返回 ErrRestartIncomplete，调用方不得将其视为重启成功。
// 本入口保留消息 Token 风控阻断，供续期调度器等自动重启使用；用户主动操作必须改用 RestartForUser。
func (m *Manager) Restart(ctx context.Context, cookieID string) error {
	return m.restart(ctx, cookieID, false)
}

// RestartForUser 在用户主动启用账号、更新 Cookie 或登录成功后重启账号，并先解除消息 Token 风控阻断。
// 解除发生在旧实例停止之后、新实例启动之前，避免旧实例在解除后又写入一次失败记录。
func (m *Manager) RestartForUser(ctx context.Context, cookieID string) error {
	return m.restart(ctx, cookieID, true)
}

// restart 是 Restart 与 RestartForUser 的共同实现；releaseRiskBlock 为 true 时在启动前删除风控阻断记录。
func (m *Manager) restart(ctx context.Context, cookieID string, releaseRiskBlock bool) error {
	if ctx == nil {
		return fmt.Errorf("%w: 重启账号需要生命周期 Context", ErrRestartIncomplete)
	}
	// contextErr 是进入有副作用的停止阶段前检测到的取消或超时原因。
	if contextErr := ctx.Err(); contextErr != nil {
		return fmt.Errorf("%w: %w", ErrRestartIncomplete, contextErr)
	}
	// fallbackCookie 是停止旧实例前读到的 Cookie 明文；先读后停，凭证读不出来时保留仍在运行的旧实例。
	fallbackCookie := ""
	if m.store != nil && m.store.Cookies != nil {
		// currentCookie、preflightErr 是停止前的凭证读取结果及失败原因。
		currentCookie, preflightErr := m.store.Cookies.GetValue(ctx, cookieID)
		if preflightErr != nil && !errors.Is(preflightErr, db.ErrNotFound) {
			return fmt.Errorf("%w: 读取账号详情失败: %w", ErrRestartIncomplete, preflightErr)
		}
		fallbackCookie = currentCookie
	}
	// stopErr 是旧运行实例在调用方关闭预算内未能完整收束的原因。
	if stopErr := m.StopContext(ctx, cookieID); stopErr != nil {
		return fmt.Errorf("%w: 停止旧账号实例失败: %w", ErrRestartIncomplete, stopErr)
	}
	if releaseRiskBlock && m.store != nil && m.store.TokenRisks != nil {
		// releaseErr 是删除风控阻断记录失败的原因；不解除就启动只会立即被阻断，因此直接返回给用户。
		if releaseErr := m.store.TokenRisks.Clear(ctx, cookieID); releaseErr != nil {
			return fmt.Errorf("%w: 解除风控阻断失败: %w", ErrRestartIncomplete, releaseErr)
		}
	}
	// contextErr 是旧实例已停止后、读取敏感 Cookie 前检测到的取消或超时原因。
	if contextErr := ctx.Err(); contextErr != nil {
		return fmt.Errorf("%w: %w", ErrRestartIncomplete, contextErr)
	}
	// cookieValue 是重启运行实例所需的单值 Cookie 明文，不包含登录密码或账号资料。
	cookieValue, err := m.store.Cookies.GetValue(ctx, cookieID)
	if errors.Is(err, db.ErrNotFound) {
		return fmt.Errorf("%w: 读取账号详情失败: %w", ErrRestartIncomplete, err)
	}
	if err != nil {
		// 旧实例已经停止，瞬时读取失败不能让账号静默离线；新实例连接前会再次从数据库重载最新凭证。
		cookieValue = fallbackCookie
	}
	// contextErr 是启动新实例前检测到的取消或超时原因，避免把已取消调用转换为后台实例。
	if contextErr := ctx.Err(); contextErr != nil {
		return fmt.Errorf("%w: %w", ErrRestartIncomplete, contextErr)
	}
	// startErr 是读取最新 Cookie 后无法创建新运行实例的原因。
	if startErr := m.Start(ctx, cookieID, cookieValue); startErr != nil {
		return fmt.Errorf("%w: 启动新账号实例失败: %w", ErrRestartIncomplete, startErr)
	}
	return nil
}

// StopAll 停止所有运行中的账号，用于进程优雅退出，并兼容旧调用方。
// 先在锁内收集 cookieID 列表再解锁逐个停，避免持锁等待 goroutine 退出。
// StopAll 停止All。
func (m *Manager) StopAll() {
	// stopCtx、stopCancel 为兼容入口创建受限关闭预算，避免进程退出时无限等待账号 worker。
	stopCtx, stopCancel := context.WithTimeout(context.Background(), legacyManagerShutdownTimeout)
	defer stopCancel()
	_ = m.StopAllContext(stopCtx)
}

// recoveryGrace 返回停止时等待在途续期自然结束的时长：剩余关闭预算的一半，其余留给取消后的收束和后续组件。
func recoveryGrace(ctx context.Context) time.Duration {
	// deadline、limited 是关闭预算的截止时间及其是否存在。
	deadline, limited := ctx.Deadline()
	if !limited {
		return legacyManagerShutdownTimeout / 2
	}
	return time.Until(deadline) / 2
}

// StopAllContext 在同一个关闭上下文内停止所有账号并收束在途请求续期：先留出宽限期接收平台已换发的 Cookie，再取消并等待。
// 单个账号停止失败不影响其余账号与续期的收束；超时返回时保留未完成实例，全部错误合并返回。
func (m *Manager) StopAllContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("停止全部账号需要关闭 Context")
	}
	m.mu.Lock()
	// stoppingAll 在收集账号前建立全局 fencing，防止并发 Start 把新实例遗漏在本次关闭之外。
	m.stoppingAll = true
	m.recoveryClosed = true
	// ids 用于本次流程后续判断的ids
	ids := make([]string, 0, len(m.accounts))
	// id 表示当前遍历过程中的标识
	for id := range m.accounts {
		ids = append(ids, id)
	}
	m.mu.Unlock()
	// stopErr 累计各账号的停止错误；仍须继续取消续期，否则它会在存储关闭后继续请求平台或写库。
	var stopErr error
	// id 表示当前遍历过程中的标识
	for _, id := range ids {
		stopErr = errors.Join(stopErr, m.StopContext(ctx, id))
	}
	// recovered 在全部在途续期退出后关闭；recoveryClosed 已阻止新的登记。
	recovered := make(chan struct{})
	go func() {
		m.recoveryGroup.Wait()
		close(recovered)
	}()
	select {
	case <-recovered:
	case <-time.After(recoveryGrace(ctx)):
		// 宽限期内仍未返回的平台响应只能放弃。
		m.mu.Lock()
		// cancelRecovery 是单个在途续期的取消函数。
		for _, cancelRecovery := range m.recoveries {
			cancelRecovery()
		}
		m.mu.Unlock()
		select {
		case <-recovered:
		case <-ctx.Done():
			return errors.Join(stopErr, fmt.Errorf("等待账号续期退出失败: %w", ctx.Err()))
		}
	}
	if stopErr != nil {
		return stopErr
	}
	m.mu.Lock()
	// stoppingAll 仅在所有已登记实例收束后解除；超时返回时保留 fencing，供下一次 StopAllContext 重试。
	if len(m.accounts) == 0 {
		m.stoppingAll = false
	}
	m.mu.Unlock()
	return nil
}
