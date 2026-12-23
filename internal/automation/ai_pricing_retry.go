package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"xianyu-go/internal/db"
)

// aiQuantityRetryKey 是延期任务 Raw 中的标记，表示该任务只用于补取购买数量后继续已领取的 AI 报价。
const aiQuantityRetryKey = "ai_quote_quantity_retry"

// aiQuantityRetryDelay 是首次查询购买数量暂时失败后的重试间隔；只重试一次，不得缩短或增加次数以免加重平台请求。
const aiQuantityRetryDelay = 2 * time.Minute

// errPricingQuantityUnavailable 表示平台已明确给不出购买数量，重试没有意义。
var errPricingQuantityUnavailable = errors.New("无法取得订单购买数量")

// errAIPricingDeferred 表示报价已持久化等待重试，调用方应按“事件已延期”处理。
var errAIPricingDeferred = errors.New("AI 报价等待补取购买数量")

// isAIQuantityRetry 判断 task 是否为补取购买数量的延期重试。
func isAIQuantityRetry(task Task) bool {
	return task.Raw != nil && task.Raw[aiQuantityRetryKey] == true
}

// quantityErrRetryable 判断取数失败是否值得稍后再查一次；风控、会话失效和平台明确无数量都不重试。
func quantityErrRetryable(err error) bool {
	return !errors.Is(err, errPricingQuantityUnavailable) && !isPlatformBlockErr(err)
}

// deferQuoteForQuantity 把报价 quoteID 转为等待数量并写入一次延期任务；cause 是首次查询失败原因。
// 成功返回 errAIPricingDeferred；任一步持久化失败则直接转人工，不让报价静默停留。
func (c *Center) deferQuoteForQuantity(ctx context.Context, task Task, quoteID int64, cause error) error {
	// saveCtx、cancel 是不受事件取消影响的持久化预算。
	saveCtx, cancel := newAutomationRunCompensationContext(ctx)
	defer cancel()
	// deferErr 是报价状态转换错误；此时报价仍为 processing，可直接转人工。
	if deferErr := c.store.AIReply.DeferQuoteForQuantity(saveCtx, quoteID); deferErr != nil {
		return c.rejectQuoteWithoutQuantity(ctx, task, quoteID, errors.Join(cause, deferErr))
	}
	// retryTask 是带重试标记的事件副本；复制 Raw 避免修改调用方持有的映射。
	retryTask := task
	// 等待期间订单可能已付款；快照不携带状态与金额，避免重放时把旧值写回订单。
	retryTask.OrderStatus, retryTask.Amount = "", ""
	retryTask.Raw = map[string]any{aiQuantityRetryKey: true}
	// key、value 是原事件的附加事实。
	for key, value := range task.Raw {
		retryTask.Raw[key] = value
	}
	// enqueueErr 是延期任务写入错误；失败时收回报价再转人工。
	if enqueueErr := c.deferTaskWithError(saveCtx, retryTask, time.Now().UTC().Add(aiQuantityRetryDelay).Unix(), errorString(cause)); enqueueErr != nil {
		// resumeErr 是收回报价的错误。
		_, resumeErr := c.store.AIReply.ResumeDeferredQuote(saveCtx, task.AccountID, task.OrderID)
		return c.rejectQuoteWithoutQuantity(ctx, task, quoteID, errors.Join(cause, enqueueErr, resumeErr))
	}
	c.logger.Info("查询订单购买数量暂时失败，稍后重试一次", "account", task.AccountID, "order_id", task.OrderID, "quote_id", quoteID, "err", cause)
	return errAIPricingDeferred
}

// retryAIPricing 继续等待数量的报价；enabled 为 false 表示商家期间关闭了 AI 自动改价，此时只收口不改价。
// 订单已离开待付款阶段同样不改价。没有等待中的报价说明已处理过，直接结束。
func (c *Center) retryAIPricing(ctx context.Context, task Task, enabled bool) error {
	// quote、resumeErr 是重新领取的报价及数据库错误。
	quote, resumeErr := c.store.AIReply.ResumeDeferredQuote(ctx, task.AccountID, task.OrderID)
	if resumeErr != nil {
		return fmt.Errorf("恢复等待购买数量的 AI 报价: %w", resumeErr)
	}
	if quote == nil {
		return nil
	}
	// reason 非空表示不应再改价的原因。
	reason := ""
	if !enabled {
		reason = "AI 自动改价已关闭，未执行改价"
	} else {
		// order、orderErr 是本地订单事实；读取失败时按仍待付款处理，由平台改价接口最终校验。
		order, orderErr := c.store.Orders.Get(ctx, task.OrderID)
		if orderErr == nil && order != nil && (paidDeliveryBlockedReason(order) != "" || db.NormalizeOrderStatus(strings.TrimSpace(order.OrderStatus)) == "pending_ship") {
			reason = "订单已不在待付款阶段，未执行 AI 自动改价"
		}
	}
	if reason == "" {
		return c.applyAIPricingQuote(ctx, task, quote)
	}
	c.logger.Info(reason, "account", task.AccountID, "order_id", task.OrderID, "quote_id", quote.ID)
	// finishErr 是报价终态保存错误。
	if finishErr := c.store.AIReply.FinishQuote(ctx, quote.ID, "failed", reason); finishErr != nil {
		return fmt.Errorf("保存 AI 报价改价状态: %w", finishErr)
	}
	return nil
}
