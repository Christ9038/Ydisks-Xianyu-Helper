package egress

import (
	"errors"
	"fmt"
)

// ErrProxyUnavailable 表示账号绑定的代理无法使用（拨号失败、握手失败、认证失败或代理拒绝转发）。
// 上层必须把它当作网络类故障：不得回落直连，也不得当作 Cookie 失效处理。
var ErrProxyUnavailable = errors.New("账号绑定的代理不可用")

// ProxyError 携带脱敏后的代理地址与底层原因，Is(ErrProxyUnavailable) 恒为真。
type ProxyError struct {
	// Endpoint 是脱敏后的代理描述（不含凭证）。
	Endpoint string
	// Stage 说明失败发生的阶段，例如 dial、socks5-auth、connect。
	Stage string
	// Err 是底层错误；其文本不得包含代理凭证。
	Err error
}

// Error 返回不含凭证的错误描述。
func (e *ProxyError) Error() string {
	return fmt.Sprintf("代理 %s 不可用（%s）: %v", e.Endpoint, e.Stage, e.Err)
}

// Unwrap 暴露底层错误，便于 errors.Is 判断超时和取消。
func (e *ProxyError) Unwrap() error { return e.Err }

// Is 让 errors.Is(err, ErrProxyUnavailable) 对所有 ProxyError 成立。
func (e *ProxyError) Is(target error) bool { return target == ErrProxyUnavailable }

// newProxyError 构造代理错误。
//
// ep 为失败的代理端点（只取脱敏描述）；stage 为失败阶段；err 为底层原因。
func newProxyError(ep Endpoint, stage string, err error) error {
	return &ProxyError{Endpoint: ep.String(), Stage: stage, Err: err}
}
