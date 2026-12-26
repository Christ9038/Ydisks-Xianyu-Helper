package automation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/protocol"
)

// noteDeferredPlatformBlock 在延期任务返回平台阻断错误时登记跨扫描的账号级阻断；其他错误不处理。
// loginBefore 是执行前的登录态指纹：会话失效以它为准，执行中已成功续期的账号下一轮即可恢复；
// Token 失效以执行后的完整指纹为准，风控以执行后忽略签名令牌的指纹为准，且另须保持至少 accountTaskRiskMinHold，避免响应自带的 Cookie 轮换被当成用户已处理。
func (c *accountTaskCoordinator) noteDeferredPlatformBlock(ctx context.Context, accountID, loginBefore string, taskErr error) {
	if !isPlatformBlockErr(taskErr) {
		return
	}
	// block 是本次登记的阻断事实；指纹为空时由 ensureDeferredHoldBaseline 在后续检查中补记基准。
	block := accountTaskRiskBlock{blockedAt: time.Now()}
	// risk 表示本次阻断是平台风控。
	risk := mtop.IsRiskVerificationErr(taskErr)
	if risk {
		block.minHold = accountTaskRiskMinHold
	}
	if !risk && mtop.IsSessionExpiredErr(taskErr) {
		block.loginOnly, block.fingerprint = true, loginBefore
	} else {
		// after、afterErr 是执行后与解除判断同口径的凭证指纹及读取错误；读取失败时留空等待补记。
		after, afterErr := c.blockFingerprint(ctx, accountID, block)
		if afterErr == nil {
			block.fingerprint = after
		}
	}
	c.deferredBlocked.Store(accountID, block)
}

// settleDeferredHoldAfterManualRun 按手动执行结果处理延期任务的暂停：平台仍阻断时按新错误续记并沿用已通知标记，
// 本地已知会话失效时原样保留，其余情况视为用户确认恢复而解除。账号原本没有暂停时不新增登记。
func (c *accountTaskCoordinator) settleDeferredHoldAfterManualRun(ctx context.Context, accountID, loginBefore string, runErr error) {
	// stored、found 是执行前登记的阻断。
	stored, found := c.deferredBlocked.Load(accountID)
	if !found || errors.Is(runErr, errAccountTaskSessionInvalid) {
		return
	}
	if !isPlatformBlockErr(runErr) || errors.Is(runErr, errAccountTaskCredentialRenewed) {
		c.deferredBlocked.Delete(accountID)
		return
	}
	c.noteDeferredPlatformBlock(ctx, accountID, loginBefore, runErr)
	if stored.(accountTaskRiskBlock).notified {
		c.markDeferredHoldNotified(accountID)
	}
}

// markDeferredHoldNotified 标记账号当前阻断已通知；期间阻断被解除或重新登记时不改动。
func (c *accountTaskCoordinator) markDeferredHoldNotified(accountID string) {
	// stored、found 是当前阻断事实。
	stored, found := c.deferredBlocked.Load(accountID)
	if !found {
		return
	}
	// block 是带通知标记的副本。
	block := stored.(accountTaskRiskBlock)
	block.notified = true
	c.deferredBlocked.CompareAndSwap(accountID, stored, block)
}

// holdFingerprint 返回与阻断登记口径一致的当前凭证指纹；loginOnly 为 true 时只覆盖登录态 Cookie。
func (c *accountTaskCoordinator) holdFingerprint(ctx context.Context, accountID string, loginOnly bool) (string, error) {
	if !loginOnly {
		return c.accountCredentialFingerprint(ctx, accountID)
	}
	// data、err 是最小凭证视图及读取错误。
	data, err := c.repository.GetCookieRuntimeData(ctx, accountID)
	if err != nil {
		return "", err
	}
	return protocol.LoginEvidence(credentialState(data)), nil
}

// blockFingerprint 返回与 block 登记口径一致的当前凭证指纹；带最短保持时长的阻断是平台风控，使用忽略签名令牌的指纹。
func (c *accountTaskCoordinator) blockFingerprint(ctx context.Context, accountID string, block accountTaskRiskBlock) (string, error) {
	if block.minHold > 0 {
		return c.riskCredentialFingerprint(ctx, accountID)
	}
	return c.holdFingerprint(ctx, accountID, block.loginOnly)
}

// riskCredentialFingerprint 返回风控阻断使用的凭证指纹：违规扫描、订单查询等请求带来的签名令牌轮换不算凭证已更新。
func (c *accountTaskCoordinator) riskCredentialFingerprint(ctx context.Context, accountID string) (string, error) {
	// data、err 是最小凭证视图及读取错误。
	data, err := c.repository.GetCookieRuntimeData(ctx, accountID)
	if err != nil {
		return "", err
	}
	return protocol.RiskEvidence(credentialState(data)), nil
}

// credentialState 将数据库凭证视图转换为有效凭证比较使用的状态。
func credentialState(data db.CookieRuntimeData) protocol.CredentialState {
	return protocol.CredentialState{Value: data.Value, MetadataJSON: data.MetadataJSON, SessionRenewedAt: data.SessionRenewedAt, ManualUpdatedAt: data.ManualUpdatedAt}
}

// loginCredentialFingerprint 返回当前登录态指纹；读取失败返回空串，表示无法判断凭证变化。
func (c *accountTaskCoordinator) loginCredentialFingerprint(ctx context.Context, accountID string) string {
	// fingerprint、err 是当前指纹及读取错误。
	fingerprint, err := c.holdFingerprint(ctx, accountID, true)
	if err != nil {
		return ""
	}
	return fingerprint
}

// ensureDeferredHoldBaseline 为登记时未能读到凭证指纹的阻断补记基准；读取仍失败则保持为空。
// 补记只提供后续比较的基准，不解除阻断：此刻无法证明凭证已经更新。
func (c *accountTaskCoordinator) ensureDeferredHoldBaseline(ctx context.Context, accountID string) {
	// stored、found 是当前阻断事实。
	stored, found := c.deferredBlocked.Load(accountID)
	if !found {
		return
	}
	// block 是可修改的阻断副本。
	block := stored.(accountTaskRiskBlock)
	if block.fingerprint != "" {
		return
	}
	// current、err 是当前指纹及读取错误。
	current, err := c.blockFingerprint(ctx, accountID, block)
	if err != nil {
		return
	}
	block.fingerprint = current
	// 仅在期间没有重新登记或手动解除时写回，避免恢复已被用户解除的阻断。
	c.deferredBlocked.CompareAndSwap(accountID, stored, block)
}

// deferredAccountHeld 报告账号的延期任务是否仍须暂停；指纹读取失败时保持暂停并记录原因。
func (s *Scheduler) deferredAccountHeld(ctx context.Context, accountID string) bool {
	// 先补记缺失的指纹基准，否则用户更新凭证后也无法解除暂停。
	s.center.taskRunner.ensureDeferredHoldBaseline(ctx, accountID)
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
	if stored, found := s.center.taskRunner.deferredBlocked.Load(pending.CookieID); found && !stored.(accountTaskRiskBlock).notified {
		// key 是本次阻断的通知键，防止同时处理的多条任务重复入队。
		key := fmt.Sprintf("manual-intervention:deferred-hold:%s:%d", pending.CookieID, stored.(accountTaskRiskBlock).blockedAt.UnixNano())
		// notifyCtx、cancel 给通知入队独立的短时预算。
		notifyCtx, cancel := newAutomationRunCompensationContext(ctx)
		s.center.notifications.notifyManualIntervention(notifyCtx, Task{AccountID: pending.CookieID, TriggerType: pending.TriggerType}, "延期自动化任务暂停",
			"账号触发平台风控或登录失效，延期任务已全部暂停；请通过验证并更新 Cookie 或重新登录；更新后仍未恢复时，请在该账号的“自动评价与每日擦亮”中手动执行一次任务。急需发货的订单请手动处理", key)
		cancel()
		// 通知发送成功后 outbox 会删除去重键，因此由阻断记录自身保证只通知一次。
		s.center.taskRunner.markDeferredHoldNotified(pending.CookieID)
	}
	// releaseErr 是归还领取的错误。
	if releaseErr := s.center.store.Automation.ReleaseDeferredTask(ctx, pending.ID, pending.ClaimVersion, time.Now().UTC().Add(deferredHoldRecheck).Unix()); releaseErr != nil {
		s.center.logger.Warn("归还被阻断账号的延迟任务失败", "task_id", pending.ID, "account", pending.CookieID, "err", releaseErr)
		return fmt.Errorf("归还被阻断账号的延迟任务: %w", releaseErr)
	}
	return nil
}
