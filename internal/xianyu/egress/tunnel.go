package egress

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"xianyu-go/internal/netguard"
)

const (
	// proxyDialTimeout 是连接代理本身的超时。
	proxyDialTimeout = 15 * time.Second
	// proxyHandshakeTimeout 是代理握手（SOCKS5 协商或 CONNECT 应答）的总预算。
	proxyHandshakeTimeout = 20 * time.Second
)

// tunnelDialer 通过代理端点建立到目标地址的 TCP 隧道。
//
// 并发：无可变状态，可被多个 goroutine 共用。
type tunnelDialer struct {
	// endpoint 是上游代理。
	endpoint Endpoint
}

// dial 连接 target（host:port）并返回已建立隧道的连接。
//
// 任何失败都返回 ProxyError；ctx 取消时返回的错误同样满足 errors.Is(ctx.Err())。
func (d *tunnelDialer) dial(ctx context.Context, target string) (net.Conn, error) {
	// dialCtx 给代理握手加上界限，防止黑洞代理拖住调用方。
	dialCtx, cancel := context.WithTimeout(ctx, proxyHandshakeTimeout)
	defer cancel()
	// raw、err 是到代理本身的连接与错误。
	raw, err := d.connectProxy(dialCtx)
	if err != nil {
		return nil, newProxyError(d.endpoint, "dial", err)
	}
	// deadlineSet 记录是否为握手阶段设置了读写截止时间，握手完成后需要清除。
	if deadline, ok := dialCtx.Deadline(); ok {
		_ = raw.SetDeadline(deadline)
	}
	// stop 在 ctx 取消时中断握手中的阻塞读写；握手结束后调用以释放监听 goroutine。
	stop := context.AfterFunc(dialCtx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })
	// stage、early 是失败阶段名与 CONNECT 应答后提前到达的隧道数据。
	var stage string
	// early 是 CONNECT 应答后随包提前到达的隧道数据。
	var early []byte
	switch d.endpoint.Scheme {
	case SchemeSOCKS5:
		stage, err = d.handshakeSOCKS5(raw, target)
	default:
		stage, early, err = d.handshakeConnect(raw, target)
	}
	if !stop() && dialCtx.Err() != nil && err == nil {
		err = dialCtx.Err()
	}
	if err != nil {
		_ = raw.Close()
		// ctxErr 保存 ctx.Err 的返回值。
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		} else if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) { // deadline 是调用方 ctx 的截止时间；ok 表示 ctx 设置了截止时间
			// 套接字读写截止时间与 ctx 截止时间相同，可能先于 ctx 定时器触发：此时同样按 ctx 超时归类，保证错误语义稳定。
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				err = context.DeadlineExceeded
			}
		}
		return nil, newProxyError(d.endpoint, stage, err)
	}
	_ = raw.SetDeadline(time.Time{})
	if len(early) > 0 {
		return &bufferedConn{Conn: raw, pending: early}, nil
	}
	return raw, nil
}

// connectProxy 建立到代理端点的连接；https 代理会完成 TLS 握手。
func (d *tunnelDialer) connectProxy(ctx context.Context) (net.Conn, error) {
	// conn、err 是 TCP 连接与错误；经 netguard 固定 IP 并拒绝链路本地等地址。
	conn, err := netguard.DialProxyContext(ctx, "tcp", d.endpoint.Address(), proxyDialTimeout)
	if err != nil {
		return nil, err
	}
	if d.endpoint.Scheme != SchemeHTTPS {
		return conn, nil
	}
	// tlsConn 在 TCP 之上与 https 代理完成 TLS，校验证书主机名。
	tlsConn := tls.Client(conn, &tls.Config{ServerName: d.endpoint.Host, MinVersion: tls.VersionTLS12})
	// err 保存其失败原因，非空表示 tlsConn.HandshakeContext 调用失败。
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tlsConn, nil
}

// handshakeConnect 在已连接的代理上执行 HTTP CONNECT，返回失败阶段名与错误。
func (d *tunnelDialer) handshakeConnect(conn net.Conn, target string) (stage string, early []byte, err error) {
	// request 是 CONNECT 请求；认证信息只放入 Proxy-Authorization 头。
	request := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n"
	if d.endpoint.HasCredentials() {
		request += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(d.endpoint.Username+":"+d.endpoint.Password)) + "\r\n"
	}
	request += "\r\n"
	// err 保存其失败原因，非空表示 io.WriteString 调用失败。
	if _, err := io.WriteString(conn, request); err != nil {
		return "connect", nil, err
	}
	// reader、resp 读取代理应答；只读到头部结束，之后的字节属于隧道内数据。
	reader := bufio.NewReaderSize(conn, 1)
	// resp 保存 http.ReadResponse 的返回值；err 保存其失败原因，非空表示 http.ReadResponse 调用失败。
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return "connect", nil, err
	}
	if resp.StatusCode == http.StatusProxyAuthRequired {
		return "connect-auth", nil, errors.New("代理认证失败（407）")
	}
	if resp.StatusCode != http.StatusOK {
		return "connect", nil, fmt.Errorf("代理拒绝转发（%d）", resp.StatusCode)
	}
	_ = resp.Body.Close()
	// 代理可能把 CONNECT 应答与首批隧道数据合并发送；已被读缓冲接走的字节保存下来，由 dial 回放给调用方。
	if n := reader.Buffered(); n > 0 {
		// pending 是随 CONNECT 应答提前到达、需要回放给调用方的隧道数据。
		pending, _ := reader.Peek(n)
		return "", append([]byte(nil), pending...), nil
	}
	return "", nil, nil
}

// handshakeSOCKS5 在已连接的代理上执行 SOCKS5 协商、可选的用户名密码认证和 CONNECT（域名由代理解析）。
func (d *tunnelDialer) handshakeSOCKS5(conn net.Conn, target string) (string, error) {
	// host、portText、err 是目标地址的拆分结果。
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return "socks5", err
	}
	// port 是目标端口数值。
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "socks5", errors.New("目标端口非法")
	}
	// methods 是客户端支持的认证方式：始终支持无认证，配置了凭证时追加用户名密码。
	methods := []byte{0x00}
	if d.endpoint.HasCredentials() {
		methods = append(methods, 0x02)
	}
	// err 保存其失败原因，非空表示 conn.Write 调用失败。
	if _, err := conn.Write(append([]byte{0x05, byte(len(methods))}, methods...)); err != nil {
		return "socks5", err
	}
	// choice 是服务端选择的认证方式应答。
	choice := make([]byte, 2)
	// err 保存其失败原因，非空表示 io.ReadFull 调用失败。
	if _, err := io.ReadFull(conn, choice); err != nil {
		return "socks5", err
	}
	if choice[0] != 0x05 {
		return "socks5", errors.New("代理不是有效的 SOCKS5 服务")
	}
	switch choice[1] {
	case 0x00:
	case 0x02:
		if !d.endpoint.HasCredentials() {
			return "socks5-auth", errors.New("代理要求认证但未配置凭证")
		}
		// auth 是 RFC 1929 用户名密码认证报文。
		auth := []byte{0x01, byte(len(d.endpoint.Username))}
		auth = append(auth, d.endpoint.Username...)
		auth = append(auth, byte(len(d.endpoint.Password)))
		auth = append(auth, d.endpoint.Password...)
		// err 保存其失败原因，非空表示 conn.Write 调用失败。
		if _, err := conn.Write(auth); err != nil {
			return "socks5-auth", err
		}
		// authReply 是认证应答，第二字节非 0 表示失败。
		authReply := make([]byte, 2)
		// err 保存其失败原因，非空表示 io.ReadFull 调用失败。
		if _, err := io.ReadFull(conn, authReply); err != nil {
			return "socks5-auth", err
		}
		if authReply[1] != 0x00 {
			return "socks5-auth", errors.New("代理认证失败")
		}
	default:
		return "socks5-auth", errors.New("代理没有可接受的认证方式")
	}
	// req 是 CONNECT 请求：IP 字面量用 IPv4/IPv6 地址类型，其余用域名类型交给代理解析。
	req := []byte{0x05, 0x01, 0x00}
	// ip 保存 net.ParseIP 的返回值。
	if ip := net.ParseIP(host); ip != nil {
		// v4 保存 ip.To4 的返回值。
		if v4 := ip.To4(); v4 != nil {
			req = append(append(req, 0x01), v4...)
		} else {
			req = append(append(req, 0x04), ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return "socks5", errors.New("目标域名过长")
		}
		req = append(append(req, 0x03, byte(len(host))), host...)
	}
	req = append(req, byte(port>>8), byte(port))
	// err 保存其失败原因，非空表示 conn.Write 调用失败。
	if _, err := conn.Write(req); err != nil {
		return "socks5", err
	}
	// head 是应答前四字节：版本、状态、保留、地址类型。
	head := make([]byte, 4)
	// err 保存其失败原因，非空表示 io.ReadFull 调用失败。
	if _, err := io.ReadFull(conn, head); err != nil {
		return "socks5", err
	}
	if head[1] != 0x00 {
		return "socks5", fmt.Errorf("代理拒绝连接目标（SOCKS5 状态 %d）", head[1])
	}
	// skip 是需要丢弃的绑定地址长度，随后还有 2 字节端口。
	var skip int
	switch head[3] {
	case 0x01:
		skip = 4
	case 0x04:
		skip = 16
	case 0x03:
		// size 是域名长度字节。
		size := make([]byte, 1)
		// err 保存其失败原因，非空表示 io.ReadFull 调用失败。
		if _, err := io.ReadFull(conn, size); err != nil {
			return "socks5", err
		}
		skip = int(size[0])
	default:
		return "socks5", errors.New("代理返回了未知地址类型")
	}
	// err 保存其失败原因，非空表示 io.CopyN 调用失败。
	if _, err := io.CopyN(io.Discard, conn, int64(skip+2)); err != nil {
		return "socks5", err
	}
	return "", nil
}

// bufferedConn 先回放握手阶段已被读缓冲接走的隧道数据，再读取底层连接。
type bufferedConn struct {
	net.Conn
	// pending 是尚未交给调用方的提前数据；Read 只被单个读 goroutine 调用。
	pending []byte
}

// Read 先返回 pending 中的字节，耗尽后读取底层连接。
func (c *bufferedConn) Read(p []byte) (int, error) {
	if len(c.pending) > 0 {
		// n 是本次读取到的字节数。
		n := copy(p, c.pending)
		c.pending = c.pending[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}
