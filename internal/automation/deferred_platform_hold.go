package automation

import (
	"context"
	"fmt"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// noteDeferredPlatformBlock 在延期任务返回平台阻断错误时登记跨扫描的账号级阻断；其他错误不处理。
// fingerprintBefore 是执行前的凭证指纹：会话类失效以它为准，执行中已成功续期的账号下一轮即可恢复；
// 风控以执行后的指纹为准并保持至少 accountTaskRiskMinHold，避免平台响应自带的 Cookie 轮换被当成用户已处理。
func (c *accountTaskCoordinator) noteDeferredPlatformBlock(ctx context.Context, accountID, fingerprintBefore string, taskErr error) {
	if !isPlatformBlockErr(taskErr) {
		return
	}
	// block 是本次登记的阻断事实，指纹为空时只能由手动执行任务或重启解除。
	block := accountTaskRiskBlock{fingerprint: fingerprintBefore, blockedAt: time.Now()}
	if mtop.IsRiskVerificationErr(taskErr) {
		block.minHold = accountTaskRiskMinHold
		// after、afterErr 是执行后的凭证指纹及读取错误；不可读时保持阻断。
		after, afterErr := c.accountCredentialFingerprint(ctx, accountID)
		if afterErr != nil {
			after = ""
		}
		block.fingerprint = after
	}
	c.deferredBlocked.Store(accountID, block)
}

// deferredCredentialFingerprint 返回执行延期任务前的凭证指纹；读取失败返回空串，表示无法判断凭证变化。
func (c *accountTaskCoordinator) deferredCredentialFingerprint(ctx context.Context, accountID string) string {
	// fingerprint、err 是当前指纹及读取错误。
	fingerprint, err := c.accountCredentialFingerprint(ctx, accountID)
	if err != nil {
		return ""
	}
	return fingerprint
}

// deferredAccountHeld 报告账号的延期任务是否仍须暂停；指纹读取失败时保持暂停并记录原因。
func (s *Scheduler) deferredAccountHeld(ctx context.Context, accountID string) bool {
	// held、err 是阻断判定及凭证读取错误。
	held, err := s.center.taskRunner.platformHoldActive(ctx, &s.center.taskRunner.deferredBlocked, accountID)
	if err != nil {
		s.center.logger.Warn("无法确认账号凭证是否更新，延期任务保持暂停", "account", accountID, "err", err)
	}
	return held
}

// releaseHeldDeferredTask 归还一条因账号被平台阻断而未执行的任务，并为同一次阻断通知用户一次；不请求平台。
// 返回归还失败的错误；失败时任务会在租约到期后重新领取或由清扫转人工，不会丢失。
func (s *Scheduler) releaseHeldDeferredTask(ctx context.Context, pending db.DeferredAutomationTask) error {
	s.center.logger.Info("账号被平台阻断，延期任务暂停执行", "task_id", pending.ID, "account", pending.CookieID)
	// stored、found 是当前阻断事实，其登记时间构成同一次阻断共享的通知键。
	if stored, found := s.center.taskRunner.deferredBlocked.Load(pending.CookieID); found {
		// key 保证同一次阻断无论暂停多少任务、扫描多少轮都只通知一次。
		key := fmt.Sprintf("manual-intervention:deferred-hold:%s:%d", pending.CookieID, stored.(accountTaskRiskBlock).blockedAt.UnixNano())
		// notifyCtx、cancel 给通知入队独立的短时预算。
		notifyCtx, cancel := newAutomationRunCompensationContext(ctx)
		s.center.notifications.notifyManualIntervention(notifyCtx, Task{AccountID: pending.CookieID, TriggerType: pending.TriggerType}, "延期自动化任务暂停",
			"账号触发平台风控或登录失效，延期任务已全部暂停；请通过验证并更新 Cookie 或重新登录，急需发货的订单请手动处理", key)
		cancel()
	}
	// releaseErr 是归还领取的错误。
	if releaseErr := s.center.store.Automation.ReleaseDeferredTask(ctx, pending.ID, pending.ClaimVersion, time.Now().UTC().Add(deferredHoldRecheck).Unix()); releaseErr != nil {
		s.center.logger.Warn("归还被阻断账号的延迟任务失败", "task_id", pending.ID, "account", pending.CookieID, "err", releaseErr)
		return fmt.Errorf("归还被阻断账号的延迟任务: %w", releaseErr)
	}
	return nil
}
