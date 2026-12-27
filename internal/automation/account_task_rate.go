package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// runAutoRate 只消费 WebSocket 已确认收货的本地完成订单；它不会以远端 MTOP 列表扫描发现候选订单。
func (c *accountTaskCoordinator) runAutoRate(ctx context.Context, settings db.AccountTaskSettings) (AccountTaskSummary, error) {
	// summary 用于本次流程后续判断的summary
	summary := AccountTaskSummary{TaskType: TaskAutoRate}
	if c.repository == nil {
		return summary, fmt.Errorf("账号任务存储未初始化")
	}
	// orderIDs、err 保存本地买家已确认收货候选订单及读取错误；该读取不触达闲鱼平台。
	orderIDs, err := c.repository.DueAutoRateOrderIDs(ctx, settings.CookieID, autoRateBatchLimit)
	if err != nil {
		return summary, fmt.Errorf("读取本地已评价订单: %w", err)
	}
	summary.Found = len(orderIDs)
	if len(orderIDs) == 0 {
		// err 保存本地候选为空时写入扫描时间的错误。
		if err := c.repository.MarkRateScan(ctx, settings.CookieID, time.Now().UTC().Unix()); err != nil {
			return summary, fmt.Errorf("保存自动评价本地扫描时间: %w", err)
		}
		return summary, nil
	}
	if c.client() == nil {
		return summary, fmt.Errorf("自动评价客户端未初始化")
	}
	// roundStarted 是本轮开始时刻，用于与评价赠品时间线对照耗时。
	roundStarted := time.Now()
	c.logger.Info("自动评价本轮开始", "account", settings.CookieID, "candidates", len(orderIDs))
	defer func() {
		c.logger.Info("自动评价本轮结束", "account", settings.CookieID, "success", summary.Success, "failed", summary.Failed,
			"skipped", summary.Skipped, "duration", time.Since(roundStarted).Round(time.Millisecond))
	}()
	// credential、err 保存仅在存在本地候选订单时才读取的 Cookie 会话及其读取错误。
	credential, err := c.openAccountTaskCredentialSession(ctx, settings.CookieID)
	if err != nil {
		return summary, err
	}
	// current 保存本轮任务当前可继续使用的扁平 Cookie。
	current := credential.cookieValue
	// orderID 表示当前由买家确认收货 WebSocket 确认、可执行评价动作的订单。
	for _, orderID := range orderIDs {
		if ctx.Err() != nil {
			return summary, fmt.Errorf("%w: %w", errAccountTaskInterrupted, ctx.Err())
		}
		// runKey 用于本次流程后续判断的运行Key
		runKey := "rate:" + settings.CookieID + ":" + orderID
		// claimed、err 用于本次流程后续判断的claimed、err
		claimed, err := c.repository.ClaimRun(ctx, db.AccountTaskRun{RunKey: runKey, CookieID: settings.CookieID,
			TaskType: TaskAutoRate, TargetID: orderID}, time.Now().UTC().Unix())
		if err != nil {
			return summary, err
		}
		if !claimed {
			summary.Skipped++
			continue
		}
		// result、rateErr 用于本次流程后续判断的result、rateErr
		result, rateErr := c.client().RateBuyer(credential.requestContext, current, orderID, settings.RateContent)
		// alreadyRated 表示平台明确回答订单已评价；评价目标已达成，按成功收口，不再重试也不计为失败。
		alreadyRated := rateErr != nil && mtop.IsRateAlreadyRatedErr(rateErr)
		if !alreadyRated && (rateErr != nil || result == nil || !result.Success) {
			// persistErr 保存动作失败前已收到的响应 Cookie，避免平台已轮换凭证却被错误路径丢弃。
			_, persistErr := c.persistResponseCookie(ctx, settings.CookieID, current, "", &credential)
			// 服务停止导致的取消：重复评价会被平台回答“已评价”并按成功收口，因此可以安全重领。
			if ctx.Err() != nil && !stopsTaskBatch(rateErr) {
				return summary, errors.Join(c.interruptOrderTask(ctx, runKey), persistErr)
			}
			// message 用于本次流程后续判断的消息
			message := errorString(rateErr)
			if result != nil && result.Message != "" {
				message = result.Message
			}
			// retryAt 保存失败运行记录的下一次自动执行时间；超过评价期限的订单属于永久失败，必须保持为零并排除后续抢占。
			retryAt := time.Now().UTC().Add(10 * time.Minute).Unix()
			if mtop.IsRateOrderExpiredErr(rateErr) || mtop.IsRateOrderNotRateableErr(rateErr) {
				message = db.NoRetryErrorPrefix + ": " + message
				retryAt = 0
			}
			// finishErr 保存失败结果的落库错误；失败时隔离运行记录，避免错误状态不明导致重放。
			finishErr := c.finishAccountTaskRun(ctx, runKey, "failed", 0, 1, message, retryAt)
			if finishErr != nil {
				return summary, errors.Join(rateErr, persistErr, finishErr)
			}
			summary.Failed++
			c.logAutoRateResult(ctx, settings.CookieID, orderID, "failed")
			if persistErr != nil {
				return summary, errors.Join(rateErr, persistErr)
			}
			// Token 内部刷新耗尽后停止当前批次，避免继续用失效签名请求其它订单；不触发账号续期。
			if mtop.IsSessionExpiredErr(rateErr) || mtop.IsMTopTokenExpiredErr(rateErr) || mtop.IsRiskVerificationErr(rateErr) {
				return summary, rateErr
			}
			continue
		}
		// updatedCookies 保存评价接口返回的最新 Cookie；cookieErr 表示动作成功后同步 Cookie 的落库错误。
		// responseCookies 是评价响应携带的最新 Cookie；已评价错误可能没有结果对象，此时为空。
		responseCookies := ""
		if result != nil {
			responseCookies = result.UpdatedCookies
		}
		// updatedCookies、cookieErr 分别保存合并后的最新 Cookie 及其落库错误。
		updatedCookies, cookieErr := c.persistResponseCookie(ctx, settings.CookieID, current, responseCookies, &credential)
		if cookieErr != nil {
			return summary, c.quarantineAccountTaskRun(ctx, runKey, summary.Success+1, summary.Failed, cookieErr)
		}
		current = updatedCookies
		// successMessage 仅在平台提示已评价时记录原因，便于运行记录区分真实评价与历史已评价。
		successMessage := ""
		if alreadyRated {
			successMessage = "平台显示订单已评价，无需重复评价"
		}
		// finishErr 保存评价成功结果的落库错误；失败时会把运行记录隔离为人工核对。
		finishErr := c.finishAccountTaskRun(ctx, runKey, "success", 1, 0, successMessage, 0)
		if finishErr != nil {
			return summary, finishErr
		}
		summary.Success++
		c.logAutoRateResult(ctx, settings.CookieID, orderID, "success")
	}
	// saveCtx、cancel 保证本轮订单全部完成后的扫描时间写入不受服务停止影响。
	saveCtx, cancel := newAccountTaskCompensationContext(ctx)
	defer cancel()
	// markErr 表示自动评价扫描时间写入失败；不能静默忽略，否则调度状态会永久滞后。
	markErr := c.repository.MarkRateScan(saveCtx, settings.CookieID, time.Now().UTC().Unix())
	if markErr != nil {
		return summary, fmt.Errorf("保存自动评价扫描时间: %w", markErr)
	}
	return summary, nil
}

// logAutoRateResult 记录单笔订单的自动评价结果及本地是否已收到买家评价，用于排查与评价赠品的先后关系。
func (c *accountTaskCoordinator) logAutoRateResult(ctx context.Context, accountID, orderID, result string) {
	// reviewed、err 表示本地是否已记录买家评价时间及读取错误；读取失败只影响日志字段。
	reviewed, err := c.repository.OrderBuyerReviewed(ctx, orderID)
	// state 是日志中的买家评价状态。
	state := "no"
	switch {
	case err != nil:
		state = "unknown"
	case reviewed:
		state = "yes"
	}
	c.logger.Info("自动评价订单处理完成", "account", accountID, "order_id", orderID, "status", result, "buyer_reviewed", state)
}
