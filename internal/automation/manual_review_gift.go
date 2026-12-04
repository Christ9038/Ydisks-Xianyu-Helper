package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"xianyu-go/internal/db"
)

// ManualReviewGift 对已存在订单手动补触发评价赠品，复用买家评价规则但隔离人工与自动运行的幂等键。
// 用于平台未推送 BUYER_RATE_SELLER、或本地未记录 buyer_reviewed_at 时由卖家确认后补发赠品。
func (c *Center) ManualReviewGift(ctx context.Context, order *db.Order) (sent int, giftErr error) {
	defer func() {
		if c == nil || c.logger == nil || order == nil {
			return
		}
		if giftErr == nil {
			c.logger.Info("手动评价赠品成功", "account", order.CookieID, "order_id", order.OrderID, "sent_count", sent)
			return
		}
		c.logger.Warn("手动评价赠品失败", "account", order.CookieID, "order_id", order.OrderID, "sent_count", sent, "err", giftErr)
	}()
	// task、taskErr 保存校验后的人工评价赠品任务及其失败原因。
	task, taskErr := c.prepareManualReviewGiftTask(ctx, order)
	if taskErr != nil {
		return 0, taskErr
	}
	// markErr 保存补记买家评价时间失败原因；人工确认评价后必须写入，避免求评价调度继续打扰买家。
	if markErr := c.store.Automation.MarkOrderEventTime(ctx, task.OrderID, "buyer_reviewed_at"); markErr != nil {
		return 0, fmt.Errorf("记录买家评价时间: %w", markErr)
	}
	// manualTriggerKey 与自动评价事件使用不同幂等键，避免空自动运行阻断人工补发，同时仍可按触发类型查重成功记录。
	manualTriggerKey := buildManualReviewGiftTriggerKey(task)
	// handled、sent、priorErr 分别表示历史运行是否已处理请求、已发送数量及处理失败原因。
	handled, sent, priorErr := c.handlePriorManualReviewGift(ctx, task, manualTriggerKey)
	if priorErr != nil || handled {
		return sent, priorErr
	}
	return c.executeManualReviewGiftRules(ctx, task, manualTriggerKey)
}

// prepareManualReviewGiftTask 校验人工评价赠品输入、账号状态并补齐订单详情，返回可执行的买家评价任务。
func (c *Center) prepareManualReviewGiftTask(ctx context.Context, order *db.Order) (Task, error) {
	if c == nil || c.store == nil || order == nil {
		return Task{}, fmt.Errorf("自动化中心未初始化或订单为空")
	}
	if strings.TrimSpace(order.OrderID) == "" {
		return Task{}, fmt.Errorf("订单缺少订单ID")
	}
	// paused、until、pauseErr 保存账号暂停状态、恢复时间和查询错误。
	paused, until, pauseErr := c.store.Cookies.IsPaused(ctx, order.CookieID)
	if pauseErr != nil {
		return Task{}, fmt.Errorf("读取账号暂停状态: %w", pauseErr)
	}
	if paused {
		return Task{}, fmt.Errorf("账号暂停处理中，恢复时间 %d", until)
	}
	// enabled、statusErr 保存账号启用状态和查询错误，停用账号不得消耗卡密。
	enabled, statusErr := c.store.Cookies.Status(ctx, order.CookieID)
	if statusErr != nil {
		return Task{}, fmt.Errorf("读取账号启用状态: %w", statusErr)
	}
	if !enabled {
		return Task{}, fmt.Errorf("账号已停用，无法执行评价赠品")
	}
	if strings.TrimSpace(order.CookieID) == "" {
		return Task{}, fmt.Errorf("订单缺少账号ID")
	}
	if strings.TrimSpace(order.ItemID) == "" {
		return Task{}, fmt.Errorf("订单缺少商品ID，无法匹配自动化规则")
	}
	if strings.TrimSpace(order.ChatID) == "" || strings.TrimSpace(order.BuyerID) == "" {
		return Task{}, fmt.Errorf("订单缺少 chat_id 或 buyer_id，无法发送赠品")
	}
	// task 保存由订单事实构成的人工买家评价任务。
	task := Task{
		Source:      "manual",
		AccountID:   order.CookieID,
		OrderRole:   OrderRoleSeller,
		TriggerType: TriggerBuyerReviewed,
		ChatID:      order.ChatID,
		OrderID:     order.OrderID,
		ItemID:      order.ItemID,
		BuyerID:     order.BuyerID,
		SpecName:    order.SpecName,
		SpecValue:   order.SpecValue,
		Quantity:    order.Quantity,
		Amount:      order.Amount,
		OrderStatus: order.OrderStatus,
		IsBargain:   order.IsBargain != 0,
		Raw:         map[string]any{"manual": true},
	}
	// preparedTask、prepareErr 保存订单详情补全后的任务和失败原因。
	preparedTask, prepareErr := c.prepareTask(ctx, task)
	if prepareErr != nil {
		return Task{}, prepareErr
	}
	return preparedTask, nil
}

// handlePriorManualReviewGift 根据同订单最近评价赠品运行决定继续全新执行或安全拒绝。
// handled 为 true 时 sent 和 err 已是本次人工请求的最终结果。
func (c *Center) handlePriorManualReviewGift(ctx context.Context, task Task, manualTriggerKey string) (handled bool, sent int, err error) {
	// priorRun、priorErr 保存同订单既有自动或人工评价赠品运行及读取失败原因。
	priorRun, priorErr := c.store.Automation.GetLatestOrderRunByTrigger(ctx, task.AccountID, task.OrderID, TriggerBuyerReviewed)
	if priorErr != nil {
		if errors.Is(priorErr, db.ErrNotFound) {
			return false, 0, nil
		}
		return true, 0, priorErr
	}
	if priorRun.TriggerKey == manualTriggerKey {
		return c.handleExistingManualReviewGift(ctx, task, priorRun)
	}
	if priorRun.Status == "running" {
		return true, 0, fmt.Errorf("该订单的评价赠品仍在执行，请等待其结束后再人工补发")
	}
	if priorRun.Status == "success" {
		return true, 0, fmt.Errorf("该订单已成功发送评价赠品，请勿重复补发")
	}
	if strings.HasPrefix(priorRun.ErrorMessage, db.NoRetryErrorPrefix) {
		return true, 0, fmt.Errorf("该订单此前向卡密接口请求的结果不确定，已停止自动补发以避免重复扣费，请先在自动化异常中核对")
	}
	if priorRun.DeliveryProof.RefillPending {
		return true, 0, fmt.Errorf("上次补取卡密结果未可靠保存，已禁止再次取卡，请先人工核对")
	}
	if deliveryProofPresent(priorRun.DeliveryProof) {
		if priorRun.Status == "failed" || priorRun.Status == "needs_review" {
			// sent、replayErr 保存已原子领取快照的补发数量和补发失败原因。
			sent, replayErr := c.claimAndReplayDeliveryProof(ctx, task, priorRun)
			return true, sent, replayErr
		}
	}
	if priorRun.Status == "needs_review" || priorRun.SentCount > 0 {
		return true, 0, fmt.Errorf("该订单此前评价赠品结果不确定且没有可安全重发的内容快照，请先在自动化异常中核对")
	}
	// 历史上失败且零发送的自动运行不阻断独立的人工幂等键重新匹配规则。
	return false, 0, nil
}

// handleExistingManualReviewGift 处理同一人工幂等键的运行，禁止已完成或运行中的请求再次领卡。
func (c *Center) handleExistingManualReviewGift(ctx context.Context, task Task, run *db.AutomationRun) (handled bool, sent int, err error) {
	if run.Status == "running" {
		return true, 0, fmt.Errorf("该订单的人工评价赠品正在执行，请勿重复提交")
	}
	if run.Status == "failed" || run.Status == "needs_review" {
		if run.DeliveryProof.RefillPending {
			return true, 0, fmt.Errorf("上次补取卡密结果未可靠保存，已禁止再次取卡，请先人工核对")
		}
		if deliveryProofPresent(run.DeliveryProof) {
			// sent、replayErr 保存已原子领取的人工运行快照补发数量和失败原因。
			sent, replayErr := c.claimAndReplayDeliveryProof(ctx, task, run)
			return true, sent, replayErr
		}
		if run.Status == "failed" && run.SentCount == 0 {
			return true, 0, fmt.Errorf("上次人工评价赠品尚未发送任何内容，正在等待安全重试；请稍后重新发起补发")
		}
		return true, 0, fmt.Errorf("上次人工评价赠品结果不确定且没有可安全重发的内容快照，请先在自动化异常中核对")
	}
	return true, 0, fmt.Errorf("该订单已完成评价赠品发送")
}

// executeManualReviewGiftRules 匹配买家评价规则并执行第一个可发送动作的规则，未命中时返回明确错误。
func (c *Center) executeManualReviewGiftRules(ctx context.Context, task Task, manualTriggerKey string) (int, error) {
	// rules、matchErr 保存与订单匹配的评价赠品规则和查询错误。
	rules, matchErr := c.rules.match(ctx, task)
	if matchErr != nil {
		return 0, matchErr
	}
	if len(rules) == 0 {
		return 0, fmt.Errorf("未匹配到评价后发送赠品规则")
	}
	// rule 保存当前候选评价赠品规则。
	for _, rule := range rules {
		// candidateTask 固化当前规则的全商品授权，供规格过滤和人工运行快照共同使用。
		candidateTask := task
		candidateTask.AllowAllItems = ruleAllowsAllItems(rule, candidateTask.TriggerType)
		// planned 保存清除延迟后的即时动作计划；空计划表示规则无可发送动作。
		planned := c.planner.plan(candidateTask, c.planner.immediateManualActions(rule.Actions))
		if len(planned) == 0 {
			continue
		}
		// sent、executeErr 保存当前规则的发送数量和执行失败原因，首个有效规则即结束人工流程。
		sent, executeErr := c.executeManualReviewGiftRule(ctx, candidateTask, rule, planned, manualTriggerKey)
		if executeErr != nil || sent > 0 {
			return sent, executeErr
		}
	}
	return 0, fmt.Errorf("未匹配到可发送的评价赠品动作")
}

// executeManualReviewGiftRule 为一个已匹配的规则创建人工运行、执行即时动作并原子收口运行状态。
func (c *Center) executeManualReviewGiftRule(ctx context.Context, task Task, rule db.AutomationRule, planned []db.AutomationAction, manualTriggerKey string) (int, error) {
	// plannedTask 保存仅含人工即时动作的任务副本。
	plannedTask := task
	plannedTask.AllowAllItems = ruleAllowsAllItems(rule, plannedTask.TriggerType)
	plannedTask.ActionPlan = planned
	// rawTask 保存脱敏后的任务快照，禁止把 Cookie 写入运行原文。
	rawTask := plannedTask
	rawTask.CookieStr = ""
	// rawJSON 是脱敏任务序列化结果；marshalErr 是序列化失败原因，失败时不能创建可执行运行。
	rawJSON, marshalErr := json.Marshal(rawTask)
	if marshalErr != nil {
		return 0, fmt.Errorf("保存评价赠品运行快照: %w", marshalErr)
	}
	// runID、started、startErr 保存创建或占用人工运行的结果。
	runID, started, startErr := c.store.Automation.TryStartRun(ctx, db.AutomationRun{
		RuleID: rule.ID, CookieID: plannedTask.AccountID, ItemID: plannedTask.ItemID, OrderID: plannedTask.OrderID,
		BuyerID: plannedTask.BuyerID, ChatID: plannedTask.ChatID, TriggerType: TriggerBuyerReviewed, TriggerKey: manualTriggerKey,
		RawEventJSON: string(rawJSON), LeaseExpiresAt: time.Now().UTC().Add(5 * time.Minute).Unix(),
	})
	if startErr != nil {
		return 0, startErr
	}
	if !started {
		// existingRun、existingErr 保存本规则的人工幂等运行及其读取失败原因。
		existingRun, existingErr := c.store.Automation.GetRunByRuleAndTrigger(ctx, rule.ID, manualTriggerKey)
		if errors.Is(existingErr, db.ErrNotFound) {
			return 0, fmt.Errorf("该订单已有另一条评价赠品运行，已拒绝重复发送，请先在自动化异常中核对")
		}
		if existingErr != nil {
			return 0, existingErr
		}
		// sent、handlingErr 保存已有人工运行的快照补发数量和处理失败原因。
		_, sent, handlingErr := c.handleExistingManualReviewGift(ctx, plannedTask, existingRun)
		return sent, handlingErr
	}
	// run、runErr 保存刚创建运行的可比较代次及读取失败原因。
	run, runErr := c.store.Automation.GetRun(ctx, runID)
	if runErr != nil {
		return 0, runErr
	}
	// sent、deferred、executeErr 保存运行执行的发送数量、延迟标志和动作失败原因。
	sent, deferred, executeErr := c.executeRunActions(ctx, plannedTask, rule.ID, run, plannedTask.ActionPlan, true)
	if deferred {
		return sent, errors.New("手动评价赠品不应进入延迟队列")
	}
	if errors.Is(executeErr, errAutomationNeedsReview) {
		return sent, executeErr
	}
	return sent, c.finishManualDeliveryRun(runID, run.AttemptCount, sent, executeErr)
}

// buildManualReviewGiftTriggerKey 为人工评价赠品生成独立且稳定的幂等键。
func buildManualReviewGiftTriggerKey(task Task) string {
	if task.OrderID == "" {
		return ""
	}
	return "manual_review_gift:" + task.OrderID
}
