package egress

import (
	"net/http"
	"sync/atomic"
)

// TransportResolver 按本地账号 ID 解析账号的出站路由。
//
// 实现必须并发安全。TransportForAccount 的三种结果：
//   - bound 为 true：返回该账号绑定代理的 Transport；
//   - err 非空：账号被隔离（代理参数无法使用或路由尚未确认），请求必须失败，不得回落直连；
//   - 其余：账号未绑定代理，请求走直连传输。
type TransportResolver interface {
	// TransportForAccount 返回 accountID 的出站路由决定。
	TransportForAccount(accountID string) (transport http.RoundTripper, bound bool, err error)
	// AnyBound 报告当前是否存在任何绑定或隔离的账号；为 false 时没有账号可能因直连而暴露本机 IP。
	AnyBound() bool
}

// resolverHolder 包装接口值，便于放入 atomic.Pointer。
type resolverHolder struct {
	// resolver 是已安装的路由解析器。
	resolver TransportResolver
}

// installedResolver 是进程级代理路由解析器，由组合根在启动时安装；与 mtop 的 defaultPacer 一样属于进程级共享状态。
var installedResolver atomic.Pointer[resolverHolder]

// InstallResolver 安装（或在传 nil 时清除）进程级代理路由解析器。
func InstallResolver(resolver TransportResolver) {
	if resolver == nil {
		installedResolver.Store(nil)
		return
	}
	installedResolver.Store(&resolverHolder{resolver: resolver})
}

// ResolverInstalled 报告是否已安装解析器，供组合根测试守护“代理路由未被遗漏”。
func ResolverInstalled() bool {
	return installedResolver.Load() != nil
}

// routingTransport 按请求上下文声明的账号选择代理或直连传输。
type routingTransport struct {
	// fallback 是账号未绑定代理时使用的直连传输。
	fallback http.RoundTripper
}

// NewRoutingTransport 返回按上下文账号路由的传输：绑定了代理的账号经代理隧道，未绑定账号使用 fallback。
//
// 失败即停：账号被隔离时返回错误；代理路径上的错误原样返回，绝不改走 fallback；
// 存在代理绑定时，带 Cookie 却没有账号声明的请求被拒绝（ErrAccountScopeMissing）。
func NewRoutingTransport(fallback http.RoundTripper) http.RoundTripper {
	return routingTransport{fallback: fallback}
}

// RoundTrip 选择传输并转发请求。
func (t routingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// holder 是当前已安装的解析器快照；未安装时（单元测试或未装配）全部直连。
	holder := installedResolver.Load()
	if holder == nil {
		return t.fallback.RoundTrip(req)
	}
	// accountID 是请求声明的本地账号 ID。
	accountID := AccountFrom(req.Context())
	if accountID == "" {
		// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
		if err := RequireAccountScope(req); err != nil {
			return nil, err
		}
		return t.fallback.RoundTrip(req)
	}
	// transport、bound、err 是该账号的路由决定。
	transport, bound, err := holder.resolver.TransportForAccount(accountID)
	if err != nil {
		return nil, err
	}
	if bound {
		return transport.RoundTrip(req)
	}
	return t.fallback.RoundTrip(req)
}

// RequireAccountScope 在存在代理绑定时拒绝“带 Cookie 却没有声明所属账号”的请求（失败即停，不会直连）；
// 与具体传输无关，因此对注入了测试传输的客户端同样生效，使现有生产路径测试能暴露漏标的调用点。
func RequireAccountScope(req *http.Request) error {
	// holder 是当前已安装的解析器快照；未安装时不做限制。
	holder := installedResolver.Load()
	if holder == nil || AccountFrom(req.Context()) != "" {
		return nil
	}
	if req.Header.Get("Cookie") != "" && holder.resolver.AnyBound() {
		return ErrAccountScopeMissing
	}
	return nil
}
