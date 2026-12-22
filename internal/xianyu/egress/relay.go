package egress

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/netguard"
)

// relayAllowPrivateTargets 仅供测试：本地回环测试服务器作为 CONNECT 目标时需要放行内网字面量；生产恒为 false。
var relayAllowPrivateTargets = false

// relayHeaderTimeout 是本地客户端发送 CONNECT 请求头的最长等待时间。
var relayHeaderTimeout = 10 * time.Second

// relay 是绑定回环地址的本地无认证 HTTP CONNECT 中继：Chromium 连接它，它再带认证连接上游代理。
//
// 这样浏览器启动参数里永远没有代理密码，也解决了 Chromium 不支持带认证 SOCKS5 的问题。
// 并发：mu 保护 conns 与 closed；accept 循环与每个连接的转发 goroutine 都由 wg 跟踪，Close 会等待它们退出。
type relay struct {
	// listener 是回环监听器，由 relay 独占。
	listener net.Listener
	// dialer 是连接上游代理的隧道拨号器。
	dialer *tunnelDialer
	// ctx 在 Close 时取消，终止正在进行的上游握手。
	ctx context.Context
	// cancel 取消 ctx。
	cancel context.CancelFunc
	// wg 跟踪 accept 循环和所有连接处理 goroutine。
	wg sync.WaitGroup
	// mu 保护 conns 与 closed；持锁期间不做 I/O。
	mu sync.Mutex
	// conns 是当前存活的客户端连接，Close 时统一关闭。
	conns map[net.Conn]struct{}
	// closed 标记已关闭，防止 Close 之后再登记新连接。
	closed bool
}

// startRelay 在 127.0.0.1 的随机端口启动中继。
func startRelay(parent context.Context, ep Endpoint) (*relay, error) {
	// listener、err 是回环监听；只绑定 127.0.0.1，局域网无法访问。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	// ctx、cancel 派生自上层生命周期，Close 或上层取消都会终止中继。
	ctx, cancel := context.WithCancel(parent)
	// r 是构造出的 relay 值，供后续调用与断言使用。
	r := &relay{listener: listener, dialer: &tunnelDialer{endpoint: ep}, ctx: ctx, cancel: cancel, conns: make(map[net.Conn]struct{})}
	r.wg.Add(1)
	go r.acceptLoop()
	return r, nil
}

// addr 返回中继的 host:port 地址。
func (r *relay) addr() string { return r.listener.Addr().String() }

// acceptLoop 接受客户端连接直到监听器关闭；由 startRelay 启动，Close 负责等待。
func (r *relay) acceptLoop() {
	defer r.wg.Done()
	for {
		// conn、err 是新接入的客户端连接与接受错误；监听器关闭后返回。
		conn, err := r.listener.Accept()
		if err != nil {
			return
		}
		if !r.track(conn) {
			_ = conn.Close()
			return
		}
		r.wg.Add(1)
		go r.serve(conn)
	}
}

// track 登记连接；已关闭时返回 false。
func (r *relay) track(conn net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	r.conns[conn] = struct{}{}
	return true
}

// untrack 注销并关闭连接。
func (r *relay) untrack(conn net.Conn) {
	r.mu.Lock()
	delete(r.conns, conn)
	r.mu.Unlock()
	_ = conn.Close()
}

// serve 处理一个客户端连接：只接受 CONNECT，经上游代理建立隧道后双向转发。
func (r *relay) serve(client net.Conn) {
	defer r.wg.Done()
	defer r.untrack(client)
	// reader、req、err 解析客户端的 CONNECT 请求。
	reader := bufio.NewReader(client)
	// 本地客户端迟迟不发请求头时不能无限占用 goroutine；读完请求头后清除截止时间。
	_ = client.SetReadDeadline(time.Now().Add(relayHeaderTimeout))
	// req 保存 http.ReadRequest 的返回值；err 保存其失败原因，非空表示 http.ReadRequest 调用失败。
	req, err := http.ReadRequest(reader)
	if err != nil {
		return
	}
	_ = client.SetReadDeadline(time.Time{})
	if req.Method != http.MethodConnect {
		_, _ = io.WriteString(client, "HTTP/1.1 405 Method Not Allowed\r\nConnection: close\r\n\r\n")
		return
	}
	if !relayAllowPrivateTargets && relayTargetForbidden(req.Host) {
		_, _ = io.WriteString(client, "HTTP/1.1 403 Forbidden\r\nConnection: close\r\n\r\n")
		return
	}
	// upstream、dialErr 是经上游代理到目标的隧道；失败统一回 502，不回落直连。
	upstream, dialErr := r.dialer.dial(r.ctx, req.Host)
	if dialErr != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\nConnection: close\r\n\r\n")
		return
	}
	defer func() { _ = upstream.Close() }()
	// err 保存其失败原因，非空表示 io.WriteString 调用失败。
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	// done 在任一方向结束后通知另一方向退出。
	done := make(chan struct{}, 2)
	r.wg.Add(2)
	go func() {
		defer r.wg.Done()
		// 客户端先发的数据可能已被 reader 预读，必须从 reader 转发。
		_, _ = io.Copy(upstream, reader)
		done <- struct{}{}
	}()
	go func() {
		defer r.wg.Done()
		_, _ = io.Copy(client, upstream)
		done <- struct{}{}
	}()
	<-done
	// 任一方向结束后关闭两端，让另一个拷贝 goroutine 立即退出。
	_ = upstream.Close()
	_ = client.Close()
	<-done
}

// Close 关闭监听器和全部连接并等待 goroutine 退出；幂等。
func (r *relay) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		r.wg.Wait()
		return
	}
	r.closed = true
	// pending 是需要关闭的存活连接快照，锁外关闭。
	pending := make([]net.Conn, 0, len(r.conns))
	// conn 是遍历 r.conns 时的当前元素，只在本次循环体内使用。
	for conn := range r.conns {
		pending = append(pending, conn)
	}
	r.mu.Unlock()
	r.cancel()
	_ = r.listener.Close()
	// conn 是遍历 pending 时的当前元素，只在本次循环体内使用。
	for _, conn := range pending {
		_ = conn.Close()
	}
	r.wg.Wait()
}

// errRelayClosed 表示注册表已关闭，不再创建中继。
var errRelayClosed = errors.New("egress 注册表已关闭")

// relayTargetForbidden 判断 CONNECT 目标是否是回环、私网、链路本地或 localhost 之类的本机/内网地址。
// 本地中继没有鉴权，不能让本机其他进程借账号的代理凭证探测代理所在网络的内部服务；
// 域名解析发生在上游代理侧，这里只能拒绝字面量地址与明显的内网主机名。
func relayTargetForbidden(hostport string) bool {
	// host 是去掉端口后的目标主机。
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return true
	}
	if strings.Contains(host, "%") {
		// 带区域标识的 IPv6 只用于链路本地地址。
		return true
	}
	// ip 是字面量 IP；域名时为 nil。
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	// 统一使用 netguard 的公网判定，NAT64 与 6to4 地址会先还原为内嵌的 IPv4。
	return !netguard.IsPublicIP(ip)
}
