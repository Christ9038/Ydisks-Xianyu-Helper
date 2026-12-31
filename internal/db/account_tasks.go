package db

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

// accountTaskMaxRetries 是账号自动任务在首次执行失败后允许继续尝试的最大次数。
const accountTaskMaxRetries = 5

// accountTaskMaxAttempts 是包含首次执行在内的账号自动任务最大执行次数。
const accountTaskMaxAttempts = accountTaskMaxRetries + 1

// ErrAccountTaskRetryLimit 表示账号任务已经达到自动与人工共用的重试上限。
var ErrAccountTaskRetryLimit = errors.New("账号任务已达到最大重试次数")

// AccountTaskSettings 用于本次流程后续判断的账号任务设置
type AccountTaskSettings struct {
	CookieID          string `json:"account_id"`
	AutoRateEnabled   bool   `json:"auto_rate_enabled"`
	RateContent       string `json:"rate_content"`
	AutoPolishEnabled bool   `json:"auto_polish_enabled"`
	PolishTime        string `json:"polish_time"`
	// AutoFlowerEnabled 表示买家确认收货后是否自动向买家索要小红花（每单一次）。
	AutoFlowerEnabled bool `json:"auto_flower_enabled"`
	// KeepAutoFlower 仅用于写入：为 true 时 Upsert 不覆盖已存在行的求花开关（新建行按关闭写入），
	// 供未携带该字段的旧客户端在同一条 SQL 中原子保留当前值；读取结果中恒为 false，不序列化。
	KeepAutoFlower bool   `json:"-"`
	LastRateScanAt int64  `json:"last_rate_scan_at"`
	LastPolishDate string `json:"last_polish_date"`
	LastPolishAt   int64  `json:"last_polish_at"`
}

// AccountTaskRun 用于本次流程后续判断的账号任务运行
type AccountTaskRun struct {
	ID           int64  `json:"id"`
	RunKey       string `json:"run_key"`
	CookieID     string `json:"account_id"`
	TaskType     string `json:"task_type"`
	TargetID     string `json:"target_id"`
	RunDate      string `json:"run_date"`
	Status       string `json:"status"`
	SuccessCount int    `json:"success_count"`
	FailedCount  int    `json:"failed_count"`
	ErrorMessage string `json:"error_message"`
	// AttemptCount 是包含首次执行在内的累计执行次数，用于限制自动和人工重试。
	AttemptCount int `json:"-"`
	// AutoResume 仅用于领取：为 true 时登记自动续跑，直到运行成功、转人工核对或重试次数用尽。
	AutoResume  bool  `json:"-"`
	NextRetryAt int64 `json:"next_retry_at"`
	StartedAt   int64 `json:"started_at"`
	FinishedAt  int64 `json:"finished_at"`
}

// AccountTaskStore 用于本次流程后续判断的账号任务Store
type AccountTaskStore struct {
	DB      *sql.DB
	Dialect Dialect
}

// defaultAccountTaskSettings 封装default账号任务设置业务协调。
func defaultAccountTaskSettings(cookieID string) AccountTaskSettings {
	return AccountTaskSettings{CookieID: cookieID, RateContent: "不错的买家，交易愉快", PolishTime: "03:00"}
}

// Get 读取当前值。
func (s *AccountTaskStore) Get(ctx context.Context, cookieID string) (AccountTaskSettings, error) {
	// result 用于本次流程后续判断的结果
	result := defaultAccountTaskSettings(cookieID)
	// rateEnabled、polishEnabled、flowerEnabled 分别是自动评价、擦亮和求小红花开关的整数存储值。
	var rateEnabled, polishEnabled, flowerEnabled int
	// err 用于本次流程后续判断的err
	err := s.DB.QueryRowContext(ctx, `SELECT auto_rate_enabled,rate_content,auto_polish_enabled,polish_time,
		last_rate_scan_at,last_polish_date,last_polish_at,auto_flower_enabled FROM account_task_settings WHERE cookie_id=?`, cookieID).Scan(
		&rateEnabled, &result.RateContent, &polishEnabled, &result.PolishTime, &result.LastRateScanAt,
		&result.LastPolishDate, &result.LastPolishAt, &flowerEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	result.AutoRateEnabled = rateEnabled != 0
	result.AutoPolishEnabled = polishEnabled != 0
	result.AutoFlowerEnabled = flowerEnabled != 0
	return result, err
}

// Upsert 封装Upsert业务协调。
func (s *AccountTaskStore) Upsert(ctx context.Context, settings AccountTaskSettings) error {
	settings.RateContent = strings.TrimSpace(settings.RateContent)
	if settings.RateContent == "" {
		settings.RateContent = "不错的买家，交易愉快"
	}
	if settings.PolishTime == "" {
		settings.PolishTime = "03:00"
	}
	if settings.KeepAutoFlower {
		// 保留模式下新建行按关闭写入，已存在行由下方冲突更新列表排除该列而保持原值。
		settings.AutoFlowerEnabled = false
	}
	// now 用于本次流程后续判断的now
	now := time.Now().UTC().Unix()
	// updates 是冲突时需要覆盖的列；保留模式下不包含求花开关，使旧值在同一条语句中原子保留。
	updates := map[string]string{
		"auto_rate_enabled": "EXCLUDED.auto_rate_enabled", "rate_content": "EXCLUDED.rate_content",
		"auto_polish_enabled": "EXCLUDED.auto_polish_enabled", "polish_time": "EXCLUDED.polish_time",
		"updated_at": "EXCLUDED.updated_at",
	}
	if !settings.KeepAutoFlower {
		updates["auto_flower_enabled"] = "EXCLUDED.auto_flower_enabled"
	}
	// query 用于本次流程后续判断的查询
	query := `INSERT INTO account_task_settings
		(cookie_id,auto_rate_enabled,rate_content,auto_polish_enabled,polish_time,last_rate_scan_at,last_polish_date,last_polish_at,auto_flower_enabled,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)` + dialectUpsert(s.Dialect, []string{"cookie_id"}, updates)
	// err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, query, settings.CookieID, boolInt(settings.AutoRateEnabled), settings.RateContent,
		boolInt(settings.AutoPolishEnabled), settings.PolishTime, settings.LastRateScanAt, settings.LastPolishDate,
		settings.LastPolishAt, boolInt(settings.AutoFlowerEnabled), now, now)
	return err
}

// Enabled 封装启用状态业务协调。
func (s *AccountTaskStore) Enabled(ctx context.Context) ([]AccountTaskSettings, error) {
	// rows、err 用于本次流程后续判断的rows、err
	rows, err := s.DB.QueryContext(ctx, `SELECT s.cookie_id,s.auto_rate_enabled,s.rate_content,s.auto_polish_enabled,s.polish_time,
		s.last_rate_scan_at,s.last_polish_date,s.last_polish_at,s.auto_flower_enabled
		FROM account_task_settings s JOIN cookies c ON c.id=s.cookie_id
		WHERE s.auto_rate_enabled=1 OR s.auto_polish_enabled=1 OR s.auto_flower_enabled=1 ORDER BY s.cookie_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// result 用于本次流程后续判断的结果
	var result []AccountTaskSettings
	for rows.Next() {
		// row 用于本次流程后续判断的row
		var row AccountTaskSettings
		// rate、polish、flower 分别是自动评价、擦亮和求小红花开关的整数存储值。
		var rate, polish, flower int
		if // err 用于本次流程后续判断的err
		err := rows.Scan(&row.CookieID, &rate, &row.RateContent, &polish, &row.PolishTime,
			&row.LastRateScanAt, &row.LastPolishDate, &row.LastPolishAt, &flower); err != nil {
			return nil, err
		}
		row.AutoRateEnabled, row.AutoPolishEnabled, row.AutoFlowerEnabled = rate != 0, polish != 0, flower != 0
		result = append(result, row)
	}
	return result, rows.Err()
}

// DueAutoRateOrderIDs 返回由买家确认收货 WebSocket 标记、尚可由本地自动评价任务消费的订单号。
// 它只读取本地 orders 表，绝不为了发现待评价订单向平台发起列表请求。
// 状态条件同时接受规范值 completed 与存量数字码（见 completedStatuses），否则被订单详情写成数字码的已完成订单永远不会被评价。
//
// 候选必须排除 claimRun 永远无法再领取的订单，否则评价成功后 completed_at 仍保留，已办完的订单会按时间升序
// 永久占满 limit 个名额，更新的订单进不了窗口（issue #96）。仍可领取的订单只有：尚无运行记录，或运行为 failed、
// 未达重试上限、未标记永久失败且已过重试冷却时间；其余（success、needs_review、running、重试用尽、永久失败、冷却中）都不返回。
func (s *AccountTaskStore) DueAutoRateOrderIDs(ctx context.Context, cookieID string, limit int) ([]string, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	// rows、err 分别保存按确认收货时间排序的本地候选订单和查询错误。
	rows, err := s.queryCompletedOrderTaskCandidates(ctx, cookieID, completedOrderTaskQuery{taskType: "auto_rate", limit: limit, now: time.Now().UTC()})
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// orderIDs 保存本轮允许尝试评价的本地已确认收货订单标识。
	orderIDs := make([]string, 0)
	for rows.Next() {
		// orderID、completedAt 保存当前已确认收货订单的稳定业务标识和确认收货时间文本。
		var orderID, completedAt string
		// err 保存读取当前订单标识时的数据库扫描错误。
		if err := rows.Scan(&orderID, &completedAt); err != nil {
			return nil, err
		}
		orderIDs = append(orderIDs, orderID)
	}
	return orderIDs, rows.Err()
}

// AutoFlowerWindow 是自动求小红花的确认收货时间窗口：只为窗口内确认收货的订单求花，
// 避免开关刚开启时给大量历史订单的买家补发求花卡片。窗口覆盖短暂停机或漏扫后的补偿。
const AutoFlowerWindow = 72 * time.Hour

// FlowerRejectedPrefix 标记平台对求花的业务拒绝；买家不会收到卡片，但该拒绝可能只是订单状态尚未同步，
// 因此只允许再试一次：带该前缀且已执行 flowerRejectedMaxAttempts 次的失败运行不再成为求花候选。
const FlowerRejectedPrefix = "[flower_rejected]"

// flowerRejectedMaxAttempts 是求花业务拒绝允许的最大执行次数（首次加一次重试）。
const flowerRejectedMaxAttempts = 2

// DueAutoFlowerOrderIDs 返回由买家确认收货 WebSocket 标记、在 AutoFlowerWindow 内确认收货、尚可由自动求小红花任务消费的订单号。
// 与 DueAutoRateOrderIDs 一样只读取本地 orders 表，不向平台发起列表请求，并排除无法再领取的运行记录；
// 候选按确认收货时间倒序读取，确保新确认收货的订单不会被窗口外的历史订单挤出 limit。
// 确认收货时间无法解析的订单按不在窗口内处理，宁可漏求也不打扰历史买家。now 是窗口计算的当前时间。
func (s *AccountTaskStore) DueAutoFlowerOrderIDs(ctx context.Context, cookieID string, limit int, now time.Time) ([]string, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	// cutoff 是窗口起点；早于它确认收货的订单不再求花。
	cutoff := now.UTC().Add(-AutoFlowerWindow)
	// rows、err 分别保存按确认收货时间文本倒序的本地候选订单和查询错误。SQL 先用日期下限把候选收窄到窗口附近，
	// 使历史订单不会挤占 200 行扫描上限；精确窗口过滤与最终排序在 Go 中按解析后的时间完成，再截断到 limit。
	rows, err := s.queryCompletedOrderTaskCandidates(ctx, cookieID, completedOrderTaskQuery{
		taskType: "auto_flower", descending: true, limit: 200, now: now,
		// 日期下限比窗口再早一天，覆盖历史带时区文本与 UTC 的日期偏差；精确窗口仍在下方按解析后的时间判断。
		completedOnOrAfter: cutoff.AddDate(0, 0, -1).Format("2006-01-02"),
		rejectedPrefix:     FlowerRejectedPrefix, rejectedMaxAttempts: flowerRejectedMaxAttempts,
		// 退过款的买家不再打扰。
		excludeRefunded: true,
	})
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// candidate 是窗口内一条候选订单及其解析后的确认收货时间。
	type candidate struct {
		// orderID 是订单业务标识。
		orderID string
		// completedAt 是解析后的 UTC 确认收货时间。
		completedAt time.Time
	}
	// candidates 保存窗口内的候选订单。
	candidates := make([]candidate, 0)
	for rows.Next() {
		// orderID、completedAt 保存当前已确认收货订单的业务标识和确认收货时间文本。
		var orderID, completedAt string
		// err 保存读取当前候选行时的数据库扫描错误。
		if err := rows.Scan(&orderID, &completedAt); err != nil {
			return nil, err
		}
		// completedTime、ok 是解析后的确认收货时间及其是否可解析。
		completedTime, ok := parseAccountTaskOrderTime(completedAt)
		if !ok || completedTime.Before(cutoff) {
			continue
		}
		candidates = append(candidates, candidate{orderID: orderID, completedAt: completedTime})
	}
	if err := rows.Err(); err != nil { // err 是遍历候选行时的数据库错误。
		return nil, err
	}
	// 按真实确认收货时间倒序（相同时间按订单号倒序）排列，确保新确认收货的订单优先。
	sort.SliceStable(candidates, func(i, j int) bool { // i、j 是待比较的两条候选下标。
		if !candidates[i].completedAt.Equal(candidates[j].completedAt) {
			return candidates[i].completedAt.After(candidates[j].completedAt)
		}
		return candidates[i].orderID > candidates[j].orderID
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	// orderIDs 保存本轮允许尝试求花的近期已确认收货订单标识。
	orderIDs := make([]string, 0, len(candidates))
	// item 是当前输出的候选订单。
	for _, item := range candidates {
		orderIDs = append(orderIDs, item.orderID)
	}
	return orderIDs, nil
}

// completedOrderTaskQuery 描述一次账号任务候选查询的可变部分。
type completedOrderTaskQuery struct {
	// taskType 是账号任务类型，只用于匹配该类型的运行记录。
	taskType string
	// descending 为 true 时按确认收货时间倒序读取（新订单优先），否则升序。
	descending bool
	// limit 是 SQL 读取的最大行数。
	limit int
	// now 是判断重试冷却的当前时间，调用方与窗口计算共用同一时刻。
	now time.Time
	// completedOnOrAfter 非空时只读取确认收货日期文本不早于该日期（YYYY-MM-DD）的订单；
	// RFC3339 与历史“日期 时间”格式都以日期开头，按字符串比较即可在 SQL 中先行收窄窗口。
	completedOnOrAfter string
	// rejectedPrefix 非空时，原因以该前缀开头且已执行 rejectedMaxAttempts 次的失败运行不再成为候选。
	rejectedPrefix string
	// rejectedMaxAttempts 是带 rejectedPrefix 原因的失败运行允许的最大执行次数。
	rejectedMaxAttempts int
	// excludeRefunded 为 true 时排除平台标注有退款的订单，部分退款同样排除。
	excludeRefunded bool
}

// queryCompletedOrderTaskCandidates 按 query 查询账号 cookieID 下买家已确认收货、且该类账号任务仍可领取的订单号与确认收货时间；
// 调用方负责关闭返回的 rows。
//
// 候选必须排除 claimRun 永远无法再领取的订单，否则已办完的订单会永久占满 limit 个名额（issue #96）。仍可领取的订单只有：
// 尚无运行记录，或运行为 failed、未达重试上限、未标记永久失败且已过重试冷却时间。
func (s *AccountTaskStore) queryCompletedOrderTaskCandidates(ctx context.Context, cookieID string, query completedOrderTaskQuery) (*sql.Rows, error) {
	// direction 是固定白名单内的排序方向，不来自外部输入。
	direction := "ASC"
	if query.descending {
		direction = "DESC"
	}
	// args 是按占位符顺序排列的查询参数。
	args := []any{cookieID}
	// dateFilter 是可选的确认收货日期下限条件。
	dateFilter := ""
	if query.completedOnOrAfter != "" {
		dateFilter = " AND o.completed_at>=?"
		args = append(args, query.completedOnOrAfter)
	}
	// refundFilter 是可选的退款订单排除条件，不含参数。
	refundFilter := ""
	if query.excludeRefunded {
		refundFilter = " AND o.has_refund=0"
	}
	args = append(args, query.taskType, query.now.UTC().Unix()-accountTaskStaleRunningSeconds, accountTaskMaxAttempts, NoRetryErrorPrefix+"%", query.now.UTC().Unix())
	// rejectedFilter 是可选的“业务拒绝已达次数上限”排除条件。
	rejectedFilter := ""
	if query.rejectedPrefix != "" {
		rejectedFilter = " OR (r.error_message LIKE ? AND r.attempt_count>=?)"
		args = append(args, query.rejectedPrefix+"%", query.rejectedMaxAttempts)
	}
	args = append(args, query.limit)
	return s.DB.QueryContext(ctx, `SELECT o.order_id,o.completed_at FROM orders o
		WHERE o.cookie_id=? AND o.deleted_at IS NULL AND o.order_status IN `+completedStatusSQLList()+` AND o.completed_at<>''`+dateFilter+refundFilter+`
		AND NOT EXISTS (SELECT 1 FROM account_task_runs r
			WHERE r.cookie_id=o.cookie_id AND r.task_type=? AND r.target_id=o.order_id
			AND (r.status NOT IN ('failed','running') OR (r.status='running' AND r.started_at>=?) OR r.attempt_count>=? OR r.error_message LIKE ? OR r.next_retry_at>?`+rejectedFilter+`))
		ORDER BY o.completed_at `+direction+`,o.order_id `+direction+` LIMIT ?`, args...)
}

// parseAccountTaskOrderTime 解析订单事件时间文本 raw，口径与自动化调度器 parseDBTime 一致：
// 生产写入 RFC3339 UTC；兼容历史 Postgres TEXT(CURRENT_TIMESTAMP) 的“日期 时间.微秒+00”带时区格式，
// 以及 SQLite/MySQL 历史的无时区“日期 时间”格式（按项目既有约定解释为 UTC）。返回解析后的 UTC 时间以及是否解析成功。
func parseAccountTaskOrderTime(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	// layout 是当前尝试的时间格式。
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999Z07",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04:05.999999999",
	} {
		// parsed、err 是按当前格式解析的结果和错误。
		if parsed, err := time.ParseInLocation(layout, raw, time.UTC); err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

// ClaimRun creates a run or atomically reclaims a due failed run.
// ClaimRun 封装Claim运行业务协调。
func (s *AccountTaskStore) ClaimRun(ctx context.Context, run AccountTaskRun, now int64) (bool, error) {
	return s.claimRun(ctx, run, now, false)
}

// ClaimRunImmediately creates a run or immediately reclaims a failed run. It is
// intended for an explicit user retry; scheduled workers should keep using
// ClaimRun so repeated platform failures still honor their retry delay.
// ClaimRunImmediately 封装Claim运行Immediately业务协调。
func (s *AccountTaskStore) ClaimRunImmediately(ctx context.Context, run AccountTaskRun, now int64) (bool, error) {
	return s.claimRun(ctx, run, now, true)
}

// accountTaskStaleRunningSeconds 是 running 记录被视为进程中断遗留的时长（6 小时），远大于一次评价或整批擦亮的耗时。
const accountTaskStaleRunningSeconds = 6 * 60 * 60

// claimRun 封装claim运行业务协调。
func (s *AccountTaskStore) claimRun(ctx context.Context, run AccountTaskRun, now int64, immediate bool) (bool, error) {
	// retryCondition 限制累计执行次数、冷却时间，并排除已明确标记为永久失败的运行记录。
	retryCondition := "attempt_count<? AND next_retry_at<=? AND error_message NOT LIKE ?"
	// args 保存更新时间、运行键、最大执行次数、当前时间和永久失败前缀参数。
	args := []any{now, boolInt(run.AutoResume), run.RunKey, accountTaskMaxAttempts, now, NoRetryErrorPrefix + "%"}
	if immediate {
		retryCondition = "attempt_count<? AND error_message NOT LIKE ?"
		args = []any{now, boolInt(run.AutoResume), run.RunKey, accountTaskMaxAttempts, NoRetryErrorPrefix + "%"}
	}
	// res、err 用于本次流程后续判断的res、err
	// staleBefore 是中断运行的判定时刻：进程在执行期间退出会把记录永久留在 running，超过该时长后允许重新领取。
	staleBefore := now - accountTaskStaleRunningSeconds
	args = append(args, accountTaskMaxAttempts, staleBefore)
	// res、err 是重领更新结果及数据库错误。
	res, err := s.DB.ExecContext(ctx, `UPDATE account_task_runs SET status='running',attempt_count=attempt_count+1,started_at=?,finished_at=0,error_message='',resume_pending=CASE WHEN ?=1 THEN 1 ELSE resume_pending END
		WHERE run_key=? AND ((status='failed' AND `+retryCondition+`) OR (status='running' AND attempt_count<? AND started_at<?))`, args...)
	if err != nil {
		return false, err
	}
	if // n 用于本次流程后续判断的n
	n, _ := res.RowsAffected(); n > 0 {
		return true, nil
	}
	// query 用于本次流程后续判断的查询
	query := dialectInsertIgnorePrefix(s.Dialect) + ` INTO account_task_runs
		(run_key,cookie_id,task_type,target_id,run_date,status,success_count,failed_count,error_message,attempt_count,next_retry_at,started_at,finished_at,resume_pending)
		VALUES(?,?,?,?,?,'running',0,0,'',1,0,?,0,?)` + dialectInsertIgnore(s.Dialect, []string{"run_key"})
	res, err = s.DB.ExecContext(ctx, query, run.RunKey, run.CookieID, run.TaskType, run.TargetID, run.RunDate, now, boolInt(run.AutoResume))
	if err != nil {
		return false, err
	}
	// n 用于本次流程后续判断的n
	n, _ := res.RowsAffected()
	if n == 0 && immediate {
		// attemptCount、status 保存人工重试未抢占时的累计次数和运行状态，用于判断是否达到上限。
		var (
			attemptCount int
			status       string
		)
		// queryErr 保存读取人工重试状态时的数据库错误。
		if queryErr := s.DB.QueryRowContext(ctx, `SELECT attempt_count,status FROM account_task_runs WHERE run_key=?`, run.RunKey).Scan(&attemptCount, &status); queryErr != nil && !errors.Is(queryErr, sql.ErrNoRows) {
			return false, queryErr
		}
		if status == "failed" && attemptCount >= accountTaskMaxAttempts {
			return false, ErrAccountTaskRetryLimit
		}
	}
	return n > 0, nil
}

// FinishRun 封装Finish运行业务协调。
func (s *AccountTaskStore) FinishRun(ctx context.Context, runKey, status string, success, failed int, message string, nextRetryAt int64) error {
	// err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE account_task_runs SET status=?,success_count=?,failed_count=?,error_message=?,next_retry_at=CASE WHEN ?='failed' AND attempt_count>=? THEN 0 ELSE ? END,
		resume_pending=CASE WHEN ?='failed' THEN resume_pending ELSE 0 END,finished_at=? WHERE run_key=?`,
		status, success, failed, message, status, accountTaskMaxAttempts, nextRetryAt, status, time.Now().UTC().Unix(), runKey)
	return err
}

// MarkRateScan 封装MarkRateScan业务协调。
func (s *AccountTaskStore) MarkRateScan(ctx context.Context, cookieID string, at int64) error {
	// err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE account_task_settings SET last_rate_scan_at=?,updated_at=? WHERE cookie_id=?`, at, at, cookieID)
	return err
}

// MarkPolished 封装MarkPolished业务协调。
func (s *AccountTaskStore) MarkPolished(ctx context.Context, cookieID, date string, at int64) error {
	// err 用于本次流程后续判断的err
	_, err := s.DB.ExecContext(ctx, `UPDATE account_task_settings SET last_polish_date=?,last_polish_at=?,updated_at=? WHERE cookie_id=?`, date, at, at, cookieID)
	return err
}

// RecentRuns 封装Recent运行记录业务协调。
func (s *AccountTaskStore) RecentRuns(ctx context.Context, cookieID string, limit int) ([]AccountTaskRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	// rows、err 用于本次流程后续判断的rows、err
	rows, err := s.DB.QueryContext(ctx, `SELECT id,run_key,cookie_id,task_type,target_id,run_date,status,success_count,failed_count,
		error_message,attempt_count,next_retry_at,started_at,finished_at FROM account_task_runs WHERE cookie_id=? ORDER BY id DESC LIMIT ?`, cookieID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// result 用于本次流程后续判断的结果
	var result []AccountTaskRun
	for rows.Next() {
		// row 用于本次流程后续判断的row
		var row AccountTaskRun
		if // err 用于本次流程后续判断的err
		err := rows.Scan(&row.ID, &row.RunKey, &row.CookieID, &row.TaskType, &row.TargetID, &row.RunDate,
			&row.Status, &row.SuccessCount, &row.FailedCount, &row.ErrorMessage, &row.AttemptCount, &row.NextRetryAt,
			&row.StartedAt, &row.FinishedAt); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

// boolInt 封装boolInt业务协调。
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
