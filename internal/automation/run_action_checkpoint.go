package automation

import (
	"context"
	"encoding/json"
	"time"

	"xianyu-go/internal/db"
)

// deferDelayedAction 把 cursor 处带等待时间的动作登记为延迟任务：续租运行、保存含延迟游标的快照并写入延迟队列。
// task 会补上恢复所需的运行标识，因此以指针传入。
func (r automationRunCoordinator) deferDelayedAction(ctx context.Context, task *Task, run *db.AutomationRun, ruleID int64, cursor, delaySeconds int, action db.AutomationAction) error {
	if task.Raw == nil {
		task.Raw = map[string]any{}
	}
	task.Raw["automation_run_id"] = run.ID
	task.Raw["automation_rule_id"] = ruleID
	task.Raw["automation_delay_cursor"] = cursor
	// dueAt 是延迟动作重新进入可执行状态的 UTC 时间点，同时用于续租当前运行。
	dueAt := time.Now().UTC().Add(time.Duration(delaySeconds) * time.Second)
	// leaseErr 保存延期运行续租失败的原因。
	if leaseErr := r.store.Automation.RenewRunLease(ctx, run.ID, run.AttemptCount, dueAt.Add(5*time.Minute).Unix()); leaseErr != nil {
		return leaseErr
	}
	// 运行快照同步记录延迟游标与已确定的好评文案：延迟结束后若因连接未就绪等原因没有发出，
	// 恢复扫描从该快照重试时不会重新等待整段延迟或重新生成文案。
	// snapshot 是去除敏感 Cookie 的任务副本。
	snapshot := *task
	snapshot.CookieStr = ""
	// snapshotJSON、snapshotErr 是快照序列化结果及错误。
	snapshotJSON, snapshotErr := json.Marshal(snapshot)
	if snapshotErr != nil {
		return snapshotErr
	}
	// saveErr 保存运行快照写入失败的原因。
	if saveErr := r.store.Automation.UpdateRunSnapshot(ctx, run.ID, run.AttemptCount, string(snapshotJSON)); saveErr != nil {
		return saveErr
	}
	// deferErr 保存延迟任务写入失败的原因。
	if deferErr := r.deferTask(ctx, *task, dueAt.Unix()); deferErr != nil {
		return deferErr
	}
	r.recordActionDelayed(ctx, *task, run.ID, ruleID, cursor, delaySeconds, dueAt, action)
	return nil
}

// exportDeliveryProof 把内存发货凭证复制为仓储模型，切片独立，避免后续合并修改已持久化的内容。
func exportDeliveryProof(proof shipmentDeliveryProof) *db.AutomationDeliveryProof {
	return &db.AutomationDeliveryProof{
		TradeText:               proof.tradeText,
		PicList:                 append([]string(nil), proof.picList...),
		Messages:                append([]db.AutomationDeliveryMessage(nil), proof.messages...),
		ExpectedUnits:           proof.expectedUnits,
		PreparedUnits:           proof.preparedUnits,
		UnknownUnits:            proof.unknownUnits,
		RefillPending:           proof.refillPending,
		SkippedTemplateMessages: append([]db.AutomationDeliverySkip(nil), proof.skippedTemplateMessages...),
	}
}
