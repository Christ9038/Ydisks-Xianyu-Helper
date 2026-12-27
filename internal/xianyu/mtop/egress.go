package mtop

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"xianyu-go/internal/xianyu/egress"
)

// baseTransportFor 返回客户端的底层 Transport：生产客户端（未注入 HTTPClient）按请求上下文声明的账号（WithAccountScope）选择账号绑定的代理，
// 未绑定账号走默认直连；测试注入的客户端不经过路由。节流与日志仍由调用方在其外层包装。
func baseTransportFor(injected *http.Client) http.RoundTripper {
	if injected != nil {
		return http.DefaultTransport
	}
	return egress.NewRoutingTransport(directGatewayTransport())
}

// directMaxIdleConnsPerHost 是直连传输为单个主机保留的空闲长连接数。
// Go 默认值 2 会让多账号并发发布时的多余连接随用随关，下一张图片又要重新握手，因此放宽到 8。
const directMaxIdleConnsPerHost = 8

// directGatewayTransport 按进程共享闲鱼直连传输和连接池；账号代理仍由路由器选择。
var directGatewayTransport = sync.OnceValue(func() *http.Transport {
	// transport 保留 Go 默认的代理、TLS、连接池和双栈拨号设置。
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// 提升单主机空闲连接上限，让同一账号连续上传图片时复用长连接而不是每张图重连。
	transport.MaxIdleConnsPerHost = directMaxIdleConnsPerHost
	// dial 保留底层双栈拨号并按启动探测结果为 MTOP 网关优先尝试 IPv4。
	dial := transport.DialContext
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialGateway(ctx, network, address, preferGatewayIPv4.Load(), dial)
	}
	return transport
})

// dialGateway 只改变网关 TCP 握手顺序。IPv4 握手失败时仍允许原始双栈拨号，不重放 HTTP 请求。
func dialGateway(ctx context.Context, network, address string, preferIPv4 bool, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	if address == uploadHostPort {
		// uploadCtx 缩短图片上传域名的建连等待；域名有多个地址时，拨号器会在此预算内依次尝试。
		uploadCtx, cancel := context.WithTimeout(ctx, uploadDialTimeout)
		defer cancel()
		return dial(uploadCtx, network, address)
	}
	if preferIPv4 && network == "tcp" && address == gatewayAddress {
		// ipv4Ctx 给优先拨号固定的短预算，超时后仍可走原有双栈路径。
		ipv4Ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		// conn、dialErr 是第一次建连的结果；连接成功即交给 HTTP Transport。
		conn, dialErr := dial(ipv4Ctx, "tcp4", address)
		cancel()
		if dialErr == nil {
			return conn, nil
		}
	}
	return dial(ctx, network, address)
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
