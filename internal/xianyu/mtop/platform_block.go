package mtop

// platformBlockRisk、platformBlockSession 是对外稳定的“必须停止操作”错误码；上层只按字符串识别，无需依赖本包类型。
const (
	platformBlockRisk    = "platform_risk_verification"
	platformBlockSession = "platform_session_expired"
)

// PlatformBlockCode 返回风控或会话失效对应的错误码；其他分类返回空串。
func (e *MTopResponseError) PlatformBlockCode() string {
	if e == nil {
		return ""
	}
	switch e.Kind {
	case MTopErrorRiskVerification:
		return platformBlockRisk
	case MTopErrorSessionExpired:
		return platformBlockSession
	default:
		return ""
	}
}

// PlatformBlockCode 表示该错误要求停止操作并完成安全验证。
func (e *RiskVerificationError) PlatformBlockCode() string { return platformBlockRisk }

// PlatformBlockCode 表示该错误要求停止操作并重新登录账号。
func (e *SessionExpiredError) PlatformBlockCode() string { return platformBlockSession }
