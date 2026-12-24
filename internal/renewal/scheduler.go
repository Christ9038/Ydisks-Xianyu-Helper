package renewal

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
	apirenew "xianyu-go/internal/xianyu/renew"
)

// loginRenewInterval 用于本次流程后续判断的登录RenewInterval
const (
	loginRenewInterval     = 600 * time.Second
	cookiesRefreshInterval = 600 * time.Second
	apiCookieRenewInterval = 4 * time.Hour
	accountRequestInterval = time.Minute
	sessionExpiredCooldown = 300 * time.Second
	riskHoldMinimum        = 30 * time.Minute // 风控暂停的最短时长，还须凭证已变化才解除
	passwordLoginCooldown  = 300 * time.Second
	passwordErrorCooldown  = 5 * time.Hour
	// legacySchedulerWaitTimeout 是兼容无 Context 停止与等待入口的最长收束预算。
	legacySchedulerWaitTimeout = 10 * time.Second
)

// loginRenewEnabledSetting 用于本次流程后续判断的登录Renew启用状态设置
const (
	loginRenewEnabledSetting      = "renewal.login_renew.enabled"
	loginRenewIntervalSetting     = "renewal.login_renew.interval_seconds"
	apiCookieRenewEnabledSetting  = "renewal.api_cookie_renew.enabled"
	apiCookieRenewIntervalSetting = "renewal.api_cookie_renew.interval_seconds"
	cookiesRefreshEnabledSetting  = "renewal.cookies_refresh.enabled"
	cookiesRefreshIntervalSetting = "renewal.cookies_refresh.interval_seconds"
)

// AccountStarter 用于本次流程后续判断的账号Starter
type AccountStarter interface {
	Start(ctx context.Context, cookieID, cookieValue string) error
}

// accountRestarter 用于本次流程后续判断的账号Restarter
type accountRestarter interface {
	Restart(ctx context.Context, cookieID string) error
}

// PasswordRefresher 用于本次流程后续判断的密码Refresher
type PasswordRefresher interface {
	OnPasswordLoginRefresh(ctx context.Context, cookieID string) bool
}

// Scheduler 用于本次流程后续判断的Scheduler
type Scheduler struct {
	mu        sync.Mutex
	store     *db.Store
	starter   AccountStarter
	refresher PasswordRefresher
	logger    *slog.Logger
	mtop      *mtop.ClientImpl
	api       apirenew.Service
	cooldown  *CooldownManager
	notifier  RenewalNotifier
	// verifications 是可选的待验证登记表，由 mu 保护；只在 Run 之前设置，nil 表示不提供验证通道。
	verifications VerificationRegistry
	runOnce       sync.Once
	done          chan struct{}
	workers       sync.WaitGroup
	watchers      sync.WaitGroup
	// runCancel 取消当前调度器派生的运行上下文；只有 Run 成功登记后才非空。
	runCancel context.CancelFunc
	// runStarted 标识 Run 是否已经登记并创建了调度器运行上下文。
	runStarted bool
	// stopRequested 标识尚未启动时是否已经收到停止请求，防止停止与启动并发时重新逃逸。
	stopRequested bool
}

// RenewalNotifier 用于本次流程后续判断的RenewalNotifier
type RenewalNotifier interface {
	NotifyAccountEvent(cookieID, eventType, level, title, body string)
}

// NewScheduler 的最后一个参数可选，用于发送连续续期失败告警，保持旧调用方兼容。
func NewScheduler(store *db.Store, starter AccountStarter, refresher PasswordRefresher, logger *slog.Logger, notifiers ...RenewalNotifier) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	// notifier 用于本次流程后续判断的notifier
	var notifier RenewalNotifier
	if len(notifiers) > 0 {
		notifier = notifiers[0]
	}
	// 注入的 logger 统一附加子系统标记，使运行日志可以按来源区分续期任务诊断。
	return &Scheduler{
		store:     store,
		starter:   starter,
		refresher: refresher,
		logger:    logger.With("subsys", "renewal"),
		mtop:      mtop.NewClient(),
		api:       apirenew.Service{},
		cooldown:  GlobalCooldown,
		notifier:  notifier,
		done:      make(chan struct{}),
	}
}

// Run 执行当前值。
func (s *Scheduler) Run(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	if ctx == nil {
		return
	}
	s.runOnce.Do(func() {
		// runCtx、cancel 将父生命周期转换为调度器私有的可主动停止上下文。
		runCtx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		if s.stopRequested {
			s.mu.Unlock()
			cancel()
			return
		}
		// runStarted 标识调度器已进入可等待的运行状态。
		s.runStarted = true
		s.runCancel = cancel
		s.mu.Unlock()
		go func() {
			defer close(s.done)
			defer cancel()
			s.workers.Add(2)
			go func() {
				defer s.workers.Done()
				s.runFixed(runCtx, "login_renew", loginRenewEnabledSetting, loginRenewIntervalSetting, false, loginRenewInterval, s.executeLoginRenew)
			}()
			// 官网静默插件在账号启动时执行，并由此任务按保守频率持续检查；闲鱼
			// 下发的 sdkSilent 疲劳窗口仍会在请求前阻止重复续期。
			// cookies_refresh 仅作为旧配置名的兼容别名。两套配置必须汇聚到同一个
			// goroutine，否则同时开启时会重复续期并连续重启同一账号。
			go func() {
				defer s.workers.Done()
				s.runAPICookieRenewFixed(runCtx)
			}()
			s.workers.Wait()
			s.watchers.Wait()
		}()
	})
}

// StopContext 主动取消续期调度器并在 ctx 允许的时间内等待所有任务和迟到响应 watcher 收束。
// 调用可重复执行；已经停止或尚未启动的调度器视为成功完成。
func (s *Scheduler) StopContext(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		return errors.New("停止续期调度器需要关闭 Context")
	}
	s.mu.Lock()
	// cancel 是调度器运行上下文的取消函数快照，避免持锁执行取消回调。
	cancel := s.runCancel
	// runStarted 区分尚未启动的调度器，避免等待永远不会关闭的 done 通道。
	runStarted := s.runStarted
	if !runStarted {
		// stopRequested 将先停止与后续 Run 串行化，保证停止请求不会被并发启动绕过。
		if !s.stopRequested {
			s.stopRequested = true
			if s.done != nil {
				close(s.done)
			}
		}
	}
	s.mu.Unlock()
	if !runStarted {
		return nil
	}
	if cancel != nil {
		cancel()
	}
	return s.WaitContext(ctx)
}

// Stop 主动停止调度器并无限期等待，兼容旧调用方的无错误返回签名。
func (s *Scheduler) Stop() {
	// stopCtx、stopCancel 为兼容入口提供受限停止预算，避免迟到 watcher 无限阻塞调用方。
	stopCtx, stopCancel := context.WithTimeout(context.Background(), legacySchedulerWaitTimeout)
	defer stopCancel()
	_ = s.StopContext(stopCtx)
}

// Wait 等待定时循环和迟到响应 watcher 完成。
func (s *Scheduler) Wait() {
	// waitCtx、waitCancel 为兼容入口提供受限等待预算，避免后台续期任务失联后永久阻塞。
	waitCtx, waitCancel := context.WithTimeout(context.Background(), legacySchedulerWaitTimeout)
	defer waitCancel()
	_ = s.WaitContext(waitCtx)
}

// WaitContext 在 ctx 约束内等待定时循环和 watcher 完成。
func (s *Scheduler) WaitContext(ctx context.Context) error {
	if s == nil || s.done == nil {
		return nil
	}
	if ctx == nil {
		return errors.New("等待续期调度器需要关闭 Context")
	}
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// runAPICookieRenewFixed 封装运行API登录凭证RenewFixed业务协调。
func (s *Scheduler) runAPICookieRenewFixed(ctx context.Context) {
	if s.apiRenewEnabled(ctx) {
		s.executeAPICookieRenew(ctx)
	}
	for {
		// timer 用于本次流程后续判断的定时器
		timer := time.NewTimer(s.apiRenewInterval(ctx))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if !s.apiRenewEnabled(ctx) {
			continue
		}
		s.logger.Debug("执行续期任务", "task", "api_cookie_renew")
		s.executeAPICookieRenew(ctx)
	}
}

// runFixed 封装运行Fixed业务协调。
func (s *Scheduler) runFixed(ctx context.Context, name, settingKey, intervalKey string, defaultEnabled bool, defaultInterval time.Duration, fn func(context.Context)) {
	if s.settingEnabled(ctx, settingKey, defaultEnabled) {
		fn(ctx)
	}
	for {
		// interval 用于本次流程后续判断的interval
		interval := s.settingInterval(ctx, intervalKey, defaultInterval)
		// timer 用于本次流程后续判断的定时器
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if !s.settingEnabled(ctx, settingKey, defaultEnabled) {
			continue
		}
		s.logger.Debug("执行续期任务", "task", name)
		fn(ctx)
	}
}

// executeLoginRenew 封装execute登录Renew业务协调。
func (s *Scheduler) executeLoginRenew(ctx context.Context) {
	s.cleanupExpiredLogs(ctx)
	// batchID 用于本次流程后续判断的批次ID
	batchID := newBatchID()
	// accounts、err 用于本次流程后续判断的accounts、err
	accounts, err := s.store.Cookies.ActiveRenewalRuntimeAccounts(ctx)
	if err != nil {
		s.logger.Warn("login_renew 加载账号失败", "err", err)
		return
	}
	// i、account 表示当前遍历过程中的i、account
	for i, account := range accounts {
		if s.isSessionCooled(account.ID) || s.cooldown.IsRiskHeld(account.ID, account.Value) {
			s.logger.Debug("login_renew session 冷却或风控暂停中，跳过", "account", account.ID)
			continue
		}
		if s.loginRenewOne(ctx, batchID, account) {

			s.logger.Warn("login_renew 触发平台风控验证，已停止本批次其余账号", "account", account.ID)
			return
		}
		if i < len(accounts)-1 {
			_ = sleepCtx(ctx, accountRequestInterval)
		}
	}
}

// loginRenewOne 检查单个账号的登录态并写回响应 Cookie；返回平台是否要求风控验证，为真时调用方必须停止本批次。
func (s *Scheduler) loginRenewOne(ctx context.Context, batchID string, account db.RenewalRuntimeAccount) (riskRequired bool) {
	// credentialUnlock 用于本次流程后续判断的credentialUnlock
	credentialUnlock := s.store.LockAccountCredentials(account.ID)
	// credentialLocked 标识当前调用是否持有账号凭证锁。
	credentialLocked := true
	// credentialUpdated 用于本次流程后续判断的credentialUpdated
	credentialUpdated := false
	// loginHealthy 表示平台确认登录态有效；只有此时凭证更新才能唤醒因登录失效暂停的自动化。
	loginHealthy := false
	// sessionExpired 用于本次流程后续判断的会话Expired
	sessionExpired := false
	defer func() {
		if credentialLocked {
			credentialUnlock()
		}
		if sessionExpired {
			s.logger.Warn("loginuser.get 检测到 Session 过期，开始即时续期", "account", account.ID)
			if s.refresher != nil && s.refresher.OnPasswordLoginRefresh(ctx, account.ID) {
				s.wakeCredentialBlockedAutomation(ctx, account.ID)
				s.restartAfterCredentialUpdate(ctx, account.ID, account.Enabled, "Session 即时续期")
			}
			return
		}
		if credentialUpdated && loginHealthy {
			s.wakeCredentialBlockedAutomation(ctx, account.ID)
			// Token Cookie 已持久化，后续 MTOP 请求读取新值；重启会额外触发启动 Session 续期。
		}
	}()
	// started 用于本次流程后续判断的started
	started := time.Now()
	// latest、err 用于本次流程后续判断的latest、err
	latest, err := s.reloadRenewalAccount(ctx, account)
	if err != nil {
		s.addLoginLog(ctx, batchID, account.ID, "failed", "重读账号凭证失败: "+err.Error(), nil, time.Since(started))
		return riskRequired
	}
	account = latest
	if !account.Enabled {
		return riskRequired
	}
	// runCtx、cancel 用于本次流程后续判断的运行Ctx、cancel
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// mtopCtx 用于本次流程后续判断的mtopCtx
	var mtopCtx context.Context
	// 声明出站账号作用域，使该请求按账号绑定的代理出站。
	runCtx = mtop.WithAccountScope(runCtx, account.ID)
	// cookieSession 用于本次流程后续判断的登录凭证会话
	var cookieSession *mtop.CookieSession
	if // snapshot、ok 用于本次流程后续判断的snapshot、ok
	snapshot, ok := cookierefresh.SnapshotFromMetadataOK(account.MetadataJSON); ok {
		mtopCtx, cookieSession = mtop.WithCookieSnapshot(runCtx, snapshot)
	} else {
		mtopCtx, cookieSession = mtop.WithFlatCookieSession(runCtx, account.Value)
	}
	// riskBaseline 是风控结论对应的凭证；检查期间重新登录时仍以旧凭证登记，不把新登录当成被阻断的凭证。
	riskBaseline := account.Value
	defer func() {
		if riskRequired {
			s.cooldown.MarkRisk(account.ID, riskBaseline)
		}
	}()
	// 登录态检查只使用当前快照；慢速 loginuser.get 不得持有共享凭证锁。
	credentialUnlock()
	credentialLocked = false
	// res、callErr 用于本次流程后续判断的res、callErr
	res, callErr := s.mtop.CheckLoginStatusContext(mtopCtx, account.Value)
	riskRequired = mtop.IsRiskVerificationErr(callErr) || res != nil && res.Status == mtop.LoginStatusRiskRequired
	// credentialUnlock 保存外部检查完成后重新进入提交临界区的释放函数。
	credentialUnlock = s.store.LockAccountCredentials(account.ID)
	credentialLocked = true
	// latestAfterCheck 和 reloadErr 保存外部检查完成后的最新账号快照及重读错误。
	latestAfterCheck, reloadErr := s.reloadRenewalAccount(ctx, account)
	if reloadErr != nil {
		s.addLoginLog(ctx, batchID, account.ID, "failed", "外部登录态检查后重读账号凭证失败: "+reloadErr.Error(), nil, time.Since(started))
		s.logger.Warn("login_renew 检查完成后重读账号凭证失败", "account", account.ID, "err", reloadErr)
		return riskRequired
	}
	if !latestAfterCheck.Enabled {
		s.addLoginLog(ctx, batchID, account.ID, "skipped", "账号在登录态检查期间已停用", nil, time.Since(started))
		return riskRequired
	}
	// credentialSnapshotChanged 表示登录态检查期间已有其他流程写入 Cookie 或 metadata。
	credentialSnapshotChanged := latestAfterCheck.Value != account.Value || latestAfterCheck.MetadataJSON != account.MetadataJSON
	account = latestAfterCheck

	// 对齐浏览器在响应头到达时立即应用 Set-Cookie 的时序。权威 session
	// 因此必须在处理请求或解析错误之前持久化，否则下次请求会
	// 从数据库回滚到旧 Jar。
	// updated 用于本次流程后续判断的updated
	updated := []string(nil)
	// value、snapshot、changed 用于本次流程后续判断的value、snapshot、changed
	value, snapshot, changed := cookieSession.State()
	// 完整 Jar 即使本轮没有变化也已经权威接管请求；不能因扁平 Cookie
	// 的顺序或尾分号不同回退写入并清掉快照。
	// sessionHandled 用于本次流程后续判断的会话Handled
	sessionHandled := snapshot != nil
	if credentialSnapshotChanged {
		// 外部响应基于旧快照，本切片暂不具备可安全重放的 loginuser.get Cookie 集合，因此丢弃旧响应状态。
		value, snapshot, changed = account.Value, nil, false
		sessionHandled = false
		if res != nil {
			res.UpdatedCookies = account.Value
		}
	}
	if changed {
		updated = cookierefresh.ChangedCookieNames(account.Value, value)
		// metadata 用于本次流程后续判断的metadata
		metadata := cookierefresh.MetadataWithoutSnapshot(account.MetadataJSON)
		if snapshot != nil {
			metadata = cookierefresh.MetadataWithSnapshot(account.MetadataJSON, snapshot)
		}
		if // persistErr 用于本次流程后续判断的persistErr
		persistErr := s.store.Cookies.UpdateRenewalCookie(ctx, account.ID, value, metadata, time.Now().Unix()); persistErr != nil {
			if callErr != nil {
				persistErr = errors.Join(callErr, fmt.Errorf("保存 loginuser.get 响应 Cookie Jar: %w", persistErr))
			}
			s.addLoginLog(ctx, batchID, account.ID, "failed", persistErr.Error(), updated, time.Since(started))
			s.logger.Warn("login_renew 保存响应 Cookie Jar 失败", "account", account.ID, "err", persistErr)
			return riskRequired
		}
		credentialUpdated, riskBaseline = true, value
	}
	if credentialSnapshotChanged && (callErr != nil || res == nil || res.Status != mtop.LoginStatusSuccess && res.Status != mtop.LoginStatusTokenRefreshed) {
		// 失败结论只针对检查开始时的旧凭证，检查期间已有新凭证写入，不能据此把账号判为失效或触发续期。
		s.addLoginLog(ctx, batchID, account.ID, "skipped", "登录态检查期间凭证已更新，忽略旧凭证的检查结果", nil, time.Since(started))
		return riskRequired
	}
	if callErr != nil {
		// 仅刷新 Token 时收到的明确 Session 错误可以升级为账号续期。
		sessionExpired = mtop.IsSessionExpiredErr(callErr)
		if sessionExpired {
			s.markSessionExpired(account.ID)
		}
		s.addLoginLog(ctx, batchID, account.ID, "failed", callErr.Error(), updated, time.Since(started))
		s.logger.Warn("login_renew 失败", "account", account.ID, "err", callErr)
		return riskRequired
	}
	if res == nil {
		s.addLoginLog(ctx, batchID, account.ID, "failed", "loginuser.get 未返回结果", nil, time.Since(started))
		return riskRequired
	}
	if !sessionHandled {
		updated = cookierefresh.ChangedCookieNames(account.Value, res.UpdatedCookies)
		if res.UpdatedCookies != "" && res.UpdatedCookies != account.Value {
			// 注入 mock 或没有权威快照的历史账号仍走扁平
			// Cookie 兼容路径。扁平值无法证明旧 snapshot 的
			// Domain/Path/expiry 仍有效，因此必须清除旧快照。
			// metadata 用于本次流程后续判断的metadata
			metadata := cookierefresh.MetadataWithoutSnapshot(account.MetadataJSON)
			if // err 用于本次流程后续判断的err
			err := s.store.Cookies.UpdateRenewalCookie(ctx, account.ID, res.UpdatedCookies, metadata, time.Now().Unix()); err != nil {
				s.addLoginLog(ctx, batchID, account.ID, "failed", "保存 Cookie 失败: "+err.Error(), updated, time.Since(started))
				return riskRequired
			}
			credentialUpdated = true
		}
	}
	loginHealthy = res.Status == mtop.LoginStatusSuccess || res.Status == mtop.LoginStatusTokenRefreshed
	s.addLoginLog(ctx, batchID, account.ID, res.Status, res.Message, updated, time.Since(started))
	if res.Status == mtop.LoginStatusSessionExpired {
		s.markSessionExpired(account.ID)
		sessionExpired = true
	}
	return riskRequired
}

// executeAPICookieRenew 封装executeAPI登录凭证Renew业务协调。
func (s *Scheduler) executeAPICookieRenew(ctx context.Context) {
	s.cleanupExpiredLogs(ctx)
	// batchID 用于本次流程后续判断的批次ID
	batchID := newBatchID()
	// accounts、err 用于本次流程后续判断的accounts、err
	accounts, err := s.store.Cookies.ActiveRenewalRuntimeAccounts(ctx)
	if err != nil {
		s.logger.Warn("api_cookie_renew 加载账号失败", "err", err)
		return
	}
	// i、account 表示当前遍历过程中的i、account
	for i, account := range accounts {
		s.apiCookieRenewOne(ctx, batchID, account)
		if i < len(accounts)-1 {
			_ = sleepCtx(ctx, accountRequestInterval)
		}
	}
}

// apiCookieRenewOne 封装api登录凭证RenewOne业务协调。
func (s *Scheduler) apiCookieRenewOne(ctx context.Context, batchID string, account db.RenewalRuntimeAccount) {
	// credentialUnlock 用于本次流程后续判断的credentialUnlock
	credentialUnlock := s.store.LockAccountCredentials(account.ID)
	// credentialLocked 用于本次流程后续判断的credentialLocked
	credentialLocked := true
	// credentialChanged 用于本次流程后续判断的credentialChanged
	credentialChanged := false
	// credentialPersisted 用于本次流程后续判断的credentialPersisted
	credentialPersisted := false
	// renewalSucceeded 仅在官方 Promise 正常兑现后置真；部分 Cookie 更新不能触发恢复动作。
	renewalSucceeded := false
	defer func() {
		if credentialLocked {
			credentialUnlock()
		}
		if credentialPersisted && renewalSucceeded {
			s.wakeCredentialBlockedAutomation(ctx, account.ID)
		}
	}()
	// started 用于本次流程后续判断的started
	started := time.Now()
	// latest、err 用于本次流程后续判断的latest、err
	latest, err := s.reloadRenewalAccount(ctx, account)
	if err != nil {
		s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: account.ID, Status: "failed", ErrorMessage: "重读账号凭证失败: " + err.Error(), RenewMethod: "auto_login_plugin"})
		s.logger.Warn("接口续期任务失败", "account", account.ID, "err", "重读账号凭证失败: "+err.Error())
		return
	}
	account = latest
	if !account.Enabled {
		return
	}
	// initialCookieValue、initialCookieMetadata 保存外部续期请求真正使用的凭证快照，供迟到响应冲突检查复用。
	initialCookieValue, initialCookieMetadata := account.Value, account.MetadataJSON
	// 续期请求只使用当前快照；慢速外部 API 调用不得持有共享凭证锁。
	credentialUnlock()
	credentialLocked = false
	// res、callErr 用于本次流程后续判断的res、callErr
	res, callErr := s.renewAPI(mtop.WithAccountScope(ctx, account.ID), account.Value, cookierefresh.SnapshotFromMetadata(account.MetadataJSON))
	// credentialUnlock 保存外部请求完成后重新进入提交临界区的释放函数。
	credentialUnlock = s.store.LockAccountCredentials(account.ID)
	credentialLocked = true
	// latestAfterCall 和 reloadErr 保存外部调用完成后的最新账号快照及重读错误。
	latestAfterCall, reloadErr := s.reloadRenewalAccount(ctx, account)
	if reloadErr != nil {
		s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: account.ID, Status: "failed", ErrorMessage: "外部续期后重读账号凭证失败: " + reloadErr.Error(), RenewMethod: "auto_login_plugin", DurationMS: time.Since(started).Milliseconds()})
		s.logger.Warn("接口续期完成后重读账号凭证失败", "account", account.ID, "err", reloadErr)
		return
	}
	if !latestAfterCall.Enabled {
		s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: account.ID, Status: "skipped", ErrorMessage: "账号在接口续期期间已停用", RenewMethod: "auto_login_plugin", DurationMS: time.Since(started).Milliseconds()})
		return
	}
	// credentialSnapshotChanged 表示外部请求期间已有其他流程写入 Cookie 或 metadata。
	credentialSnapshotChanged := latestAfterCall.Value != account.Value || latestAfterCall.MetadataJSON != account.MetadataJSON
	// responseMetadataOverride 保存基于最新账号快照重放后的 metadata。
	responseMetadataOverride := ""
	// responseMetadataOverridden 表示续期响应已完成最新快照重放。
	responseMetadataOverridden := false
	account = latestAfterCall
	if s.rejectConflictingAPIRenewal(ctx, batchID, account, initialCookieValue, initialCookieMetadata, res, credentialSnapshotChanged, started) {
		return
	}
	if res != nil && credentialSnapshotChanged {
		if len(res.SetCookies) > 0 {
			// rebasedCookies、rebasedMetadata 保存基于最新账号快照重放响应 Cookie 的结果。
			rebasedCookies, rebasedMetadata, _ := apirenew.RebaseResponseCookies(account.Value, account.MetadataJSON, res)
			res.NewCookies = rebasedCookies
			res.CookieSnapshot = nil
			res.CookieSnapshotComplete = false
			responseMetadataOverride = rebasedMetadata
			responseMetadataOverridden = true
		} else {
			// 没有可重放的 Set-Cookie 时，拒绝把旧请求计算出的完整状态写回。
			res.NewCookies = account.Value
			res.CookieSnapshot = nil
			res.CookieSnapshotComplete = false
		}
	}
	if res == nil {
		// message 用于本次流程后续判断的消息
		message := "接口续期未返回结果"
		if callErr != nil {
			message = callErr.Error()
		}
		s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: account.ID, Status: "failed", ErrorMessage: message, RenewMethod: "auto_login_plugin", DurationMS: time.Since(started).Milliseconds()})
		s.logger.Warn("接口续期任务失败", "account", account.ID, "err", message)
		return
	}
	if res.HasPending() {
		s.watchPendingAPIRenew(ctx, batchID, account.ID, res, initialCookieValue, initialCookieMetadata)
	}
	// stepDetails 是不含敏感内容的步骤摘要，写入续期日志。
	stepDetails := renewStepDetails(res)
	// updated 用于本次流程后续判断的updated
	updated := cookierefresh.ChangedCookieNames(account.Value, res.NewCookies)
	if res.CookieSnapshotComplete || len(res.SetCookies) > 0 || res.NewCookies != account.Value {
		// metadata 用于本次流程后续判断的metadata
		metadata := cookierefresh.MetadataWithoutSnapshot(account.MetadataJSON)
		if res.CookieSnapshotComplete {
			metadata = cookierefresh.MetadataWithSnapshot(account.MetadataJSON, res.CookieSnapshot)
		}
		if responseMetadataOverridden {
			metadata = responseMetadataOverride
		}
		// 扁平 Cookie 的排序和尾分号不是凭证变化；只有字段值变化才需要
		// 写回和重启。完整 Jar 则还要比较 Domain/Path/Expires 等 metadata。
		credentialChanged = len(updated) > 0 || metadata != account.MetadataJSON
		if credentialChanged && !s.saveRenewedCookies(ctx, account.ID, res.NewCookies, metadata) {
			s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: account.ID, Status: "failed", ErrorMessage: "保存 Cookie 失败", UpdatedCookieNames: updated, StepDetails: strings.Join(stepDetails, " | "), RenewMethod: res.RenewMethod, DurationMS: time.Since(started).Milliseconds(), RequestCount: res.RequestCount})
			s.logger.Warn("接口续期任务失败", "account", account.ID, "method", res.RenewMethod, "err", "保存 Cookie 失败")
			return
		}
		credentialPersisted = credentialChanged
	}
	if callErr != nil {
		s.addAPILog(ctx, db.RenewalLog{
			BatchID: batchID, CookieID: account.ID, Status: "failed", ErrorMessage: callErr.Error(),
			UpdatedCookieNames: updated, StepDetails: strings.Join(stepDetails, " | "), RenewMethod: res.RenewMethod,
			DurationMS: time.Since(started).Milliseconds(), RequestCount: res.RequestCount,
		})
		s.logger.Warn("接口续期任务失败，已保存响应头 Cookie", "account", account.ID, "method", res.RenewMethod, "updated", strings.Join(updated, ","), "err", callErr)
		return
	}
	renewalSucceeded = res.Success
	// 保持 v1.0.10 的重启边界：无凭证变化不重启，避免再次执行启动续期。
	if res.Success && account.Enabled && credentialChanged {
		s.logger.Info("接口续期任务成功", "account", account.ID, "method", res.RenewMethod, "updated", strings.Join(updated, ","), "message", res.Message)
		credentialUnlock()
		credentialLocked = false
		if // restarter、ok 用于本次流程后续判断的restarter、ok
		restarter, ok := s.starter.(accountRestarter); ok {
			s.logger.Info("接口续期成功，正在重启账号以应用最新登录凭证", "account", account.ID)
			if // err 用于本次流程后续判断的err
			err := restarter.Restart(ctx, account.ID); err != nil {
				s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: account.ID, Status: "failed", ErrorMessage: "重建消息连接失败: " + err.Error(), UpdatedCookieNames: updated, StepDetails: strings.Join(stepDetails, " | "), RenewMethod: res.RenewMethod, DurationMS: time.Since(started).Milliseconds(), RequestCount: res.RequestCount})
				s.logger.Warn("接口续期成功，但重启账号失败", "account", account.ID, "err", err)
				return
			}
			s.logger.Info("接口续期后的账号重启已完成", "account", account.ID)
		}
	}
	// status 是本次续期记录的终态：pending/skipped/cookie_updated/success/failed。
	status := renewLogStatus(res, len(updated) > 0)
	s.addAPILog(ctx, db.RenewalLog{
		BatchID:            batchID,
		CookieID:           account.ID,
		Status:             status,
		Message:            res.Message,
		UpdatedCookieNames: updated,
		ResponseContent:    res.ResponseText,
		StepDetails:        strings.Join(stepDetails, " | "),
		RenewMethod:        res.RenewMethod,
		DurationMS:         time.Since(started).Milliseconds(),
		RequestCount:       res.RequestCount,
	})
	// Cookie 与日志都已落地后再登记并通知，保证用户收到通知时管理页已能看到最新状态。
	s.noteVerificationRequired(account.ID, res)
	if res.HasPending() {
		s.logger.Info("接口续期任务等待底层响应", "account", account.ID, "method", res.RenewMethod, "message", res.Message)
	} else if res.Skipped {
		s.logger.Info("接口续期任务已跳过", "account", account.ID, "reason", res.SkipReason, "message", res.Message)
	} else if !res.Success {
		s.logger.Warn("接口续期任务未成功", "account", account.ID, "method", res.RenewMethod, "message", res.Message)
	}
}

// rejectConflictingAPIRenewal 检测外部续期期间的并发凭证变化；冲突时只记录失败并拒绝旧响应写回。
func (s *Scheduler) rejectConflictingAPIRenewal(ctx context.Context, batchID string, account db.RenewalRuntimeAccount, initialCookieValue, initialCookieMetadata string, result *apirenew.Result, snapshotChanged bool, started time.Time) bool {
	if result == nil || !snapshotChanged || !apirenew.ResponseCookiesConflict(initialCookieValue, initialCookieMetadata, account.Value, account.MetadataJSON, result) {
		return false
	}
	// message 表示不含凭证内容的并发冲突原因。
	message := "并发凭证更新，已拒绝旧续期响应"
	s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: account.ID, Status: "failed", ErrorMessage: message, RenewMethod: "auto_login_plugin", DurationMS: time.Since(started).Milliseconds(), RequestCount: result.RequestCount})
	s.logger.Warn("接口续期并发凭证冲突，已拒绝旧响应", "account", account.ID)
	return true
}

// restartAfterCredentialUpdate 封装restartAfterCredentialUpdate业务协调。
func (s *Scheduler) restartAfterCredentialUpdate(ctx context.Context, accountID string, enabled bool, source string) {
	if !enabled || ctx.Err() != nil {
		return
	}
	// restarter、ok 用于本次流程后续判断的restarter、ok
	restarter, ok := s.starter.(accountRestarter)
	if !ok {
		return
	}
	s.logger.Info("认证 Cookie 已更新，正在重启账号以刷新 WS Token", "account", accountID, "source", source)
	if // err 用于本次流程后续判断的err
	err := restarter.Restart(ctx, accountID); err != nil {
		s.logger.Warn("认证 Cookie 已更新，但重启账号刷新 WS Token 失败", "account", accountID, "source", source, "err", err)
	}
}

// renewAPI 封装renewAPI业务协调。
func (s *Scheduler) renewAPI(ctx context.Context, cookieStr string, snapshot []cookierefresh.BrowserCookie) (*apirenew.Result, error) {
	// runCtx、cancel 用于本次流程后续判断的运行Ctx、cancel
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return s.api.RenewAPIFirst(runCtx, cookieStr, snapshot)
}

// watchPendingAPIRenew 封装watchPendingAPIRenew业务协调。
func (s *Scheduler) watchPendingAPIRenew(ctx context.Context, batchID, cookieID string, result *apirenew.Result, initialCookieValue, initialCookieMetadata string) {
	if result == nil || !result.HasPending() || s.store == nil || s.store.Cookies == nil {
		return
	}
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		// waitCtx、waitCancel 用于本次流程后续判断的waitCtx、wait取消
		waitCtx, waitCancel := context.WithTimeout(ctx, 35*time.Second)
		// late、waitErr 用于本次流程后续判断的late、waitErr
		late, waitErr := result.AwaitPending(waitCtx)
		waitCancel()
		if late == nil {
			if waitErr != nil {
				s.logger.Warn("等待定时静默续期底层响应失败", "account", cookieID, "err", waitErr)
				s.addAPILog(ctx, db.RenewalLog{BatchID: batchID, CookieID: cookieID, Status: "failed", ErrorMessage: waitErr.Error(), RenewMethod: "auto_login_plugin"})
			}
			return
		}
		// opCtx、opCancel 用于本次流程后续判断的opCtx、op取消
		opCtx, opCancel := context.WithTimeout(ctx, 30*time.Second)
		defer opCancel()
		// finalErr 用于本次流程后续判断的finalErr
		var finalErr error
		// changed 用于本次流程后续判断的changed
		changed := func() bool {
			// unlock 用于本次流程后续判断的unlock
			unlock := s.store.LockAccountCredentials(cookieID)
			defer unlock()
			detail, getErr := s.store.Cookies.GetCookiePlatformRuntimeData(opCtx, cookieID) // detail 只包含迟到 Cookie 合并所需的 Cookie 与 metadata。
			if getErr != nil {
				// 窄查询已统一把账号不存在转换为 ErrNotFound。
				// 这里继续在凭证锁内终止本次迟到响应合并。
				// 记录错误并保留原有异步任务终态语义。
				s.logger.Warn("保存定时静默续期迟到 Cookie 前读取账号失败", "account", cookieID, "err", getErr)
				finalErr = getErr
				return false
			}
			if apirenew.ResponseCookiesConflict(initialCookieValue, initialCookieMetadata, detail.Value, detail.MetadataJSON, late) {
				finalErr = errors.New("并发凭证更新，已拒绝迟到续期响应")
				s.logger.Warn("保存定时静默续期迟到 Cookie 时检测到并发凭证冲突", "account", cookieID)
				return false
			}
			// newCookies、metadata、changed 用于本次流程后续判断的newCookies、metadata、changed
			newCookies, metadata, changed := apirenew.RebaseResponseCookies(detail.Value, detail.MetadataJSON, late)
			if !changed {
				return false
			}
			if // saveErr 用于本次流程后续判断的saveErr
			saveErr := s.store.Cookies.UpdateRenewalCookie(opCtx, cookieID, newCookies, metadata, time.Now().Unix()); saveErr != nil {
				s.logger.Warn("保存定时静默续期迟到 Cookie 失败", "account", cookieID, "err", saveErr)
				finalErr = saveErr
				return false
			}
			if s.store.Tokens != nil {
				_ = s.store.Tokens.Clear(opCtx, cookieID)
			}
			return true
		}()
		if changed {
			s.logger.Info("已异步接收定时静默续期迟到 Cookie", "account", cookieID)
			// Promise 已超时，Cookie Jar 更新不等于 reload；不得重启健康 WS
			// 或据此宣布登录恢复。后续请求从持久化 Jar 获取最新凭证。
		}
		if waitErr != nil {
			s.logger.Warn("定时静默续期底层响应失败，已保存响应 Cookie", "account", cookieID, "err", waitErr)
			finalErr = errors.Join(finalErr, waitErr)
		}
		// status 用于本次流程后续判断的状态
		status := "failed"
		// errorMessage 用于本次流程后续判断的错误消息
		errorMessage := ""
		if finalErr != nil {
			errorMessage = finalErr.Error()
		} else if late.Success {
			if changed {
				status = "cookie_updated"
			} else {
				status = "success"
			}
		} else {
			errorMessage = late.Message
		}
		// stepDetails 仅在迟到响应要求人工安全验证时写入标记，其余保持原有空值。
		stepDetails := ""
		if late.VerificationRequired {
			stepDetails = "verification_required=true"
		}
		s.addAPILog(opCtx, db.RenewalLog{
			BatchID: batchID, CookieID: cookieID, Status: status, Message: late.Message,
			ErrorMessage: errorMessage, UpdatedCookieNames: late.UpdatedCookieNames,
			ResponseContent: late.ResponseText, RenewMethod: late.RenewMethod,
			RequestCount: late.RequestCount, StepDetails: stepDetails,
		})
		s.noteVerificationRequired(cookieID, late)
	}()
}

// wakeCredentialBlockedAutomation 封装wakeCredentialBlocked自动化业务协调。
func (s *Scheduler) wakeCredentialBlockedAutomation(ctx context.Context, cookieID string) {
	if s == nil || s.store == nil || s.store.Automation == nil {
		return
	}
	if // err 用于本次流程后续判断的err
	err := s.store.Automation.WakeCredentialBlocked(ctx, cookieID); err != nil {
		s.logger.Warn("Cookie 更新后唤醒自动化任务失败", "account", cookieID, "err", err)
		return
	}
	s.logger.Info("Cookie 更新后已唤醒待恢复自动化任务", "account", cookieID)
}

// apiRenewEnabled 封装apiRenew启用状态业务协调。
