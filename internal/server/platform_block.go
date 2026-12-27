package server

import (
	"errors"
	"net/http"
)

// platformBlocker 由平台错误实现，声明该失败是否要求调用方停止操作；Server 不依赖平台包的具体类型。
type platformBlocker interface {
	// PlatformBlockCode 返回稳定错误码；空串表示不是风控或会话失效。
	PlatformBlockCode() string
}

// platformBlockMessages 是各停止类错误码对应的固定提示，不回显平台响应或验证地址。
var platformBlockMessages = map[string]string{
	"platform_risk_verification": "闲鱼要求安全验证：请停止操作，在闲鱼 App 完成验证后再试",
	"platform_session_expired":   "账号登录已失效：请停止操作，重新登录该账号后再试",
	"platform_query_paused":      "该账号的查询已暂停：签名令牌多次刷新失败，请更新 Cookie 或重新登录该账号后再试",
}

// writePlatformBlock 在 err 链中含风控或会话失效时写专用错误响应并返回 true。
// 专用错误码让自动化客户端据此停止后续请求，不能退化为可重试的通用 502。
func writePlatformBlock(w http.ResponseWriter, status int, requestID string, err error) bool {
	// blocker 是错误链中第一个声明停止语义的平台错误。
	var blocker platformBlocker
	if !errors.As(err, &blocker) {
		return false
	}
	// code 是停止类错误码。
	code := blocker.PlatformBlockCode()
	// message、known 是固定提示及错误码是否受支持。
	message, known := platformBlockMessages[code]
	if !known {
		return false
	}
	writeErrCode(w, status, code, message, requestID)
	return true
}
