package automation

import (
	"context"
	"fmt"

	"xianyu-go/internal/db"
)

// resumeRuleRun 核对并返回延迟或恢复任务指向的既有运行 resumeID；返回值含义与 prepareRuleRun 一致。
// blockedReason 非空表示订单已不满足自动发货条件，amountBlocked 表示原因是成交金额；此时按已有进度取消运行或转人工核对。
func (r automationRunCoordinator) resumeRuleRun(ctx context.Context, preparedTask Task, rule db.AutomationRule, resumeID int64, blockedReason string, amountBlocked bool) (Task, *db.AutomationRun, bool, error) {
	// existingRun 是由延迟或恢复任务请求继续执行的运行记录。
	existingRun, getErr := r.store.Automation.GetRun(ctx, resumeID)
	if getErr != nil {
		return Task{}, nil, false, getErr
	}
	if existingRun.Status != "running" || existingRun.RuleID != rule.ID {
		logReviewGiftBlocked(ctx, r.logger, preparedTask, "resume_run", "run_no_longer_active")
		return preparedTask, nil, true, nil
	}
	if amountBlocked && existingRun.SentCount == 0 && existingRun.ActionCursor == 0 && !existingRun.ActionStarted {
		// 零金额订单仍是待发货状态，条件取消不会生效；尚无外部副作用的运行直接以取消终态收口，且不发送人工通知。
		cancelReason := "订单金额不是正数（" + blockedReason + "），不自动发货"
		// finishErr 保存零进度运行收口为取消状态的错误；失败时延期重试，不放行外部动作。
		if finishErr := r.store.Automation.FinishRun(ctx, existingRun.ID, existingRun.AttemptCount, "canceled", 0, cancelReason); finishErr != nil {
			return Task{}, nil, false, &preparationError{err: fmt.Errorf("取消零金额付款运行: %w", finishErr)}
		}
		r.logger.Info("订单金额不是正数，取消尚未执行动作的付款运行", "run_id", existingRun.ID, "account", preparedTask.AccountID, "order_id", preparedTask.OrderID, "reason", blockedReason)
		r.audit.runFinished(ctx, preparedTask, rule.ID, existingRun.ID, db.AuditStatusCanceled, 0, cancelReason)
		return preparedTask, nil, true, nil
	}
	if blockedReason != "" && existingRun.SentCount == 0 && existingRun.ActionCursor == 0 && !existingRun.ActionStarted {
		// 尚未产生任何外部副作用的运行可以安全取消；已有进度的运行保留发货凭证，继续交给原恢复与人工核对链路。
		cancelReason := "订单状态为 " + blockedReason + "，不再需要自动发货"
		// cancelErr 保存条件取消尚未执行动作的付款运行时的错误。
		if _, cancelErr := r.store.Automation.CancelObsoletePaidRecoveryRun(ctx, *existingRun, cancelReason); cancelErr != nil {
			return Task{}, nil, false, fmt.Errorf("取消已失效付款运行: %w", cancelErr)
		}
		r.logger.Info("订单已不再待发货，取消尚未执行动作的付款运行", "run_id", existingRun.ID, "account", preparedTask.AccountID, "order_id", preparedTask.OrderID, "reason", blockedReason)
		r.audit.runFinished(ctx, preparedTask, rule.ID, existingRun.ID, db.AuditStatusCanceled, 0, cancelReason)
		return preparedTask, nil, true, nil
	}
	if blockedReason == "order_shipped" || blockedReason == "order_completed" || blockedReason == "system_shipped" {
		// 订单已发货、完成或系统已发货时，旧运行不再需要执行任何外部动作，包括再次调用确认发货接口；
		// 条件取消运行（仅在订单确实不再待发货时生效），不发送人工通知。
		cancelReason := "订单状态为 " + blockedReason + "，不再需要自动发货"
		// cancelErr 保存条件取消已有进度的付款运行时的错误。
		if _, cancelErr := r.store.Automation.CancelObsoletePaidRecoveryRun(ctx, *existingRun, cancelReason); cancelErr != nil {
			return Task{}, nil, false, fmt.Errorf("取消已失效付款运行: %w", cancelErr)
		}
		r.logger.Info("订单已发货或完成，取消已有进度的付款运行", "run_id", existingRun.ID, "account", preparedTask.AccountID, "order_id", preparedTask.OrderID, "reason", blockedReason)
		r.audit.runFinished(ctx, preparedTask, rule.ID, existingRun.ID, db.AuditStatusCanceled, existingRun.SentCount, cancelReason)
		return preparedTask, nil, true, nil
	}
	if blockedReason != "" {
		// 已有发货进度的运行遇到订单取消、退款或部分发货时，剩余的发卡、模板与确认发货都不应再执行；
		// 已发出的内容需要人工核对，因此停止自动重放并发送独立的人工处理通知。
		reason := "订单状态为 " + blockedReason + "，付款发货已有进度，已停止自动重放，请人工核对"
		if amountBlocked {
			reason = "订单金额不是正数（" + blockedReason + "），付款发货已有进度，已停止自动重放，请人工核对"
		}
		// quarantineCtx 保证人工核对状态在请求取消后仍能落库。
		quarantineCtx, quarantineCancel := newAutomationRunCompensationContext(ctx)
		// quarantineErr 保存人工核对状态写入错误；失败时延期重试，不放行外部动作。
		quarantineErr := r.store.Automation.QuarantineRunResult(quarantineCtx, existingRun.ID, existingRun.AttemptCount, existingRun.SentCount, reason)
		quarantineCancel()
		if quarantineErr != nil {
			return Task{}, nil, false, &preparationError{err: fmt.Errorf("订单已结束且付款运行已有进度，保存人工核对状态失败: %w", quarantineErr)}
		}
		r.logger.Warn("订单已结束但付款运行已有进度，转人工核对", "run_id", existingRun.ID, "account", preparedTask.AccountID, "order_id", preparedTask.OrderID, "reason", blockedReason)
		r.audit.runFinished(ctx, preparedTask, rule.ID, existingRun.ID, db.AuditStatusNeedsReview, existingRun.SentCount, reason)
		if r.hasNotifier() {
			// notifyCtx 保证人工核对通知在请求取消后仍能进入通知链路。
			notifyCtx, notifyCancel := newAutomationRunCompensationContext(ctx)
			r.notifyResult(notifyCtx, preparedTask, existingRun.ID, "needs_review", existingRun.SentCount, reason)
			notifyCancel()
		}
		return preparedTask, nil, true, nil
	}
	// 恢复快照不能借用其他账号或订单的运行检查点；外部动作前还会按数据库中的运行归属再次防御。
	if existingRun.CookieID != preparedTask.AccountID || existingRun.OrderID != preparedTask.OrderID {
		return Task{}, nil, false, db.ErrForbidden
	}
	return preparedTask, existingRun, false, nil
}
