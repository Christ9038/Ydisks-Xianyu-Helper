package automation

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"xianyu-go/internal/db"
)

// reviewGiftLagWarnThreshold 是评价赠品延迟动作晚于计划时间多久后升级为告警，用于发现调度阻塞。
const reviewGiftLagWarnThreshold = 60

// logReviewGift 仅为买家评价任务输出一条评价赠品诊断日志；attrs 是附加属性，不得包含聊天正文、昵称或凭证。
func logReviewGift(ctx context.Context, logger *slog.Logger, task Task, message string, attrs ...any) {
	if logger == nil || task.TriggerType != TriggerBuyerReviewed {
		return
	}
	logger.InfoContext(ctx, message, append([]any{"account", task.AccountID, "order_id", task.OrderID, "item_id", task.ItemID, "trigger", task.TriggerType}, attrs...)...)
}

// logReviewGiftBlocked 记录评价赠品在 stage 阶段因 reason 未执行；非评价任务不输出。
func logReviewGiftBlocked(ctx context.Context, logger *slog.Logger, task Task, stage, reason string) {
	logReviewGift(ctx, logger, task, "评价赠品未执行", "stage", stage, "reason", reason)
}

// logReviewGiftNoRule 记录评价任务没有匹配到规则，并附上账号下启用的评价规则数，区分“没建规则”和“商品范围不匹配”。
func (c *Center) logReviewGiftNoRule(ctx context.Context, task Task) {
	if task.TriggerType != TriggerBuyerReviewed {
		return
	}
	// count、err 是账号启用的评价规则数及统计错误；统计失败时记 -1，不影响事件处理。
	count, err := c.store.Automation.CountEnabledRulesByTrigger(ctx, task.AccountID, TriggerBuyerReviewed)
	if err != nil {
		count = -1
	}
	logReviewGift(ctx, c.logger, task, "评价赠品未执行", "stage", "match", "reason", "no_matching_rule", "enabled_rules", count)
}

// logReviewGiftDuplicate 记录评价任务因同一规则同一事件已有运行而忽略，并附上已有运行的状态与尝试次数。
func (r automationRunCoordinator) logReviewGiftDuplicate(ctx context.Context, task Task, ruleID int64, triggerKey string) {
	if task.TriggerType != TriggerBuyerReviewed {
		return
	}
	// status、attempt 默认表示未能读到已有运行。
	status, attempt := "unknown", 0
	// run、err 是占用该幂等键的既有运行及读取错误。
	run, err := r.store.Automation.GetRunByRuleAndTrigger(ctx, ruleID, triggerKey)
	if err == nil && run != nil {
		status, attempt = run.Status, run.AttemptCount
	}
	logReviewGift(ctx, r.logger, task, "评价赠品未执行", "stage", "claim_run", "reason", "already_handled",
		"rule_id", ruleID, "run_status", status, "attempt", attempt)
}

// logDeferredReviewGiftLag 记录评价赠品延迟动作的实际领取时间与计划时间之差；超过阈值时告警。
// lagSeconds 单位为秒，attempt 是延迟任务领取代次，代次大于 1 时滞后可能来自重试租约。
func logDeferredReviewGiftLag(ctx context.Context, logger *slog.Logger, task Task, lagSeconds int64, attempt int) {
	if logger == nil || task.TriggerType != TriggerBuyerReviewed {
		return
	}
	// level 随滞后程度决定。
	level := slog.LevelInfo
	if lagSeconds > reviewGiftLagWarnThreshold {
		level = slog.LevelWarn
	}
	logger.Log(ctx, level, "评价赠品延迟动作开始执行", "account", task.AccountID, "order_id", task.OrderID,
		"trigger", task.TriggerType, "lag_seconds", lagSeconds, "attempt", attempt)
}

// recordActionDelayed 记录动作已写入延迟队列：写审计事件，评价赠品另打诊断日志；dueAt 是计划执行时间。
func (r automationRunCoordinator) recordActionDelayed(ctx context.Context, task Task, runID, ruleID int64, cursor, delaySeconds int, dueAt time.Time, action db.AutomationAction) {
	logReviewGift(ctx, r.logger, task, "评价赠品动作已延期", "run_id", runID, "delay_seconds", delaySeconds, "due_at", dueAt.Unix(), "action_cursor", cursor)
	r.audit.queued(ctx, task, runID, ruleID, fmt.Sprintf("动作延迟 %d 秒后执行：%s", delaySeconds, summarizeAction(action, actionExecutionResult{})))
}

// recordActionSucceeded 记录动作执行成功：写审计事件，评价赠品另打诊断日志。
func (r automationRunCoordinator) recordActionSucceeded(ctx context.Context, task Task, runID, ruleID int64, cursor int, action db.AutomationAction, result actionExecutionResult) {
	r.audit.record(ctx, task, auditEvent{eventType: auditEventActionSucceeded, status: db.AuditStatusSuccess, ruleID: ruleID, runID: runID, actionType: action.ActionType, summary: summarizeAction(action, result)})
	logReviewGift(ctx, r.logger, task, "评价赠品动作执行完成", "run_id", runID, "action_type", action.ActionType, "action_cursor", cursor, "sent_count", result.sent)
}

// recordActionSkipped 记录动作因账号级开关等前置条件被合法跳过，避免审计误报为动作执行成功。
func (r automationRunCoordinator) recordActionSkipped(ctx context.Context, task Task, runID, ruleID int64, action db.AutomationAction, result actionExecutionResult) {
	r.audit.record(ctx, task, auditEvent{eventType: auditEventSkipped, status: db.AuditStatusSkipped, ruleID: ruleID, runID: runID, actionType: action.ActionType, summary: summarizeAction(action, result), reason: result.skippedReason})
}
