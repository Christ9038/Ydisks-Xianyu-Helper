package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// AccountTaskProgress 是一次账号任务运行的续跑进度，不含任何凭证。
type AccountTaskProgress struct {
	// Status 是运行当前状态。
	Status string
	// CompletedTargets 是本次业务日期内已经完成的目标标识，重新领取后不再重复执行。
	CompletedTargets []string
}

// RunProgress 读取运行 runKey 的状态与已完成目标；ctx 控制查询，记录不存在时返回 sql.ErrNoRows。
func (s *AccountTaskStore) RunProgress(ctx context.Context, runKey string) (AccountTaskProgress, error) {
	// progress 保存返回给调用方的进度。
	var progress AccountTaskProgress
	// completed 是已完成目标的 JSON 文本，尚无进度时为 NULL。
	var completed sql.NullString
	// err 是读取运行记录的数据库错误。
	if err := s.DB.QueryRowContext(ctx, `SELECT status,completed_targets FROM account_task_runs WHERE run_key=?`, runKey).Scan(&progress.Status, &completed); err != nil {
		return AccountTaskProgress{}, err
	}
	if completed.String == "" {
		return progress, nil
	}
	// err 是进度文本损坏时的解析错误。
	if err := json.Unmarshal([]byte(completed.String), &progress.CompletedTargets); err != nil {
		return AccountTaskProgress{}, fmt.Errorf("解析账号任务进度: %w", err)
	}
	return progress, nil
}

// SaveRunProgress 保存执行中运行 runKey 的目标总数 total、失败数 failed 与已完成目标 completed；
// 成功数取已完成目标的数量。只更新 running 记录，避免迟到的进度覆盖终态。
func (s *AccountTaskStore) SaveRunProgress(ctx context.Context, runKey string, total, failed int, completed []string) error {
	// encoded、err 是已完成目标的 JSON 文本及编码错误。
	encoded, err := json.Marshal(completed)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE account_task_runs SET total_count=?,success_count=?,failed_count=?,completed_targets=? WHERE run_key=? AND status='running'`,
		total, len(completed), failed, string(encoded), runKey)
	return err
}

// InterruptRun 把被服务停止中断的运行 runKey 记为可立即重领，并退回本次占用的执行次数，中断不消耗重试上限。
// success、failed 是中断前的统计，message 是展示原因；resume 为 true 时登记自动续跑（手动运行没有定时扫描兜底）。
func (s *AccountTaskStore) InterruptRun(ctx context.Context, runKey string, success, failed int, message string, resume bool) error {
	// err 是写入中断状态的数据库错误。
	_, err := s.DB.ExecContext(ctx, `UPDATE account_task_runs SET status='failed',success_count=?,failed_count=?,error_message=?,next_retry_at=0,
		attempt_count=CASE WHEN attempt_count>0 THEN attempt_count-1 ELSE 0 END,resume_pending=?,finished_at=? WHERE run_key=?`,
		success, failed, message, boolInt(resume), time.Now().UTC().Unix(), runKey)
	return err
}

// ResumableRunAccounts 返回业务日期 runDate 内任务类型 taskType 仍等待自动续跑的账号标识；跨日的运行不再续跑。
func (s *AccountTaskStore) ResumableRunAccounts(ctx context.Context, taskType, runDate string) ([]string, error) {
	// rows、err 是等待续跑的账号查询结果及错误。
	rows, err := s.DB.QueryContext(ctx, `SELECT cookie_id FROM account_task_runs WHERE resume_pending=1 AND status='failed' AND task_type=? AND run_date=? ORDER BY id`, taskType, runDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// accounts 收集等待续跑的账号标识。
	var accounts []string
	for rows.Next() {
		// account 是当前行的账号标识。
		var account string
		// err 是读取当前行的扫描错误。
		if err := rows.Scan(&account); err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	return accounts, rows.Err()
}
