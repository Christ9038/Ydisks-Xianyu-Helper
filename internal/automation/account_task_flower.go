package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

const (
	// autoFlowerBatchLimit 是单轮求花最多处理的订单数；每单一次后台节流（≥5 秒）的 MTOP 请求，
	// 保持很小以免账号任务阻塞分钟级调度中的求评价与恢复扫描，其余留待下一轮。
	autoFlowerBatchLimit = 5
	// autoFlowerRejectedRetryDelay 是平台业务拒绝求花后的重试退避时间。
	autoFlowerRejectedRetryDelay = time.Hour
)

// runAutoFlower 为本地已确认收货（WebSocket 事实）且在求花窗口内的订单向买家索要小红花，每单最多成功一次。
// 它只读取本地候选，不扫描远端列表；单轮最多 autoFlowerBatchLimit 单，每单一次后台节流请求。
// 平台业务拒绝（订单状态尚未同步、不可求花、已求过等）不会向买家发出任何卡片，因此按较长退避延后重试，
// 由账号任务共用的最大执行次数和求花窗口兜底收口；Session 失效、Token 耗尽或风控立即中止本批次。
func (c *accountTaskCoordinator) runAutoFlower(ctx context.Context, settings db.AccountTaskSettings) (AccountTaskSummary, error) {
	// summary 汇总本轮求花的候选、成功、失败和跳过数量。
	summary := AccountTaskSummary{TaskType: TaskAutoFlower}
	if c.repository == nil {
		return summary, fmt.Errorf("账号任务存储未初始化")
	}
	// orderIDs、err 保存本地近期已确认收货的求花候选及读取错误；该读取不触达闲鱼平台。
	orderIDs, err := c.repository.DueAutoFlowerOrderIDs(ctx, settings.CookieID, autoFlowerBatchLimit, time.Now().UTC())
	if err != nil {
		return summary, fmt.Errorf("读取本地求小红花候选订单: %w", err)
	}
	summary.Found = len(orderIDs)
	if len(orderIDs) == 0 {
		return summary, nil
	}
	if c.client() == nil {
		return summary, fmt.Errorf("自动求小红花客户端未初始化")
	}
	// credential、err 保存仅在存在候选订单时才读取的 Cookie 会话及其读取错误。
	credential, err := c.openAccountTaskCredentialSession(ctx, settings.CookieID)
	if err != nil {
		return summary, err
	}
	// current 保存本轮任务当前可继续使用的扁平 Cookie。
	current := credential.cookieValue
	// orderID 表示当前由买家确认收货 WebSocket 确认、可执行求花动作的订单。
	for _, orderID := range orderIDs {
		// runKey 是该订单求花运行记录的幂等键，保证同一订单只会成功求花一次。
		runKey := "flower:" + settings.CookieID + ":" + orderID
		// claimed、err 保存运行记录抢占结果及其错误。
		claimed, err := c.repository.ClaimRun(ctx, db.AccountTaskRun{RunKey: runKey, CookieID: settings.CookieID,
			TaskType: TaskAutoFlower, TargetID: orderID}, time.Now().UTC().Unix())
		if err != nil {
			return summary, err
		}
		if !claimed {
			summary.Skipped++
			continue
		}
		// result、flowerErr 保存平台求花结果及其错误。
		result, flowerErr := c.client().RequireFlower(credential.requestContext, current, orderID)
		if flowerErr != nil || result == nil || !result.Success {
			// persistErr 保存动作失败前已收到的响应 Cookie，避免平台已轮换凭证却被错误路径丢弃。
			_, persistErr := c.persistTaskCookieSession(ctx, settings.CookieID, current, "", &credential)
			// message 是写入运行记录的非敏感失败原因。
			message := errorString(flowerErr)
			if result != nil && result.Message != "" {
				message = result.Message
			}
			// retryAt 是失败运行的下一次自动执行时间；暂时性错误 10 分钟后重试。
			retryAt := time.Now().UTC().Add(10 * time.Minute).Unix()
			if mtop.IsRequireFlowerRejectedErr(flowerErr) {
				// 平台业务拒绝可能只是确认收货后订单状态尚未同步，不能永久放弃；拒绝不会打扰买家，
				// 但为避免反复请求同一明确拒绝，使用更长的退避，最终由最大执行次数与求花窗口收口。
				retryAt = time.Now().UTC().Add(autoFlowerRejectedRetryDelay).Unix()
			}
			// finishErr 保存失败结果的落库错误；失败时隔离运行记录，避免错误状态不明导致重放。
			finishErr := c.finishAccountTaskRun(ctx, runKey, "failed", 0, 1, message, retryAt)
			if finishErr != nil {
				return summary, errors.Join(flowerErr, persistErr, finishErr)
			}
			summary.Failed++
			if persistErr != nil {
				return summary, errors.Join(flowerErr, persistErr)
			}
			// 会话失效、Token 刷新耗尽或风控验证时立即停止当前批次，不再请求其余订单。
			if mtop.IsSessionExpiredErr(flowerErr) || mtop.IsMTopTokenExpiredErr(flowerErr) || mtop.IsRiskVerificationErr(flowerErr) {
				return summary, flowerErr
			}
			continue
		}
		// updatedCookies、cookieErr 分别保存合并求花响应后的最新 Cookie 及其落库错误。
		updatedCookies, cookieErr := c.persistTaskCookieSession(ctx, settings.CookieID, current, result.UpdatedCookies, &credential)
		if cookieErr != nil {
			return summary, c.quarantineAccountTaskRun(ctx, runKey, summary.Success+1, summary.Failed, cookieErr)
		}
		current = updatedCookies
		// finishErr 保存求花成功结果的落库错误；失败时会把运行记录隔离为人工核对，防止重复求花。
		finishErr := c.finishAccountTaskRun(ctx, runKey, "success", 1, 0, "", 0)
		if finishErr != nil {
			return summary, finishErr
		}
		summary.Success++
	}
	return summary, nil
}
