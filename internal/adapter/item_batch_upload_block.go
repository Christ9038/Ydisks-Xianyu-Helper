package adapter

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/protocol"
)

// uploadRiskMinHold 是图片上传触发风控后的最短暂停时长，与账号任务的风控阻断一致，不得缩短。
const uploadRiskMinHold = 30 * time.Minute

// publishUploadBlock 记录账号在图片上传阶段被平台阻断的事实；登记后不再修改。
type publishUploadBlock struct {
	// fingerprint 是阻断时的凭证摘要，不含明文。
	fingerprint string
	// confirmAfter 是登录检查可作为恢复证据的最早发起时间。
	confirmAfter time.Time
	// scope 是摘要覆盖的凭证范围，由阻断原因决定。
	scope credentialScope
	// heldUntil 是最早可放行时间；零值表示只等待凭证变化。
	heldUntil time.Time
	// err 是触发阻断的上传错误。
	err *itemapp.ImageUploadError
}

// credentialScope 是平台阻断比较凭证是否已更新时使用的范围。
type credentialScope int

const (
	// credentialScopeFull 覆盖完整凭证；Token 耗尽时使用，换发新令牌即算更新。
	credentialScopeFull credentialScope = iota
	// credentialScopeRisk 忽略签名令牌；风控时使用，其他请求带来的令牌轮换不算用户已处理。
	credentialScopeRisk
	// credentialScopeLogin 只覆盖登录态 Cookie；会话失效时使用，只有重新登录或续期才算更新。
	credentialScopeLogin
)

// blockCredentialScope 返回平台错误 err 对应的凭证比较范围。
func blockCredentialScope(err error) credentialScope {
	switch {
	case mtop.IsSessionExpiredErr(err):
		return credentialScopeLogin
	case mtop.IsRiskVerificationErr(err):
		return credentialScopeRisk
	default:
		return credentialScopeFull
	}
}

// uploadCredentialFingerprint 返回 credential 在 scope 范围内的指纹，不含凭证明文；是否更新用 protocol.EvidenceUpdated 判断。
func uploadCredentialFingerprint(credential db.CookiePlatformRuntimeData, scope credentialScope) string {
	return credentialStateFingerprint(platformCredentialState(credential), scope)
}

// currentBlockFingerprint 返回解除判断使用的当前指纹；登录失效时附加 earliest 之后发起的登录检查结论。
func currentBlockFingerprint(credential db.CookiePlatformRuntimeData, scope credentialScope, earliest time.Time) string {
	// fingerprint 是与登记基准同口径的指纹。
	fingerprint := uploadCredentialFingerprint(credential, scope)
	if scope != credentialScopeLogin {
		return fingerprint
	}
	return protocol.WithLoginConfirmed(fingerprint, credential.LoginConfirmedAt, earliest)
}

// platformCredentialState 将数据库凭证视图转换为有效凭证比较使用的状态。
func platformCredentialState(credential db.CookiePlatformRuntimeData) protocol.CredentialState {
	return protocol.CredentialState{Value: credential.Value, MetadataJSON: credential.MetadataJSON, SessionRenewedAt: credential.SessionRenewedAt, ManualUpdatedAt: credential.ManualUpdatedAt}
}

// credentialStateFingerprint 返回 state 在 scope 范围内的指纹，含义同 uploadCredentialFingerprint。
func credentialStateFingerprint(state protocol.CredentialState, scope credentialScope) string {
	switch scope {
	case credentialScopeLogin:
		return protocol.LoginEvidence(state)
	case credentialScopeRisk:
		return protocol.RiskEvidence(state)
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(state.Value+"\x00"+state.MetadataJSON)))
}

// blockUpload 登记账号的上传阻断；before 是请求前的凭证。
// 会话失效以请求前的登录态为准；风控与 Token 失效以响应写回后的凭证为准，避免响应自带的 Cookie 轮换直接解除阻断。
func (p *ItemBatchPublishPort) blockUpload(ctx context.Context, before db.CookiePlatformRuntimeData, uploadErr *itemapp.ImageUploadError) {
	// block 是本次阻断事实。
	block := publishUploadBlock{scope: blockCredentialScope(uploadErr), err: uploadErr, confirmAfter: time.Now().Add(uploadRiskMinHold)}
	// credential 是作为比较基准的凭证。
	credential := before
	if block.scope != credentialScopeLogin {
		// current、readErr 是响应写回后的凭证；读取失败时沿用请求前凭证，风控仍受最短时长约束。
		if current, readErr := p.store.Cookies.GetCookiePlatformRuntimeData(ctx, before.ID); readErr == nil {
			credential = current
			// 沿用请求前的登录与续期时间，请求期间完成的登录才会被识别为更新。
			credential.SessionRenewedAt, credential.ManualUpdatedAt = before.SessionRenewedAt, before.ManualUpdatedAt
		}
	}
	if mtop.IsRiskVerificationErr(uploadErr) {
		block.heldUntil = time.Now().Add(uploadRiskMinHold)
	}
	block.fingerprint = uploadCredentialFingerprint(credential, block.scope)
	p.uploadBlocks.Store(before.ID, block)
}

// blockedUpload 返回账号仍被阻断的错误；凭证已变化且满足最短时长时解除阻断并返回 nil。
func (p *ItemBatchPublishPort) blockedUpload(accountID string, credential db.CookiePlatformRuntimeData) error {
	// entry、exists 是该账号最近一次上传阻断及其存在性。
	entry, exists := p.uploadBlocks.Load(accountID)
	if !exists {
		return nil
	}
	// block 是阻断时的凭证摘要、最短时长和原因。
	block := entry.(publishUploadBlock)
	if time.Now().Before(block.heldUntil) || !protocol.EvidenceUpdated(block.fingerprint, currentBlockFingerprint(credential, block.scope, block.confirmAfter)) {
		// condition 告诉用户何时可以重试。
		condition := "重新登录或续期成功后再重试"
		if !block.heldUntil.IsZero() {
			condition = "通过验证并更新账号凭证，且至少等待 30 分钟后再重试"
		}
		return &itemapp.ImageUploadError{Err: fmt.Errorf("该账号已暂停批量发布，本次未请求平台，请%s：%w", condition, block.err)}
	}
	p.uploadBlocks.CompareAndDelete(accountID, block)
	return nil
}
