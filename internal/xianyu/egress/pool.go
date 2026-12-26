package egress

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"
)

// idleConnsPerHost 是单个主机（含平台网关与图片上传域名）保留的空闲长连接数。
// 默认值 2 在多账号并发发布时会让多余连接建好即被关闭，下一张图片又要重新做 TCP+TLS 握手，因此放宽到 8。
const idleConnsPerHost = 8

// Pool 按端点指纹缓存经代理隧道拨号的 http.Transport。
//
// 并发：mu 保护 transports；返回的 Transport 本身并发安全。
// 锁内不做任何网络 I/O，CloseIdleConnections 在锁外调用。
type Pool struct {
	// mu 保护 transports。
	mu sync.Mutex
	// transports 以 Endpoint.Fingerprint 为键缓存 Transport。
	transports map[string]*http.Transport
}

// NewPool 创建空的 Transport 缓存。
func NewPool() *Pool {
	return &Pool{transports: make(map[string]*http.Transport)}
}

// Transport 返回端点对应的隧道 Transport；同一指纹复用同一实例。
//
// 所有连接都经 tunnelDialer 建立，Transport.Proxy 恒为 nil，因此不会读取环境代理，也不会在代理故障时回落直连。
// 仅启用 HTTP/1.1，以满足 WebSocket 升级要求。
func (p *Pool) Transport(ep Endpoint) *http.Transport {
	// key 是端点指纹，凭证变化会得到新的 Transport。
	key := ep.Fingerprint()
	p.mu.Lock()
	defer p.mu.Unlock()
	// existing、ok 是该端点已缓存的 Transport 及其是否存在；存在则复用以保持连接池。
	if existing, ok := p.transports[key]; ok {
		return existing
	}
	// dialer 是该端点的隧道拨号器。
	dialer := &tunnelDialer{endpoint: ep}
	// transport 是新建的 Transport；DialContext 忽略 network 参数，只支持 TCP。
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _ string, addr string) (net.Conn, error) {
			// 拨号覆盖只用于同一域名的多 IP 重试；代理端点、账号选择和出口地址都保持不变。
			if dialAddr := DialAddress(ctx, addr); dialAddr != "" {
				addr = dialAddr
			}
			return dialer.dial(ctx, addr)
		},
		TLSHandshakeTimeout:   15 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   idleConnsPerHost,
		ResponseHeaderTimeout: 0,
		ForceAttemptHTTP2:     false,
	}
	p.transports[key] = transport
	return transport
}

// Client 返回使用该端点隧道的 http.Client；timeout 为整体请求超时，0 表示不限制。
func (p *Pool) Client(ep Endpoint, timeout time.Duration) *http.Client {
	return &http.Client{Transport: p.Transport(ep), Timeout: timeout}
}

// Retain 只保留 keep 中出现的指纹对应的 Transport，其余关闭空闲连接并移除。
//
// 路由表被整体替换后调用，避免已删除或已修改的代理保留旧连接。
func (p *Pool) Retain(keep map[string]struct{}) {
	// stale 收集需要关闭的 Transport，锁外关闭。
	var stale []*http.Transport
	p.mu.Lock()
	// key、transport 是遍历 p.transports 时的当前元素，只在本次循环体内使用。
	for key, transport := range p.transports {
		// ok 表示该缓存是否仍被路由表引用；不再引用的 Transport 会被关闭空闲连接并移除。
		if _, ok := keep[key]; !ok {
			stale = append(stale, transport)
			delete(p.transports, key)
		}
	}
	p.mu.Unlock()
	// transport 是遍历 stale 时的当前元素，只在本次循环体内使用。
	for _, transport := range stale {
		transport.CloseIdleConnections()
	}
}

// NewEphemeralClient 返回经端点隧道的一次性 HTTP 客户端，Transport 不进入共享缓存。
//
// 用于连通性测试和扫码会话：用完调用 client.CloseIdleConnections 即可释放，不会残留到下一次路由刷新。
func NewEphemeralClient(ep Endpoint, timeout time.Duration) *http.Client {
	// dialer 是该端点的隧道拨号器。
	dialer := &tunnelDialer{endpoint: ep}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _ string, addr string) (net.Conn, error) {
			return dialer.dial(ctx, addr)
		},
		TLSHandshakeTimeout: 15 * time.Second,
		IdleConnTimeout:     30 * time.Second,
		MaxIdleConns:        4,
	}}
}
