package db

import (
	"context"
	"time"
)

// DeferredTaskExhaustedReason 是次数用尽且租约过期的延迟任务转为死信时记录的原因，不含凭证或消息内容。
const DeferredTaskExhaustedReason = "延迟任务已达到自动重试上限且最后一次执行未正常结束，请人工核对"

// ReleaseDeferredTask 归还一次未执行的领取：id 任务退回 pending、领取次数减一，并在 dueAt（Unix 秒）后可再次领取。
// 只有持有 claimVersion 的当前领取者能归还；租约已失去时返回 ErrDeferredTaskLeaseLost。归还后调用者不得再使用该 claimVersion。
func (a *AutomationRules) ReleaseDeferredTask(ctx context.Context, id int64, claimVersion int, dueAt int64) error {
	// res、err 保存带领取版本守卫的归还结果。
	res, err := a.DB.ExecContext(ctx, `UPDATE automation_pending_tasks
		SET status='pending',attempt_count=attempt_count-1,due_at=?,lease_expires_at=0,updated_at=CURRENT_TIMESTAMP
		WHERE id=? AND status='running' AND attempt_count=?`, dueAt, id, claimVersion)
	return requireDeferredTaskOwner(res, err)
}

// ExpireExhaustedDeferredTasks 把次数用尽且租约过期的 running 任务转为 dead_letter，返回本次实际转换的任务（最多 limit 条）。
// 这类任务不再满足领取条件，不转换就会永久停留且不出现在问题列表。出错时返回已转换的部分，供调用方继续通知。
func (a *AutomationRules) ExpireExhaustedDeferredTasks(ctx context.Context, limit int) ([]DeferredAutomationTask, error) {
	// now 是判断租约过期的 Unix 秒。
	now := time.Now().UTC().Unix()
	// rows、err 是待转换任务的游标及查询错误。
	rows, err := a.DB.QueryContext(ctx, `SELECT id,task_key,cookie_id,trigger_type,task_json,due_at,attempt_count
		FROM automation_pending_tasks WHERE status='running' AND attempt_count>=5 AND lease_expires_at<? ORDER BY id LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// candidates 保存关闭游标后再逐条更新的任务，避免单连接数据库嵌套占用。
	candidates := []DeferredAutomationTask{}
	for rows.Next() {
		// task 是当前行对应的任务。
		var task DeferredAutomationTask
		// scanErr 是当前行扫描错误。
		if scanErr := rows.Scan(&task.ID, &task.TaskKey, &task.CookieID, &task.TriggerType, &task.TaskJSON, &task.DueAt, &task.ClaimVersion); scanErr != nil {
			return nil, scanErr
		}
		candidates = append(candidates, task)
	}
	// iterErr 是遍历中途的数据库错误。
	if iterErr := rows.Err(); iterErr != nil {
		return nil, iterErr
	}
	// closeErr 是释放游标的错误。
	if closeErr := rows.Close(); closeErr != nil {
		return nil, closeErr
	}
	// expired 只收集本次抢到转换权的任务，防止并发清扫重复通知。
	expired := make([]DeferredAutomationTask, 0, len(candidates))
	// task 是当前待转换的任务。
	for _, task := range candidates {
		// res、updateErr 保存带原状态守卫的转换结果；确认发货结果待核对的标记必须保留，防止之后被当作普通死信重新登记。
		res, updateErr := a.DB.ExecContext(ctx, `UPDATE automation_pending_tasks
			SET status='dead_letter',lease_expires_at=0,
			    error_message=CASE WHEN error_message LIKE ? THEN error_message ELSE ? END,updated_at=CURRENT_TIMESTAMP
			WHERE id=? AND status='running' AND attempt_count=? AND lease_expires_at<?`, ShipmentUnverifiedMarker+"%", DeferredTaskExhaustedReason, task.ID, task.ClaimVersion, now)
		if updateErr != nil {
			return expired, updateErr
		}
		// affected、affectedErr 判断本次是否真正完成转换。
		affected, affectedErr := res.RowsAffected()
		if affectedErr != nil {
			return expired, affectedErr
		}
		if affected == 1 {
			expired = append(expired, task)
		}
	}
	return expired, nil
}
