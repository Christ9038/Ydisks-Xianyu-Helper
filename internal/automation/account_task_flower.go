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

// flowerFailurePlan 按求花失败 err 的分类决定运行记录原因与下一次自动执行时间；message 是原始失败原因，now 是当前时间。
//   - 会话失效、Token 耗尽、风控：平台未处理该请求，10 分钟后可重试（调用方同时中止本批次并登记阻断）。
//   - 平台业务拒绝：买家不会收到卡片，但可能只是确认收货后订单状态尚未同步，1 小时后只再试一次；
//     原因带 db.FlowerRejectedPrefix，候选查询在第二次拒绝后不再返回该订单。
//   - 其余（网络超时、响应无法解析、平台系统错误、未确认成功）：平台可能已发出卡片，结果不确定，
//     为避免重复打扰买家按永久失败收口，不再自动重试。
func flowerFailurePlan(err error, message string, now time.Time) (string, int64) {
	switch {
	case mtop.IsSessionExpiredErr(err) || mtop.IsMTopTokenExpiredErr(err) || mtop.IsRiskVerificationErr(err):
		return message, now.Add(10 * time.Minute).Unix()
	case mtop.IsRequireFlowerRejectedErr(err):
		return db.FlowerRejectedPrefix + ": " + message, now.Add(autoFlowerRejectedRetryDelay).Unix()
	default:
		return db.NoRetryErrorPrefix + ": 求花结果不确定，为避免重复打扰买家不再自动重试：" + message, 0
	}
}

// runAutoFlower 为本地已确认收货（WebSocket 事实）且在求花窗口内的订单向买家索要小红花，每单最多成功一次。
// 它只读取本地候选，不扫描远端列表；单轮最多 autoFlowerBatchLimit 单，每单一次后台节流请求。
// 失败按 flowerFailurePlan 分类收口：业务拒绝最多再试一次，结果不确定时不自动重试；Session 失效、Token 耗尽或风控立即中止本批次。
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
		if ctx.Err() != nil {
			return summary, fmt.Errorf("%w: %w", errAccountTaskInterrupted, ctx.Err())
		}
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
			_, persistErr := c.persistResponseCookie(ctx, settings.CookieID, current, "", &credential)
			// 服务停止时仍在节流排队的请求确定没有发出，可以安全重领；已发出的请求结果不确定，仍按下方规则不再重试。
			if errors.Is(flowerErr, mtop.ErrRequestNotSent) {
				return summary, errors.Join(c.interruptOrderTask(ctx, runKey), persistErr)
			}
			// message 是写入运行记录的非敏感失败原因。
			message := errorString(flowerErr)
			if result != nil && result.Message != "" {
				message = result.Message
			}
			// message、retryAt 是按失败分类决定的运行记录原因与下一次自动执行时间。
			message, retryAt := flowerFailurePlan(flowerErr, message, time.Now().UTC())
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
		updatedCookies, cookieErr := c.persistResponseCookie(ctx, settings.CookieID, current, result.UpdatedCookies, &credential)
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
