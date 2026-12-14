package mtop

import (
	"context"
	"net/http"

	"xianyu-go/internal/xianyu/egress"
)

// baseTransportFor 返回客户端的底层 Transport：生产客户端（未注入 HTTPClient）按请求上下文声明的账号（WithAccountScope）选择账号绑定的代理，
// 未绑定账号走默认直连；测试注入的客户端不经过路由。节流与日志仍由调用方在其外层包装。
func baseTransportFor(injected *http.Client) http.RoundTripper {
	if injected != nil {
		return http.DefaultTransport
	}
	return egress.NewRoutingTransport(http.DefaultTransport)
}

// WithAccountScope 声明后续 MTOP 请求所属的本地账号（cookies.id），出站路由据此选择该账号绑定的代理。
//
// 所有账号级调用入口都必须使用它标记上下文：存在代理绑定时，带 Cookie 却未声明账号的请求会被拒绝而不是直连。
func WithAccountScope(ctx context.Context, accountID string) context.Context {
	return egress.WithAccount(ctx, accountID)
}

// scopeGuardTransport 在节流与发送之前检查账号作用域：存在代理绑定时，带 Cookie 却未声明账号的请求直接失败。
// 它包在实际传输之外（节流与日志之内），因此注入了测试传输（mtopsim）的客户端也受同样约束。
type scopeGuardTransport struct {
	// base 是内层（节流、日志、实际传输）。
	base http.RoundTripper
}

// RoundTrip 先校验账号作用域，再交给内层传输。
func (t scopeGuardTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := egress.RequireAccountScope(req); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}
