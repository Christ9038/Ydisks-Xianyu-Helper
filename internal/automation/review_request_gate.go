package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"xianyu-go/internal/db"
)

// errBuyerAlreadyReviewed 表示买家已经评价：求评价目的已达成，运行应正常取消，不算失败也不需要人工处理。
var errBuyerAlreadyReviewed = errors.New("买家已经评价，不再求评价")

// errOrderHasRefund 表示订单交易成功后有退款（含部分退款）：不再打扰买家，运行应正常取消，不算失败也不需要人工处理。
var errOrderHasRefund = errors.New("订单有退款，不再求评价")

// settleReviewedRequest 收口买家已评价或订单有退款的求评价任务；reviewErr 不是这两种原因时返回 false，由调用方按失败处理。
// 任务携带进行中的运行时把它标记为取消，防止恢复扫描反复领取；取消写入失败返回错误，留待下次重试。
func (r automationRunCoordinator) settleReviewedRequest(ctx context.Context, task Task, reviewErr error) (bool, error) {
	// reason 是正常取消的原因。
	reason := errBuyerAlreadyReviewed
	if errors.Is(reviewErr, errOrderHasRefund) {
		reason = errOrderHasRefund
	} else if !errors.Is(reviewErr, errBuyerAlreadyReviewed) {
		return false, nil
	}
	// runID 是延期或恢复任务携带的运行主键，新任务为零。
	runID := taskAutomationRunID(task)
	if runID <= 0 {
		return true, nil
	}
	// run、getErr 是待收口的运行及读取错误。
	run, getErr := r.store.Automation.GetRun(ctx, runID)
	if getErr != nil {
		return true, getErr
	}
	if run.Status != "running" || run.CookieID != task.AccountID || run.OrderID != task.OrderID {
		return true, nil
	}
	// finishErr 是取消终态写入错误。
	if finishErr := r.store.Automation.FinishRun(ctx, run.ID, run.AttemptCount, "canceled", run.SentCount, reason.Error()); finishErr != nil {
		return true, fmt.Errorf("取消无需再求评价的运行: %w", finishErr)
	}
	r.audit.runFinished(ctx, task, run.RuleID, run.ID, db.AuditStatusCanceled, run.SentCount, reason.Error())
	return true, nil
}

// validateReviewRequestOrder 仅为求评价任务读取最新本地订单；ctx 控制读取取消，task 提供订单和收件身份。
// 缺失、关闭、未知状态或身份不一致返回明确未执行错误，不触发平台查询，也不改变退款中和部分处理状态的既有语义。
func (r automationRunCoordinator) validateReviewRequestOrder(ctx context.Context, task Task) error {
	if task.TriggerType != TriggerReviewMissingTimeout {
		return nil
	}
	// order、readErr 是发送前的权威持久化事实及读取错误，不使用任务中的历史状态。
	order, readErr := r.store.Orders.Get(ctx, task.OrderID)
	if readErr != nil {
		return fmt.Errorf("%w: 求评价订单读取失败: %w", errActionNotPerformed, readErr)
	}
	if order.CookieID != task.AccountID || order.BuyerID != task.BuyerID || order.ChatID != task.ChatID {
		return fmt.Errorf("%w: 求评价订单账号或收件身份已变化", errActionNotPerformed)
	}
	if strings.TrimSpace(order.BuyerReviewedAt) != "" {
		return fmt.Errorf("%w: %w", errActionNotPerformed, errBuyerAlreadyReviewed)
	}
	if order.HasRefund {
		return fmt.Errorf("%w: %w", errActionNotPerformed, errOrderHasRefund)
	}
	// status 复用数字状态码归一化；已关闭包含退款成功，不得因历史发货标记继续索评。
	status := db.NormalizeOrderStatus(strings.TrimSpace(order.OrderStatus))
	switch status {
	case "processing", "pending_ship", "shipped", "completed", "refunding", "partial_success", "partial_pending_finalize":
		return nil
	default:
		return fmt.Errorf("%w: 求评价订单已关闭或状态无法确认", errActionNotPerformed)
	}
}
