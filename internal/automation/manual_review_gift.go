package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"xianyu-go/internal/db"
)

var (
	// ErrReviewGiftAlreadyHandled 表示该订单的评价赠品已由评价事件或此前的人工补发处理过（成功、执行中、转人工核对或已取消），本次未执行任何动作。
	ErrReviewGiftAlreadyHandled = errors.New("该订单的评价赠品已发送、正在发送或已被取消，不会重复发送")
	// ErrReviewGiftRetryPending 表示上次评价赠品确定未发送，运行已交给恢复调度器按退避自动重试；人工补发不抢先执行。
	ErrReviewGiftRetryPending = errors.New("上次评价赠品发送失败，系统会自动重试，请在规则日志查看进度")
	// ErrReviewGiftNoRule 表示订单所属账号和商品没有启用的“评价后发送赠品”规则。
	ErrReviewGiftNoRule = errors.New("未匹配到启用的评价后发送赠品规则")
	// ErrReviewGiftNotEligible 表示订单或账号当前不满足补发前提，具体原因由包装信息说明。
	ErrReviewGiftNotEligible = errors.New("订单不满足补发评价赠品的条件")
)

// ManualReviewGiftResult 描述一次人工补发评价赠品的执行结果。
type ManualReviewGiftResult struct {
	// Started 是本次新建或重新领取运行的规则数量；已处理过或被并发请求抢先的规则不计入。
	Started int
	// Queued 表示至少一个规则的动作带有延迟，已写入延迟队列，稍后由调度器发送。
	Queued bool
}

// ManualReviewGift 在评价系统卡片丢失时，按用户确认对 order 执行一次“评价后发送赠品”规则。
// 它与 WebSocket 评价事件共用幂等键 buyer_reviewed:<订单号>：任一方先执行后，另一方都会被运行唯一键拦截，
// 因此同一订单同一规则最多发送一次。只写本地事实并通过既有聊天发送动作发出赠品，不调用 MTOP 接口。
func (c *Center) ManualReviewGift(ctx context.Context, order *db.Order) (result ManualReviewGiftResult, giftErr error) {
	defer func() {
		if c == nil || c.logger == nil || order == nil {
			return
		}
		if giftErr == nil {
			c.logger.Info("人工补发评价赠品已执行", "account", order.CookieID, "order_id", order.OrderID, "started", result.Started, "queued", result.Queued)
			return
		}
		c.logger.Warn("人工补发评价赠品未执行或失败", "account", order.CookieID, "order_id", order.OrderID, "err", giftErr)
	}()
	// task、taskErr 保存由订单事实构成的人工评价任务及前置校验失败原因。
	task, taskErr := c.prepareManualReviewGiftTask(ctx, order)
	if taskErr != nil {
		return ManualReviewGiftResult{}, taskErr
	}
	// rules、matchErr 保存与订单账号、商品匹配的评价赠品规则及查询错误。
	rules, matchErr := c.rules.match(ctx, task)
	if matchErr != nil {
		return ManualReviewGiftResult{}, matchErr
	}
	if len(rules) == 0 {
		c.audit.skipped(ctx, task, "人工补发评价赠品："+ErrReviewGiftNoRule.Error())
		return ManualReviewGiftResult{}, ErrReviewGiftNoRule
	}
	// pending、retrying、pendingErr 保存尚未处理过的规则、是否存在等待自动重试的失败运行及读取错误。
	pending, retrying, pendingErr := c.unhandledReviewGiftRules(ctx, task, rules)
	if pendingErr != nil {
		return ManualReviewGiftResult{}, pendingErr
	}
	if len(pending.rules) == 0 {
		if retrying {
			return ManualReviewGiftResult{}, ErrReviewGiftRetryPending
		}
		return ManualReviewGiftResult{}, ErrReviewGiftAlreadyHandled
	}
	// mismatch 是待执行规则没有适用于该订单规格的赠品时的原因；必须在写入评价时间之前返回，避免留下已处理的假象。
	mismatch := ""
	// eligible 是有适用赠品的规则。
	eligible := make([]db.AutomationRule, 0, len(pending.rules))
	// rule 是尚未处理过的评价赠品规则。
	for _, rule := range pending.rules {
		if reason := reviewGiftMismatchReason(task, rule); reason != "" { // reason 是当前规则没有适用赠品的原因。
			mismatch = reason
			continue
		}
		eligible = append(eligible, rule)
	}
	if len(eligible) == 0 {
		c.audit.skipped(ctx, task, "人工补发评价赠品："+mismatch)
		return ManualReviewGiftResult{}, fmt.Errorf("%w：%s", ErrReviewGiftNotEligible, mismatch)
	}
	pending.rules = eligible
	// recordErr 保存买家评价时间写入错误；订单已归属其他账号时拒绝执行。
	if recordErr := c.facts.record(ctx, task); recordErr != nil {
		if errors.Is(recordErr, db.ErrForbidden) {
			return ManualReviewGiftResult{}, fmt.Errorf("%w：订单已归属其他账号", ErrReviewGiftNotEligible)
		}
		return ManualReviewGiftResult{}, recordErr
	}
	// firstErr 保存第一个规则执行错误；其余规则仍继续执行，与评价事件的处理方式一致。
	var firstErr error
	// key 是评价事件与人工补发共用的幂等键，用于执行后核对本次是否真正取得运行。
	key := buildTriggerKey(task)
	// rule 是当前尚未处理过的评价赠品规则。
	for _, rule := range pending.rules {
		// executeErr 保存当前规则的执行结果；延迟动作入队按成功处理。
		executeErr := c.executeRule(ctx, task, rule)
		// started、startedErr 表示运行是否在本次调用中新建或重新领取；并发请求抢先时不计入。
		started, startedErr := c.reviewGiftRunStarted(ctx, rule.ID, key, pending.attempts[rule.ID])
		if startedErr != nil && firstErr == nil {
			firstErr = startedErr
		}
		if started {
			result.Started++
		}
		if errors.Is(executeErr, errAutomationDeferred) {
			result.Queued = true
			continue
		}
		if executeErr != nil && firstErr == nil {
			firstErr = executeErr
		}
	}
	if firstErr == nil && result.Started == 0 {
		return result, ErrReviewGiftAlreadyHandled
	}
	return result, firstErr
}

// reviewGiftRunStarted 判断 ruleID 在 key 上的运行代次是否高于执行前的 priorAttempt；运行不存在说明未取得执行权。
func (c *Center) reviewGiftRunStarted(ctx context.Context, ruleID int64, key string, priorAttempt int) (bool, error) {
	// run、readErr 保存执行后的运行快照及读取错误。
	run, readErr := c.store.Automation.GetRunByRuleAndTrigger(ctx, ruleID, key)
	if errors.Is(readErr, db.ErrNotFound) {
		return false, nil
	}
	if readErr != nil {
		return false, fmt.Errorf("读取评价赠品运行: %w", readErr)
	}
	return run != nil && run.AttemptCount > priorAttempt, nil
}

// prepareManualReviewGiftTask 校验订单与账号状态，返回人工评价赠品任务；不满足条件时返回包装 ErrReviewGiftNotEligible 的错误。
func (c *Center) prepareManualReviewGiftTask(ctx context.Context, order *db.Order) (Task, error) {
	if c == nil || c.store == nil || c.store.Automation == nil || c.store.Cookies == nil {
		return Task{}, errors.New("自动化中心未初始化")
	}
	if order == nil || strings.TrimSpace(order.OrderID) == "" || strings.TrimSpace(order.CookieID) == "" {
		return Task{}, fmt.Errorf("%w：订单缺少订单号或账号", ErrReviewGiftNotEligible)
	}
	// status 是归一后的订单状态；买家只能在确认收货后评价，系统已发货的订单兼容状态尚未同步的情况。
	status := db.NormalizeOrderStatus(strings.TrimSpace(order.OrderStatus))
	if status != "completed" && !order.SystemShipped {
		return Task{}, fmt.Errorf("%w：仅已完成或系统已发货的订单可以补发评价赠品", ErrReviewGiftNotEligible)
	}
	if strings.TrimSpace(order.ItemID) == "" {
		return Task{}, fmt.Errorf("%w：订单缺少商品ID，无法匹配规则", ErrReviewGiftNotEligible)
	}
	if strings.TrimSpace(order.ChatID) == "" || strings.TrimSpace(order.BuyerID) == "" {
		return Task{}, fmt.Errorf("%w：订单缺少会话或买家信息，无法发送赠品", ErrReviewGiftNotEligible)
	}
	// paused、until、pauseErr 保存账号暂停状态、恢复时间和查询错误。
	paused, until, pauseErr := c.store.Cookies.IsPaused(ctx, order.CookieID)
	if pauseErr != nil {
		return Task{}, fmt.Errorf("读取账号暂停状态: %w", pauseErr)
	}
	if paused {
		return Task{}, fmt.Errorf("%w：账号暂停处理中，恢复时间 %d", ErrReviewGiftNotEligible, until)
	}
	// enabled、statusErr 保存账号启用状态和查询错误。
	enabled, statusErr := c.store.Cookies.Status(ctx, order.CookieID)
	if statusErr != nil {
		return Task{}, fmt.Errorf("读取账号启用状态: %w", statusErr)
	}
	if !enabled {
		return Task{}, fmt.Errorf("%w：账号已停用", ErrReviewGiftNotEligible)
	}
	return Task{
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
		Raw:         map[string]any{"manual": true},
	}, nil
}

// reviewGiftPending 保存仍需人工补发执行的规则及其执行前的运行代次。
type reviewGiftPending struct {
	// rules 是尚无运行或运行已取消的规则。
	rules []db.AutomationRule
	// attempts 按规则 ID 保存执行前的运行代次，没有运行时为 0。
	attempts map[int64]int
}

// unhandledReviewGiftRules 返回 rules 中尚未对该订单评价事件产生有效运行的规则；retrying 表示存在等待自动重试的失败运行。
// 成功、执行中和转人工核对的运行视为已处理；失败运行由恢复调度器按退避重试，人工补发不抢先执行，避免重复发送。
func (c *Center) unhandledReviewGiftRules(ctx context.Context, task Task, rules []db.AutomationRule) (pending reviewGiftPending, retrying bool, err error) {
	// key 是评价事件与人工补发共用的幂等键。
	key := buildTriggerKey(task)
	pending.attempts = make(map[int64]int, len(rules))
	// rule 是当前核对的评价赠品规则。
	for _, rule := range rules {
		// run、readErr 保存同一规则同一订单的既有评价运行及读取错误。
		run, readErr := c.store.Automation.GetRunByRuleAndTrigger(ctx, rule.ID, key)
		if errors.Is(readErr, db.ErrNotFound) || (readErr == nil && run == nil) {
			pending.rules = append(pending.rules, rule)
			continue
		}
		if readErr != nil {
			return reviewGiftPending{}, false, fmt.Errorf("读取评价赠品运行: %w", readErr)
		}
		switch run.Status {
		case "success", "running", "needs_review":
			continue
		case "failed":
			retrying = true
			continue
		}
		pending.rules = append(pending.rules, rule)
		pending.attempts[rule.ID] = run.AttemptCount
	}
	return pending, retrying, nil
}
