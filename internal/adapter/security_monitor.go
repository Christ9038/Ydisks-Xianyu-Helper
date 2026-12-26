package adapter

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

const (
	// defaultSecurityWatchInterval 是安全中心违规轮询的默认间隔（15 分钟，在违规发现及时性与平台请求频率之间折中）。
	defaultSecurityWatchInterval = 15 * time.Minute
	// securityHoldMinimum 是风控/会话过期/Token 耗尽后停止轮询的最短时长。
	securityHoldMinimum = 30 * time.Minute
)

// SecurityMonitor 定时轮询每个启用账号的安全中心，检测新增违规并推送通知。
type SecurityMonitor struct {
	// store 提供启用账号凭证列表、轮询基线与已通知编号持久化。
	store *db.Store
	// client 返回平台 MTOP 客户端。
	client func() mtop.Client
	// notifier 推送新增违规通知；为空时只更新水位、不推送。
	notifier *notify.Notifier
	// logger 记录不含凭证的轮询诊断。
	logger *slog.Logger
	// interval 是两轮扫描之间的间隔。
	interval time.Duration
	// hold 记录因风控/会话过期/Token 耗尽而暂缓轮询的账号。
	hold *securityHold
	// now 返回当前时间，测试可注入固定时钟。
	now func() time.Time
	// cancel 停止轮询 goroutine。
	cancel context.CancelFunc
	// wg 等待轮询 goroutine 退出。
	wg sync.WaitGroup
}

// NewSecurityMonitor 构造安全中心轮询 worker；interval 非正值时使用默认值。
func NewSecurityMonitor(store *db.Store, client func() mtop.Client, notifier *notify.Notifier, logger *slog.Logger, interval time.Duration) *SecurityMonitor {
	if interval <= 0 {
		interval = defaultSecurityWatchInterval
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &SecurityMonitor{
		store:    store,
		client:   client,
		notifier: notifier,
		logger:   logger,
		interval: interval,
		hold:     newSecurityHold(store),
		now:      time.Now,
	}
}

// Start 启动轮询 goroutine，返回前已注册停止信号。
func (m *SecurityMonitor) Start(ctx context.Context) error {
	if m == nil {
		return nil
	}
	// runCtx, cancel 将调用方生命周期 Context 收敛为可显式停止的轮询上下文。
	runCtx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.loop(runCtx)
	}()
	return nil
}

// Close 停止轮询并等待 goroutine 退出。
func (m *SecurityMonitor) Close(ctx context.Context) error {
	if m == nil || m.cancel == nil {
		return nil
	}
	m.cancel()
	m.wg.Wait()
	return nil
}

// loop 按固定间隔执行扫描，直到 ctx 取消。
func (m *SecurityMonitor) loop(ctx context.Context) {
	// ticker 是按间隔触发扫描的定时器。
	ticker := time.NewTicker(m.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.scan(ctx)
		}
	}
}

// scan 遍历所有启用账号并逐个检测新增违规。
func (m *SecurityMonitor) scan(ctx context.Context) {
	if m == nil || m.store == nil || m.store.Cookies == nil || m.store.SecurityViolationWatch == nil {
		return
	}
	// ids、err 保存所有启用账号的标识及读取错误。
	ids, err := m.store.Cookies.ListEnabledIDs(ctx)
	if err != nil {
		m.logger.Warn("安全中心轮询读取启用账号失败", "err", err)
		return
	}
	// id 是当前遍历的账号标识。
	for _, id := range ids {
		m.scanAccount(ctx, id)
	}
}

// scanAccount 检测单个账号的新增违规并推送通知。
func (m *SecurityMonitor) scanAccount(ctx context.Context, cookieID string) {
	// 风控/会话过期/Token 耗尽后的账号在阻断期内跳过，避免每轮都向平台发起请求。
	if m.hold.Paused(ctx, cookieID) {
		return
	}
	// 跳过已暂停的账号，避免对用户主动暂停的账号发起平台请求。
	if paused, _, err := m.store.Cookies.IsPaused(ctx, cookieID); err != nil || paused {
		return
	}
	// 跳过没有渠道订阅违规通知的账号，避免无谓的平台请求。
	if m.notifier != nil {
		// has、err 保存是否有订阅违规通知的渠道及查询错误。
		if has, err := m.notifier.HasChannelFor(ctx, cookieID, notify.EventViolationDetected); err != nil || !has {
			return
		}
	}
	// baseline、err 保存账号的违规基线时间（0 表示尚未建立）。
	baseline, err := m.store.SecurityViolationWatch.GetBaselineTime(ctx, cookieID)
	if err != nil {
		m.logger.Warn("安全中心读取轮询基线失败", "account_id", cookieID, "err", err)
		return
	}
	// detail、err 保存账号完整凭证视图（含 Cookie 快照 metadata）。
	detail, err := m.store.Cookies.GetCookiePlatformRuntimeData(ctx, cookieID)
	if err != nil {
		if !errors.Is(err, db.ErrNotFound) {
			m.logger.Warn("安全中心读取账号凭证失败", "account_id", cookieID, "err", err)
		}
		return
	}
	if !hasStoredCredential(detail) {
		return
	}
	// 声明账号作用域（代理路由）+ 后台节流 + 完整 Cookie 快照会话。
	requestCtx, session := withCookieSnapshot(ctx, detail)
	requestCtx = mtop.WithBackgroundPacing(requestCtx)
	// fetcher、ok 将基础 MTOP 客户端投影为安全中心只读能力。
	fetcher, ok := m.client().(mtop.SecurityCenterFetcher)
	if !ok {
		m.logger.Warn("安全中心平台能力未注入，跳过违规轮询")
		return
	}
	// page、err 保存账号第 1 页违规列表与错误。
	page, err := fetcher.FetchViolationListPage(requestCtx, detail.Value, 1, 20, "")
	if err != nil {
		// 登记账号级阻断；网络错误等只影响单个会话的失败不阻断。
		m.hold.Note(ctx, cookieID, err)
		m.logger.Debug("安全中心违规列表读取失败", "account_id", cookieID, "err", err)
		return
	}
	// 写回平台轮换的 Cookie，避免下一轮重复“过期、换发、重试”。
	if persistErr := m.persistSession(ctx, detail, session); persistErr != nil {
		m.logger.Warn("安全中心写回 Cookie 失败", "account_id", cookieID, "err", persistErr)
		return
	}
	if page == nil {
		return
	}
	// 首次成功读取：只建立基线不通知历史违规；即使列表为空也写基线，避免把第一条违规当成基线吞掉。
	if baseline == 0 {
		// err 保存写回轮询基线的错误。
		if err := m.store.SecurityViolationWatch.SetBaselineTime(ctx, cookieID, m.now().UnixMilli()); err != nil {
			m.logger.Warn("安全中心写回轮询基线失败", "account_id", cookieID, "err", err)
		}
		return
	}
	// seen、err 保存已通知编号集合，用于按编号去重（punish_id 不随时间单调递增）。
	seen, err := m.store.SecurityViolationWatch.SeenPunishIDs(ctx, cookieID)
	if err != nil {
		m.logger.Warn("安全中心读取已通知编号失败", "account_id", cookieID, "err", err)
		return
	}
	// v 是当前遍历的违规记录。
	for _, v := range page.Items {
		// 基线之前的违规视为历史，不再通知。
		if v.PunishTime <= baseline {
			continue
		}
		// 已通知过的编号跳过，避免重复投递。
		if _, notified := seen[v.PunishID]; notified {
			continue
		}
		// level 是通知级别：处罚中用 critical，其余用 warn。
		level := "warn"
		if v.Status == mtop.ViolationStatusPunishing {
			level = "critical"
		}
		if m.notifier != nil {
			// notifyErr 保存违规通知入队错误。
			if notifyErr := m.notifier.NotifyViolation(ctx, cookieID, "", v.PunishID, v.Title, v.Reason, v.Impact, v.StatusText, level, v.Point); notifyErr != nil {
				// 通知未成功入队：不标记已通知，下一轮重试。
				m.logger.Warn("安全中心违规通知入队失败，保留待重试", "account_id", cookieID, "punish_id", v.PunishID, "err", notifyErr)
				continue
			}
		}
		// 通知成功后记录已见编号，避免重复投递。
		if err := m.store.SecurityViolationWatch.MarkPunishIDSeen(ctx, cookieID, v.PunishID); err != nil {
			m.logger.Warn("安全中心记录已通知编号失败", "account_id", cookieID, "punish_id", v.PunishID, "err", err)
		}
	}
}

// persistSession 将平台请求期间轮换的 Cookie 写回账号。
func (m *SecurityMonitor) persistSession(ctx context.Context, detail db.CookiePlatformRuntimeData, session *mtop.CookieSession) error {
	if session == nil {
		return nil
	}
	// value、snapshot、changed 保存平台会话当前状态。
	value, snapshot, changed := session.State()
	if !changed {
		return nil
	}
	// metadata 保存移除旧快照后待写入的新 metadata。
	metadata := cookierefresh.MetadataWithoutSnapshot(detail.MetadataJSON)
	if snapshot != nil {
		metadata = cookierefresh.MetadataWithSnapshot(detail.MetadataJSON, snapshot)
	}
	// err 保存 Cookie 会话持久化错误。
	err := m.store.Cookies.UpdateRenewalCookie(ctx, detail.ID, value, metadata, time.Now().Unix())
	return err
}

// securityHold 记录因风控、会话过期或 Token 耗尽而停止安全中心轮询的账号。
// 状态只在内存中，进程重启清空；解除条件是凭证已变化且满最短时长，凭证不可读时保持阻断。
type securityHold struct {
	// store 读取账号凭证用于计算摘要。
	store *db.Store
	// now 返回当前时间，测试可替换。
	now func() time.Time
	// mu 保护 blocks；持锁期间不读取数据库。
	mu sync.Mutex
	// blocks 按账号保存阻断事实。
	blocks map[string]identityBlock
}

// newSecurityHold 创建安全中心轮询阻断记录。
func newSecurityHold(store *db.Store) *securityHold {
	return &securityHold{store: store, now: time.Now, blocks: map[string]identityBlock{}}
}

// fingerprint 返回账号当前凭证摘要；读取失败返回空串。
func (h *securityHold) fingerprint(ctx context.Context, accountID string, loginOnly bool) string {
	// credential、err 是凭证快照及读取错误；明文只用于计算摘要。
	credential, err := h.store.Cookies.GetCookiePlatformRuntimeData(ctx, accountID)
	if err != nil {
		return ""
	}
	return uploadCredentialFingerprint(credential, loginOnly)
}

// Paused 判断账号是否仍应停止轮询，满足解除条件时同时清除记录。
func (h *securityHold) Paused(ctx context.Context, accountID string) bool {
	h.mu.Lock()
	// block、held 是账号阻断事实及其是否存在。
	block, held := h.blocks[accountID]
	h.mu.Unlock()
	if !held {
		return false
	}
	// current 是当前凭证摘要。
	current := h.fingerprint(ctx, accountID, block.loginOnly)
	if current == "" {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if block.fingerprint == "" {
		// 登记时没有读到摘要，此刻无法证明凭证已更新，只补记比较基准。
		block.fingerprint = current
		h.blocks[accountID] = block
		return true
	}
	if current == block.fingerprint || h.now().Before(block.heldUntil) {
		return true
	}
	delete(h.blocks, accountID)
	return false
}

// Note 登记账号级平台错误；网络错误等只影响单个会话的失败返回 false。
func (h *securityHold) Note(ctx context.Context, accountID string, err error) bool {
	// expired 表示登录会话已失效。
	expired := mtop.IsSessionExpiredErr(err)
	if errors.Is(err, context.Canceled) || !expired && !mtop.IsRiskVerificationErr(err) && !mtop.IsMTopTokenExpiredErr(err) {
		return false
	}
	// block 以响应写回后的凭证为基准，避免响应自带的 Cookie 轮换直接解除阻断。
	block := identityBlock{fingerprint: h.fingerprint(ctx, accountID, expired), loginOnly: expired, heldUntil: h.now().Add(securityHoldMinimum)}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.blocks[accountID] = block
	return true
}
