package automation

import (
	"context"
	"time"

	"xianyu-go/internal/db"
)

// AccountTaskRepository 定义账号任务协调器需要的最小账号与任务持久化能力。
type AccountTaskRepository interface {
	// IsPaused 返回账号暂停状态及结束时间。
	IsPaused(ctx context.Context, cookieID string) (bool, int64, error)
	// Status 返回账号是否启用。
	Status(ctx context.Context, cookieID string) (bool, error)
	// GetCookieRuntimeData 返回账号运行所需的 Cookie 与 metadata。
	GetCookieRuntimeData(ctx context.Context, cookieID string) (db.CookieRuntimeData, error)
	// GetValue 返回账号当前 Cookie 明文。
	GetValue(ctx context.Context, cookieID string) (string, error)
	// UpdateValueExisting 更新已存在账号的 Cookie。
	UpdateValueExisting(ctx context.Context, cookieID, cookieValue string) error
	// Get 返回指定账号的任务设置。
	Get(ctx context.Context, cookieID string) (db.AccountTaskSettings, error)
	// Enabled 返回启用中的账号任务设置。
	Enabled(ctx context.Context) ([]db.AccountTaskSettings, error)
	// DueAutoRateOrderIDs 返回由本地买家确认收货事件确认、可消费的订单号。
	DueAutoRateOrderIDs(ctx context.Context, cookieID string, limit int) ([]string, error)
	// DueAutoFlowerOrderIDs 返回本地买家确认收货事件确认、在求花窗口内且可消费的订单号；now 是窗口计算的当前时间。
	DueAutoFlowerOrderIDs(ctx context.Context, cookieID string, limit int, now time.Time) ([]string, error)
	// OrderBuyerReviewed 返回本地订单是否已记录买家评价时间，仅用于诊断日志。
	OrderBuyerReviewed(ctx context.Context, orderID string) (bool, error)
	// ClaimRun 抢占可重复执行的任务运行记录。
	ClaimRun(ctx context.Context, run db.AccountTaskRun, now int64) (bool, error)
	// ClaimRunImmediately 抢占人工立即执行的任务运行记录。
	ClaimRunImmediately(ctx context.Context, run db.AccountTaskRun, now int64) (bool, error)
	// FinishRun 写入任务运行结果。
	FinishRun(ctx context.Context, runKey, status string, success, failed int, message string, nextRetryAt int64) error
	// RunProgress 返回运行状态与已完成目标，供重领后跳过。
	RunProgress(ctx context.Context, runKey string) (db.AccountTaskProgress, error)
	// SaveRunProgress 保存执行中运行的目标总数、失败数与已完成目标。
	SaveRunProgress(ctx context.Context, runKey string, total, failed int, completed []string) error
	// InterruptRun 把被服务停止中断的运行记为可立即重领，不消耗执行次数。
	InterruptRun(ctx context.Context, runKey string, success, failed int, message string) error
	// RecoverOrphanedRuns 把 startedBefore 之前开始、因上次进程异常退出遗留的执行中运行改为可重领，返回处理条数。
	RecoverOrphanedRuns(ctx context.Context, taskType, message string, startedBefore int64) (int64, error)
	// ResumableRunAccounts 返回指定业务日期内等待自动续跑且已到重试时间的账号标识。
	ResumableRunAccounts(ctx context.Context, taskType, runDate string, now int64) ([]string, error)
	// MarkRateScan 记录自动评价扫描时间。
	MarkRateScan(ctx context.Context, cookieID string, at int64) error
	// MarkPolished 记录商品擦亮日期和时间。
	MarkPolished(ctx context.Context, cookieID, date string, at int64) error
}

// accountTaskCredentialLocker 表示账号任务写回凭证时可使用的短临界区锁。
// 锁只保护本地读取与持久化，不得覆盖外部平台调用。
type accountTaskCredentialLocker interface {
	LockAccountCredentials(accountID string) func()
}

// storeAccountTaskRepository 将完整 Store 适配为账号任务窄 repository。
type storeAccountTaskRepository struct {
	// store 保存数据库聚合入口，仅在适配器内部使用。
	store *db.Store
}

// LockAccountCredentials 委托账号凭证临界区锁，供任务合并最新 Cookie 快照时避免覆盖并发续期。
func (r storeAccountTaskRepository) LockAccountCredentials(accountID string) func() {
	if r.store == nil {
		return func() {}
	}
	return r.store.LockAccountCredentials(accountID)
}

// storeAccountTaskRepositoryCompileCheck 确保 Store 适配器完整实现账号任务窄接口。
var _ AccountTaskRepository = storeAccountTaskRepository{}

// IsPaused 委托账号暂停状态查询。
func (r storeAccountTaskRepository) IsPaused(ctx context.Context, cookieID string) (bool, int64, error) {
	return r.store.Cookies.IsPaused(ctx, cookieID)
}

// Status 委托账号启用状态查询。
func (r storeAccountTaskRepository) Status(ctx context.Context, cookieID string) (bool, error) {
	return r.store.Cookies.Status(ctx, cookieID)
}

// GetCookieRuntimeData 委托账号运行凭证查询。
func (r storeAccountTaskRepository) GetCookieRuntimeData(ctx context.Context, cookieID string) (db.CookieRuntimeData, error) {
	return r.store.Cookies.GetCookieRuntimeData(ctx, cookieID)
}

// GetValue 委托账号 Cookie 查询。
func (r storeAccountTaskRepository) GetValue(ctx context.Context, cookieID string) (string, error) {
	return r.store.Cookies.GetValue(ctx, cookieID)
}

// UpdateValueExisting 委托账号 Cookie 更新。
func (r storeAccountTaskRepository) UpdateValueExisting(ctx context.Context, cookieID, cookieValue string) error {
	return r.store.Cookies.UpdateValueExisting(ctx, cookieID, cookieValue)
}

// UpdateRenewalCookie 委托保存带完整 metadata 的账号 Cookie。
func (r storeAccountTaskRepository) UpdateRenewalCookie(ctx context.Context, cookieID, cookieValue, metadataJSON string, lastRefreshAt int64) error {
	return r.store.Cookies.UpdateRenewalCookie(ctx, cookieID, cookieValue, metadataJSON, lastRefreshAt)
}

// Get 委托账号任务设置查询。
func (r storeAccountTaskRepository) Get(ctx context.Context, cookieID string) (db.AccountTaskSettings, error) {
	return r.store.AccountTasks.Get(ctx, cookieID)
}

// Enabled 委托启用任务设置查询。
func (r storeAccountTaskRepository) Enabled(ctx context.Context) ([]db.AccountTaskSettings, error) {
	return r.store.AccountTasks.Enabled(ctx)
}

// DueAutoRateOrderIDs 委托读取本地买家确认收货事件确认的自动评价候选订单。
func (r storeAccountTaskRepository) DueAutoRateOrderIDs(ctx context.Context, cookieID string, limit int) ([]string, error) {
	return r.store.AccountTasks.DueAutoRateOrderIDs(ctx, cookieID, limit)
}

// DueAutoFlowerOrderIDs 委托读取本地近期确认收货、可自动求小红花的候选订单。
func (r storeAccountTaskRepository) DueAutoFlowerOrderIDs(ctx context.Context, cookieID string, limit int, now time.Time) ([]string, error) {
	return r.store.AccountTasks.DueAutoFlowerOrderIDs(ctx, cookieID, limit, now)
}

// OrderBuyerReviewed 读取本地订单的买家评价时间是否已写入。
func (r storeAccountTaskRepository) OrderBuyerReviewed(ctx context.Context, orderID string) (bool, error) {
	// order、err 是本地订单事实及读取错误。
	order, err := r.store.Orders.Get(ctx, orderID)
	if err != nil {
		return false, err
	}
	return order.BuyerReviewedAt != "", nil
}

// ClaimRun 委托任务运行抢占。
func (r storeAccountTaskRepository) ClaimRun(ctx context.Context, run db.AccountTaskRun, now int64) (bool, error) {
	return r.store.AccountTasks.ClaimRun(ctx, run, now)
}

// ClaimRunImmediately 委托人工任务运行抢占。
func (r storeAccountTaskRepository) ClaimRunImmediately(ctx context.Context, run db.AccountTaskRun, now int64) (bool, error) {
	return r.store.AccountTasks.ClaimRunImmediately(ctx, run, now)
}

// FinishRun 委托任务运行结果写入。
func (r storeAccountTaskRepository) FinishRun(ctx context.Context, runKey, status string, success, failed int, message string, nextRetryAt int64) error {
	return r.store.AccountTasks.FinishRun(ctx, runKey, status, success, failed, message, nextRetryAt)
}

// RunProgress 委托读取任务续跑进度。
func (r storeAccountTaskRepository) RunProgress(ctx context.Context, runKey string) (db.AccountTaskProgress, error) {
	return r.store.AccountTasks.RunProgress(ctx, runKey)
}

// SaveRunProgress 委托保存任务执行进度。
func (r storeAccountTaskRepository) SaveRunProgress(ctx context.Context, runKey string, total, failed int, completed []string) error {
	return r.store.AccountTasks.SaveRunProgress(ctx, runKey, total, failed, completed)
}

// InterruptRun 委托写入任务中断状态。
func (r storeAccountTaskRepository) InterruptRun(ctx context.Context, runKey string, success, failed int, message string) error {
	return r.store.AccountTasks.InterruptRun(ctx, runKey, success, failed, message)
}

// RecoverOrphanedRuns 委托恢复异常退出遗留的运行。
func (r storeAccountTaskRepository) RecoverOrphanedRuns(ctx context.Context, taskType, message string, startedBefore int64) (int64, error) {
	return r.store.AccountTasks.RecoverOrphanedRuns(ctx, taskType, message, startedBefore)
}

// ResumableRunAccounts 委托查询等待自动续跑的账号。
func (r storeAccountTaskRepository) ResumableRunAccounts(ctx context.Context, taskType, runDate string, now int64) ([]string, error) {
	return r.store.AccountTasks.ResumableRunAccounts(ctx, taskType, runDate, now)
}

// MarkRateScan 委托自动评价扫描时间写入。
func (r storeAccountTaskRepository) MarkRateScan(ctx context.Context, cookieID string, at int64) error {
	return r.store.AccountTasks.MarkRateScan(ctx, cookieID, at)
}

// MarkPolished 委托商品擦亮时间写入。
func (r storeAccountTaskRepository) MarkPolished(ctx context.Context, cookieID, date string, at int64) error {
	return r.store.AccountTasks.MarkPolished(ctx, cookieID, date, at)
}

// newStoreAccountTaskRepository 从完整 Store 构造账号任务窄 repository。
func newStoreAccountTaskRepository(store *db.Store) AccountTaskRepository {
	if store == nil || store.Cookies == nil || store.AccountTasks == nil {
		return nil
	}
	return storeAccountTaskRepository{store: store}
}
