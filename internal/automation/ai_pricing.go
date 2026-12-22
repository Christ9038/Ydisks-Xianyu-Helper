package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"xianyu-go/internal/db"
)

// handleAIPricingMode 在订单创建事件中优先执行 AI 报价，并阻止互斥的固定价格规则继续运行。
func (c *Center) handleAIPricingMode(ctx context.Context, task Task) (bool, error) {
	if task.TriggerType != TriggerOrderCreated || c.store.AIReply == nil {
		return false, nil
	}
	// aiEnabled、autoAdjustEnabled 是账号的互斥议价模式和真实改价开关；modeErr 是读取错误。
	aiEnabled, autoAdjustEnabled, modeErr := c.store.AIReply.PricingMode(ctx, task.AccountID)
	if modeErr != nil {
		return false, fmt.Errorf("读取 AI 议价改价模式: %w", modeErr)
	}
	if isAIQuantityRetry(task) {
		return true, c.retryAIPricing(ctx, task, aiEnabled && autoAdjustEnabled)
	}
	if !aiEnabled {
		return false, nil
	}
	if !autoAdjustEnabled {
		c.logger.Debug("AI 议价已接管订单价格，但商家未开启真实自动改价", "account", task.AccountID, "order_id", task.OrderID)
		return true, nil
	}
	if task.OrderID == "" || task.ChatID == "" || task.BuyerID == "" || task.ItemID == "" {
		c.logger.Debug("订单事实不足，无法匹配 AI 报价", "account", task.AccountID, "order_id", task.OrderID)
		return true, nil
	}
	// quote 是与账号、买家、商品、会话和有效期匹配后原子领取的最新报价；claimErr 是领取错误。
	quote, claimErr := c.store.AIReply.ClaimPendingQuote(ctx, task.AccountID, task.ChatID, task.BuyerID, task.ItemID, task.OrderID, time.Now().UTC().Unix())
	if errors.Is(claimErr, db.ErrAIBargainQuoteAlreadyClaimed) {
		c.logger.Debug("订单已领取 AI 报价，忽略重复订单事件", "account", task.AccountID, "order_id", task.OrderID)
		return true, nil
	}
	if claimErr != nil {
		return true, fmt.Errorf("领取 AI 自动改价报价: %w", claimErr)
	}
	if quote == nil {
		c.logger.Debug("订单没有可用的 AI 有效报价，不执行改价", "account", task.AccountID, "order_id", task.OrderID, "item_id", task.ItemID)
		return true, nil
	}
	return true, c.applyAIPricingQuote(ctx, task, quote)
}

// applyAIPricingQuote 对已领取（processing）的 quote 确认购买数量、执行真实改价并收口报价状态；
// 返回 errAIPricingDeferred 表示已安排稍后重试，其余错误表示本次处理失败。
func (c *Center) applyAIPricingQuote(ctx context.Context, task Task, quote *db.AIBargainQuote) error {
	// targetPriceCents 是 AI 单件报价按已知购买数量折算后的订单目标总价。
	targetPriceCents := quote.PriceCents
	// quantity、quantityErr 是可靠的购买数量及取得失败原因；取不到时绝不能按单件改整单价格。
	quantity, quantityErr := c.resolvePricingQuantity(ctx, task)
	if quantityErr != nil {
		if !isAIQuantityRetry(task) && quantityErrRetryable(quantityErr) {
			return c.deferQuoteForQuantity(ctx, task, quote.ID, quantityErr)
		}
		return c.rejectQuoteWithoutQuantity(ctx, task, quote.ID, quantityErr)
	}
	if quantity > 1 {
		if quote.PriceCents > 100000000/int64(quantity) {
			// finishErr 是超出平台金额边界时把报价标记为明确失败的状态保存错误。
			finishErr := c.store.AIReply.FinishQuote(ctx, quote.ID, "failed", "AI 报价按订单数量折算后超出允许金额")
			if finishErr != nil {
				return finishErr
			}
			return fmt.Errorf("%w: AI 报价按订单数量折算后超出允许金额", errActionNotPerformed)
		}
		targetPriceCents *= int64(quantity)
	}
	// adjustErr 是复用凭证恢复、Cookie 合并、暂时性平台繁忙重试和不确定结果分类后的真实改价结果。
	adjustErr := c.actions.adjustOrderPriceWithRetry(ctx, task, targetPriceCents)
	// status、errorMessage 是报价执行终态及不含凭证明文的错误摘要。
	status, errorMessage := "adjusted", ""
	if adjustErr != nil {
		status, errorMessage = "failed", adjustErr.Error()
		// uncertain 表示请求可能已经被平台执行，禁止自动重试并交由人工核对。
		var uncertain *uncertainActionError
		if errors.As(adjustErr, &uncertain) {
			status = "needs_review"
		}
	}
	// finishErr 是报价状态持久化失败原因；远端成功后失败必须按结果未知上报。
	finishErr := c.store.AIReply.FinishQuote(ctx, quote.ID, status, errorMessage)
	if finishErr != nil {
		if adjustErr == nil {
			// 远端已改价但本地无法确认，必须提醒用户核对订单价格。
			c.notifyAIPricingNeedsReview(ctx, task, quote.ID, "闲鱼已完成 AI 报价改价，但本地状态保存失败，请核对订单价格")
			return uncertainAction(fmt.Errorf("闲鱼已完成 AI 报价改价，但本地状态保存失败: %w", finishErr))
		}
		if status == "needs_review" {
			c.notifyAIPricingNeedsReview(ctx, task, quote.ID, "AI 自动改价结果不确定且本地状态保存失败，请核对订单价格")
		}
		return errors.Join(adjustErr, fmt.Errorf("保存 AI 报价改价状态: %w", finishErr))
	}
	if status == "needs_review" {
		c.notifyAIPricingNeedsReview(ctx, task, quote.ID, "AI 自动改价结果不确定，平台可能已改价，请核对订单价格")
	}
	if adjustErr != nil {
		return adjustErr
	}
	c.logger.Info("AI 报价已自动应用到订单", "account", task.AccountID, "order_id", task.OrderID, "quote_id", quote.ID)
	return nil
}

// resolvePricingQuantity 返回 task 订单可靠的正整数购买数量：优先用本地事实，缺失时补取一次订单详情。
// 平台请求约束：只在已领取到有效报价时调用，每笔订单最多查询两次：首次一次，仅暂时性失败时由延期任务再查一次，
// 请求经订单详情协调器与账号节流器限速；遇风控直接返回错误；会话过期只由适配层续期后重试一次，此处不循环重试。
func (c *Center) resolvePricingQuantity(ctx context.Context, task Task) (int, error) {
	// quantity 是本地订单事实中的购买数量。
	if quantity := parsePositiveInt(task.Quantity); quantity > 0 {
		return quantity, nil
	}
	// fetcher 是构造期固定的订单详情查询器。
	fetcher := c.dependencies.fetcher
	if fetcher == nil {
		return 0, fmt.Errorf("%w: 订单详情查询未配置", errPricingQuantityUnavailable)
	}
	// detail、err 是平台订单详情及查询错误。
	detail, err := fetcher.FetchOrderDetail(ctx, task.AccountID, task.OrderID, task.ItemID, task.BuyerID, task.CookieStr)
	if err != nil {
		return 0, fmt.Errorf("查询订单购买数量: %w", err)
	}
	if detail == nil {
		return 0, fmt.Errorf("%w: 订单详情为空", errPricingQuantityUnavailable)
	}
	// quantity 是平台确认的购买数量。
	quantity := parsePositiveInt(detail.Quantity)
	if quantity <= 0 {
		return 0, fmt.Errorf("%w: 订单详情中的数量缺失或无法识别", errPricingQuantityUnavailable)
	}
	return quantity, nil
}

// rejectQuoteWithoutQuantity 把数量不可靠的报价 quoteID 收口为人工处理并通知卖家；cause 是取数失败原因，返回值保留其错误链。
// 收口使用独立短时上下文，避免事件取消后报价停留在处理中。
func (c *Center) rejectQuoteWithoutQuantity(ctx context.Context, task Task, quoteID int64, cause error) error {
	// finishCtx、cancel 是不受事件取消影响的收口预算。
	finishCtx, cancel := newAutomationRunCompensationContext(ctx)
	defer cancel()
	// resultErr 表示平台改价确定没有执行。
	resultErr := fmt.Errorf("%w: 无法确认订单购买数量，未执行 AI 自动改价: %w", errActionNotPerformed, cause)
	// finishErr 是报价终态保存错误。
	if finishErr := c.store.AIReply.FinishQuote(finishCtx, quoteID, "needs_review", "无法确认订单购买数量，未执行自动改价"); finishErr != nil {
		resultErr = errors.Join(resultErr, fmt.Errorf("保存 AI 报价改价状态: %w", finishErr))
	}
	c.notifyAIPricingNeedsReview(ctx, task, quoteID, "无法确认订单购买数量，未执行 AI 自动改价，请核对数量后手动改价")
	return resultErr
}

// notifyAIPricingNeedsReview 在 AI 自动改价结果无法确认时发送独立的人工处理通知；quoteID 构成稳定幂等键，重复事件不会重复告警。
// 通知使用独立的短时上下文，请求取消后仍能入队。
func (c *Center) notifyAIPricingNeedsReview(ctx context.Context, task Task, quoteID int64, reason string) {
	// notifyCtx 保证事件上下文取消后人工处理通知仍有独立的入队预算。
	notifyCtx, notifyCancel := newAutomationRunCompensationContext(ctx)
	defer notifyCancel()
	c.notifications.notifyManualIntervention(notifyCtx, task, "AI 自动改价", reason, fmt.Sprintf("manual-intervention:ai-pricing:%d", quoteID))
}
