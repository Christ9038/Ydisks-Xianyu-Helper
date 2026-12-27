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
// startedAt 是任务开始时间，之后完成的登录不计入基准：会话失效时期间完成的续期同样算恢复，下一轮即可执行。
// 风控另须保持至少 accountTaskRiskMinHold；规则动作会在续期后用新凭证重试，因此风控以执行后的续期时间为基准，期间的续期不算新证据。
// Token 失效以执行后的完整指纹为准，避免响应自带的 Cookie 轮换被当成用户已处理。
func (c *accountTaskCoordinator) noteDeferredPlatformBlock(ctx context.Context, accountID string, startedAt time.Time, taskErr error) {
	c.registerDeferredBlock(ctx, accountID, startedAt, "", taskErr)
}

// registerDeferredBlock 登记延期任务阻断；riskBaseline 非空时作为风控基准，供整批沿用开始时凭证的手动任务使用，其余参数同 noteDeferredPlatformBlock。
func (c *accountTaskCoordinator) registerDeferredBlock(ctx context.Context, accountID string, startedAt time.Time, riskBaseline string, taskErr error) {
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
	block.loginOnly = !risk && mtop.IsSessionExpiredErr(taskErr)
	// baselineOf 把执行后的凭证状态还原为登记基准。
	baselineOf := func(state protocol.CredentialState) protocol.CredentialState {
		// original 是去掉任务开始后各项记录的状态。
		original := state.AsOf(startedAt)
		if risk {
			original.SessionRenewedAt = state.SessionRenewedAt
		}
		return original
	}
	// baseline、baselineErr 是与解除判断同口径的基准指纹及读取错误；读取失败时留空等待补记。
	if baseline, baselineErr := c.blockFingerprint(ctx, accountID, block, baselineOf); baselineErr == nil {
		block.fingerprint = baseline
	}
	if risk && riskBaseline != "" {
		block.fingerprint = riskBaseline
	}
	c.deferredBlocked.Store(accountID, block)
}

// settleDeferredHoldAfterManualRun 按手动执行结果处理延期任务的暂停：平台仍阻断时按新错误续记并沿用已通知标记，
// 本地已知会话失效时原样保留，其余情况视为用户确认恢复而解除。账号原本没有暂停时不新增登记。
// riskBaseline 是执行前的风控证据摘要。
func (c *accountTaskCoordinator) settleDeferredHoldAfterManualRun(ctx context.Context, accountID string, startedAt time.Time, riskBaseline string, runErr error) {
	// stored、found 是执行前登记的阻断。
	stored, found := c.deferredBlocked.Load(accountID)
	if !found || errors.Is(runErr, errAccountTaskSessionInvalid) {
		return
	}
	if !isPlatformBlockErr(runErr) || errors.Is(runErr, errAccountTaskCredentialRenewed) {
		// 执行开始后才登记的阻断不在用户确认范围内；手动任务可能持续数十分钟，成功结束不能证明其他接口已恢复。
		if !stored.(accountTaskRiskBlock).blockedAt.After(startedAt) {
			c.deferredBlocked.CompareAndDelete(accountID, stored)
		}
		return
	}
	c.registerDeferredBlock(ctx, accountID, startedAt, riskBaseline, runErr)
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

// blockFingerprint 返回与 block 登记口径一致的凭证指纹；带最短保持时长的阻断是平台风控，loginOnly 只覆盖登录恢复证据，其余使用完整指纹。
// baselineOf 用于登记基准，返回应视为已知的凭证状态；判断解除时传 nil，登录失效另接受阻断满 accountTaskRiskMinHold 后发起的登录检查。
func (c *accountTaskCoordinator) blockFingerprint(ctx context.Context, accountID string, block accountTaskRiskBlock, baselineOf func(protocol.CredentialState) protocol.CredentialState) (string, error) {
	if block.minHold == 0 && !block.loginOnly {
		return c.accountCredentialFingerprint(ctx, accountID)
	}
	// data、err 是最小凭证视图及读取错误。
	data, err := c.repository.GetCookieRuntimeData(ctx, accountID)
	if err != nil {
		return "", err
	}
	// state 是参与比较的凭证状态。
	state := credentialState(data)
	if baselineOf != nil {
		state = baselineOf(state)
	}
	if block.minHold > 0 {
		return protocol.RiskEvidence(state), nil
	}
	if baselineOf != nil {
		return protocol.LoginEvidence(state), nil
	}
	return protocol.WithLoginConfirmed(protocol.LoginEvidence(state), data.LoginConfirmedAt, block.blockedAt.Add(accountTaskRiskMinHold)), nil
}

// credentialState 将数据库凭证视图转换为有效凭证比较使用的状态。
func credentialState(data db.CookieRuntimeData) protocol.CredentialState {
	return protocol.CredentialState{Value: data.Value, MetadataJSON: data.MetadataJSON, SessionRenewedAt: data.SessionRenewedAt, ManualUpdatedAt: data.ManualUpdatedAt}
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
	current, err := c.blockFingerprint(ctx, accountID, block, func(state protocol.CredentialState) protocol.CredentialState { return state })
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
