package adapter

import (
	"context"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
	"xianyu-go/internal/xianyu/mtop"
)

// defaultSecurityWatchInterval 是安全中心违规轮询的默认间隔。
const defaultSecurityWatchInterval = 5 * time.Minute

// SecurityMonitor 定时轮询每个启用账号的安全中心，检测新增违规并推送通知。
type SecurityMonitor struct {
	// store 提供启用账号凭证列表与轮询水位持久化。
	store *db.Store
	// client 返回平台 MTOP 客户端。
	client func() mtop.Client
	// notifier 推送新增违规通知；为空时只更新水位、不推送。
	notifier *notify.Notifier
	// logger 记录不含凭证的轮询诊断。
	logger *slog.Logger
	// interval 是两轮扫描之间的间隔。
	interval time.Duration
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
	return &SecurityMonitor{store: store, client: client, notifier: notifier, logger: logger, interval: interval}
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
	// creds, err 保存所有启用账号的运行时 Cookie 凭证。
	creds, err := m.store.Cookies.ListEnabledRuntimeCredentials(ctx)
	if err != nil {
		m.logger.Warn("安全中心轮询读取启用账号失败", "err", err)
		return
	}
	// cred 是当前遍历的账号凭证。
	for _, cred := range creds {
		m.scanAccount(ctx, cred.ID, cred.Value)
	}
}

// scanAccount 检测单个账号的新增违规并推送通知。
func (m *SecurityMonitor) scanAccount(ctx context.Context, cookieID, cookieValue string) {
	if m.client == nil {
		return
	}
	// fetcher, ok 将基础 MTOP 客户端投影为安全中心只读能力。
	fetcher, ok := m.client().(mtop.SecurityCenterFetcher)
	if !ok {
		m.logger.Warn("安全中心平台能力未注入，跳过违规轮询")
		return
	}
	// page, err 保存账号第 1 页违规列表（最新 20 条）与错误。
	page, err := fetcher.FetchViolationListPage(ctx, cookieValue, 1, 20, "")
	if err != nil {
		m.logger.Debug("安全中心违规列表读取失败", "account_id", cookieID, "err", err)
		return
	}
	if page == nil {
		return
	}
	// lastSeen, err 保存账号已见过的最高违规编号；0 表示尚未建立基线。
	lastSeen, err := m.store.SecurityViolationWatch.GetLastSeenPunishID(ctx, cookieID)
	if err != nil {
		m.logger.Warn("安全中心读取轮询水位失败", "account_id", cookieID, "err", err)
		return
	}
	// maxID 保存本轮观察到的最高违规编号。
	maxID := lastSeen
	// v 是当前遍历的违规记录。
	for _, v := range page.Items {
		// id, parseErr 保存违规编号的数值形式与解析错误。
		id, parseErr := strconv.ParseInt(v.PunishID, 10, 64)
		if parseErr != nil || id <= 0 {
			continue
		}
		if id > maxID {
			maxID = id
		}
		// 首轮（lastSeen==0）只建立基线不通知，避免历史违规刷屏；之后只通知新增违规。
		if lastSeen > 0 && id > lastSeen {
			// level 是通知级别：处罚中用 critical，其余用 warn。
			level := "warn"
			if v.Status == mtop.ViolationStatusPunishing {
				level = "critical"
			}
			if m.notifier != nil {
				m.notifier.NotifyViolation(ctx, cookieID, "", v.PunishID, v.Title, v.Reason, v.Impact, v.StatusText, level, v.Point)
			}
		}
	}
	if maxID > lastSeen {
		// err 保存写回轮询水位的错误。
		if err := m.store.SecurityViolationWatch.SetLastSeenPunishID(ctx, cookieID, maxID); err != nil {
			m.logger.Warn("安全中心写回轮询水位失败", "account_id", cookieID, "err", err)
		}
	}
}
