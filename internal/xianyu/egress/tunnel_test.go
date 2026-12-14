package egress

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// scriptedProxy 启动一个按脚本应答的 TCP “代理”：每个连接交给 script 处理；返回指向它的端点。
func scriptedProxy(t *testing.T, scheme string, script func(conn net.Conn)) Endpoint {
	t.Helper()
	// listener 是脚本代理的监听器。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			// acceptErr 是监听器 Accept 的错误；监听器关闭后返回，用来结束接收循环。 conn 是测试中建立或接受的 TCP 连接，用完必须关闭。
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go func() {
				defer conn.Close()
				script(conn)
			}()
		}
	}()
	return Endpoint{Scheme: scheme, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port}
}

// drainRequestHead 读掉客户端发来的 CONNECT 请求头（到空行为止）。
func drainRequestHead(conn net.Conn) {
	// buf 逐字节累积，直到出现头部结束标记。
	buf := make([]byte, 0, 256)
	// one 是单字节读取缓冲，逐字节读到请求头结束。
	one := make([]byte, 1)
	for !strings.HasSuffix(string(buf), "\r\n\r\n") {
		// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
		if _, err := conn.Read(one); err != nil {
			return
		}
		buf = append(buf, one[0])
	}
}

// TestHandshakeConnectBranches 验证 HTTP CONNECT 握手的失败阶段分类与提前数据回放。
func TestHandshakeConnectBranches(t *testing.T) {
	// cases 是脚本应答、期望的失败阶段（空表示成功）与成功时期望读到的隧道数据。
	cases := []struct {
		name, reply, stage, early string
	}{
		{"407 认证失败", "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n", "connect-auth", ""},
		{"403 拒绝转发", "HTTP/1.1 403 Forbidden\r\n\r\n", "connect", ""},
		{"非 HTTP 应答", "garbage\r\n\r\n", "connect", ""},
		{"成功且带提前数据", "HTTP/1.1 200 OK\r\n\r\nEARLY", "", "EARLY"},
		{"成功无提前数据", "HTTP/1.1 200 OK\r\n\r\n", "", ""},
	}
	// c 是表驱动用例中的当前条目，含输入与期望。
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// endpoint 是指向本地测试代理的端点参数。
			endpoint := scriptedProxy(t, SchemeHTTP, func(conn net.Conn) {
				drainRequestHead(conn)
				_, _ = io.WriteString(conn, c.reply)
				time.Sleep(50 * time.Millisecond)
			})
			endpoint.Username, endpoint.Password = "u", "p"
			// conn、err 是握手结果。
			conn, err := (&tunnelDialer{endpoint: endpoint}).dial(context.Background(), "example.com:443")
			if c.stage != "" {
				// proxyErr 接收 errors.As 解出的代理错误，用于断言失败阶段。
				var proxyErr *ProxyError
				if !errors.As(err, &proxyErr) || proxyErr.Stage != c.stage || !errors.Is(err, ErrProxyUnavailable) {
					t.Fatalf("期望阶段 %s，实际 %v", c.stage, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if c.early == "" {
				return
			}
			// got 是从返回连接读到的提前数据，应被 bufferedConn 完整回放。
			got := make([]byte, len(c.early))
			// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
			if _, err := io.ReadFull(conn, got); err != nil || string(got) != c.early {
				t.Fatalf("提前数据未回放: %q %v", got, err)
			}
		})
	}
}

// socksScript 返回一个 SOCKS5 脚本：method 是选择的认证方式，authOK 控制认证应答，status 与 atyp 控制 CONNECT 应答。
func socksScript(version, method, authStatus, status, atyp byte) func(net.Conn) {
	return func(conn net.Conn) {
		// head 是 SOCKS5 请求头或应答头的前几个字节。
		head := make([]byte, 2)
		// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		_, _ = io.ReadFull(conn, make([]byte, head[1]))
		_, _ = conn.Write([]byte{version, method})
		if version != 0x05 || method == 0xFF {
			return
		}
		if method == 0x02 {
			// 认证报文：版本、用户名长度、用户名、密码长度、密码。
			ver := make([]byte, 2)
			// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
			if _, err := io.ReadFull(conn, ver); err != nil {
				return
			}
			_, _ = io.ReadFull(conn, make([]byte, int(ver[1])))
			// plen 保存 SOCKS5 认证报文中密码长度字节。
			plen := make([]byte, 1)
			_, _ = io.ReadFull(conn, plen)
			_, _ = io.ReadFull(conn, make([]byte, int(plen[0])))
			_, _ = conn.Write([]byte{0x01, authStatus})
			if authStatus != 0 {
				return
			}
		}
		// 读掉 CONNECT 请求：4 字节头 + 地址 + 2 字节端口。
		req := make([]byte, 4)
		// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
		if _, err := io.ReadFull(conn, req); err != nil {
			return
		}
		switch req[3] {
		case 0x01:
			_, _ = io.ReadFull(conn, make([]byte, 4+2))
		case 0x04:
			_, _ = io.ReadFull(conn, make([]byte, 16+2))
		case 0x03:
			// l 是 SOCKS5 域名长度字节。
			l := make([]byte, 1)
			_, _ = io.ReadFull(conn, l)
			_, _ = io.ReadFull(conn, make([]byte, int(l[0])+2))
		}
		// reply 是脚本代理写回的 SOCKS5 应答字节。
		reply := []byte{0x05, status, 0x00, atyp}
		switch atyp {
		case 0x01:
			reply = append(reply, make([]byte, 4+2)...)
		case 0x04:
			reply = append(reply, make([]byte, 16+2)...)
		case 0x03:
			reply = append(reply, 3, 'a', 'b', 'c', 0, 0)
		}
		_, _ = conn.Write(reply)
		time.Sleep(50 * time.Millisecond)
	}
}

// TestHandshakeSOCKS5Branches 验证 SOCKS5 握手的版本、认证、拒绝状态、地址类型和目标格式分支。
func TestHandshakeSOCKS5Branches(t *testing.T) {
	// cases 描述每个分支：脚本参数、是否配置凭证、目标、期望阶段（空表示成功）。
	cases := []struct {
		name                                  string
		version, method, authStatus, st, atyp byte
		creds                                 bool
		target, stage                         string
	}{
		{"错误版本", 0x04, 0x00, 0, 0, 0x01, false, "example.com:443", "socks5"},
		{"无认证域名成功 IPv4 应答", 0x05, 0x00, 0, 0, 0x01, false, "example.com:443", ""},
		{"无认证 IPv4 目标 IPv6 应答", 0x05, 0x00, 0, 0, 0x04, false, "1.2.3.4:443", ""},
		{"无认证 IPv6 目标域名应答", 0x05, 0x00, 0, 0, 0x03, false, "[2001:db8::1]:443", ""},
		{"认证成功", 0x05, 0x02, 0, 0, 0x01, true, "example.com:443", ""},
		{"认证失败", 0x05, 0x02, 1, 0, 0x01, true, "example.com:443", "socks5-auth"},
		{"要求认证但无凭证", 0x05, 0x02, 0, 0, 0x01, false, "example.com:443", "socks5-auth"},
		{"没有可接受的认证方式", 0x05, 0xFF, 0, 0, 0x01, true, "example.com:443", "socks5-auth"},
		{"代理拒绝目标", 0x05, 0x00, 0, 5, 0x01, false, "example.com:443", "socks5"},
		{"未知应答地址类型", 0x05, 0x00, 0, 0, 0x09, false, "example.com:443", "socks5"},
		{"端口非法", 0x05, 0x00, 0, 0, 0x01, false, "example.com:0", "socks5"},
		{"目标缺少端口", 0x05, 0x00, 0, 0, 0x01, false, "example.com", "socks5"},
		{"域名过长", 0x05, 0x00, 0, 0, 0x01, false, strings.Repeat("a", 256) + ":443", "socks5"},
	}
	// c 是表驱动用例中的当前条目，含输入与期望。
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// endpoint 是指向本地测试代理的端点参数。
			endpoint := scriptedProxy(t, SchemeSOCKS5, socksScript(c.version, c.method, c.authStatus, c.st, c.atyp))
			if c.creds {
				endpoint.Username, endpoint.Password = "user", "pass"
			}
			// conn 是测试中建立或接受的 TCP 连接，用完必须关闭。 err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
			conn, err := (&tunnelDialer{endpoint: endpoint}).dial(context.Background(), c.target)
			if c.stage == "" {
				if err != nil {
					t.Fatalf("应成功: %v", err)
				}
				_ = conn.Close()
				return
			}
			// proxyErr 接收 errors.As 解出的代理错误，用于断言失败阶段。
			var proxyErr *ProxyError
			if !errors.As(err, &proxyErr) || proxyErr.Stage != c.stage {
				t.Fatalf("期望阶段 %s，实际 %v", c.stage, err)
			}
		})
	}
}

// TestDialRefusedAndContextErrors 验证代理拨号被拒绝时阶段为 dial，ctx 取消时错误同时满足 context.Canceled 与代理不可用。
func TestDialRefusedAndContextErrors(t *testing.T) {
	// closed 是刚释放的端口，拨号会被拒绝。
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	// port 是被测代理监听的端口。
	port := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	// err 是拨号被拒绝的错误。
	_, err := (&tunnelDialer{endpoint: Endpoint{Scheme: SchemeHTTP, Host: "127.0.0.1", Port: port}}).dial(context.Background(), "example.com:443")
	// proxyErr 接收 errors.As 解出的代理错误，用于断言失败阶段。
	var proxyErr *ProxyError
	if !errors.As(err, &proxyErr) || proxyErr.Stage != "dial" {
		t.Fatalf("应为 dial 阶段: %v", err)
	}
	if proxyErr.Unwrap() == nil {
		t.Fatal("ProxyError 应暴露底层错误")
	}
	// 代理永不应答：取消 ctx 必须尽快返回取消错误。
	endpoint := scriptedProxy(t, SchemeHTTP, func(conn net.Conn) { time.Sleep(2 * time.Second) })
	// ctx 在 100ms 后被取消。
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := (&tunnelDialer{endpoint: endpoint}).dial(ctx, "example.com:443"); !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("取消应同时满足超时与代理不可用: %v", err)
	}
}

// TestHTTPSProxyTLSFailure 验证 https 代理 TLS 握手失败（对端不是 TLS）时返回 dial 阶段错误而不是直连。
func TestHTTPSProxyTLSFailure(t *testing.T) {
	// endpoint 是指向本地测试代理的端点参数。
	endpoint := scriptedProxy(t, SchemeHTTPS, func(conn net.Conn) { _, _ = io.WriteString(conn, "not tls\r\n") })
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	_, err := (&tunnelDialer{endpoint: endpoint}).dial(context.Background(), "example.com:443")
	if !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("TLS 失败必须是代理不可用: %v", err)
	}
}

// TestEphemeralClientAndEndpointClient 验证一次性客户端经代理访问目标且不进入共享池，Registry.ClientForEndpoint 与其等价。
func TestEphemeralClientAndEndpointClient(t *testing.T) {
	// target 是被访问的目标服务。
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer target.Close()
	// proxy 是本地 CONNECT 代理。
	proxy := newConnectProxy(t, "", "")
	// registry 是路由表，用来验证一次性客户端不占用共享池。
	registry := NewRegistry()
	t.Cleanup(registry.Close)
	// client 是被测的 HTTP 客户端。
	for _, client := range []*http.Client{NewEphemeralClient(proxy.endpoint("", ""), 5*time.Second), registry.ClientForEndpoint(proxy.endpoint("", ""), 5*time.Second)} {
		// body 是目标服务当前返回的响应体。 err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
		if body, err := get(t, client, target.URL); err != nil || body != "ok" {
			t.Fatalf("一次性客户端经代理访问失败: %q %v", body, err)
		}
		client.CloseIdleConnections()
	}
	if len(registry.pool.transports) != 0 {
		t.Fatal("一次性客户端不应进入共享池")
	}
}

// TestAccountClientFollowsRoutes 验证 ClientForAccount 的动态客户端：未绑定直连、绑定走代理、隔离失败即停、解除后恢复，且每次请求都查最新路由。
func TestAccountClientFollowsRoutes(t *testing.T) {
	// hits 统计目标收到的请求数。
	hits := 0
	// target 是被访问的目标服务。
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits++; _, _ = io.WriteString(w, "ok") }))
	defer target.Close()
	// proxy 是本地 CONNECT 代理，用来区分直连与经代理。
	proxy := newConnectProxy(t, "", "")
	// registry 是被测的进程内账号路由表。
	registry := NewRegistry()
	t.Cleanup(registry.Close)
	// client、bound 是账号 a 的动态客户端及创建时是否已绑定。
	client, bound := registry.ClientForAccount("a", time.Second)
	if bound {
		t.Fatal("未登记账号不应显示已绑定")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := get(t, client, target.URL); err != nil || hits != 1 {
		t.Fatalf("未绑定应直连: %v hits=%d", err, hits)
	}
	registry.Replace([]Route{{AccountID: "a", Endpoint: proxy.endpoint("", "")}})
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := get(t, client, target.URL); err != nil || hits != 2 {
		t.Fatalf("绑定后同一客户端应改走代理: %v hits=%d", err, hits)
	}
	registry.Block([]string{"a", ""}, "测试")
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := get(t, client, target.URL); !errors.Is(err, ErrProxyUnavailable) || hits != 2 {
		t.Fatalf("隔离后必须失败即停: %v hits=%d", err, hits)
	}
	if _, bound = registry.ClientForAccount("a", 0); !bound {
		t.Fatal("被隔离账号应报告 bound")
	}
	registry.Replace(nil)
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := get(t, client, target.URL); err != nil || hits != 3 {
		t.Fatalf("路由清空后应回到直连: %v hits=%d", err, hits)
	}
}

// TestRelayAddrForAccountBranches 验证浏览器中继地址：未登记直连、已绑定得到中继、被隔离与关闭后失败即停。
func TestRelayAddrForAccountBranches(t *testing.T) {
	// proxy 是新建的代理视图（不含密码）。
	proxy := newConnectProxy(t, "", "")
	// registry 是被测的进程内账号路由表。
	registry := NewRegistry()
	// addr 是本地中继的监听地址。 err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 ok 表示被测调用是否报告账号已绑定代理。
	if addr, ok, err := registry.RelayAddrForAccount("none"); addr != "" || ok || err != nil {
		t.Fatalf("未登记账号应直连: %q %v %v", addr, ok, err)
	}
	registry.Replace([]Route{{AccountID: "a", Endpoint: proxy.endpoint("", "")}, {AccountID: "b", Blocked: "代理已不存在"}})
	// addr 是账号 a 的中继地址，同参数账号共用同一中继。
	addr, ok, err := registry.RelayAddrForAccount("a")
	if err != nil || !ok || addr == "" {
		t.Fatalf("已绑定账号应得到中继: %q %v %v", addr, ok, err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 ok 表示被测调用是否报告账号已绑定代理。
	if _, ok, err := registry.RelayAddrForAccount("b"); !ok || !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("被隔离账号必须失败即停: %v %v", ok, err)
	}
	registry.Close()
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 ok 表示被测调用是否报告账号已绑定代理。
	if _, ok, err := registry.RelayAddrForAccount("a"); !ok || !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("关闭后必须失败即停: %v %v", ok, err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := registry.RelayAddrForEndpoint(proxy.endpoint("", "")); err == nil {
		t.Fatal("关闭后不应再启动中继")
	}
}

// TestScopeAndResolverHelpers 验证账号标记的取值边界与解析器安装状态查询。
func TestScopeAndResolverHelpers(t *testing.T) {
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := AccountFrom(nil); got != "" { //nolint:staticcheck // 刻意验证 nil 上下文的安全性
		t.Fatalf("nil 上下文应返回空: %q", got)
	}
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := AccountFrom(context.Background()); got != "" {
		t.Fatalf("未标记应返回空: %q", got)
	}
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := AccountFrom(WithAccount(context.Background(), "x")); got != "x" {
		t.Fatalf("应取到账号: %q", got)
	}
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := AccountFrom(WithAccount(WithAccount(context.Background(), "x"), "y")); got != "y" {
		t.Fatalf("以最内层标记为准: %q", got)
	}
	// ctx 是本用例使用的请求上下文。
	if ctx := context.Background(); WithAccount(ctx, "") != ctx {
		t.Fatal("空账号应原样返回上下文")
	}
	InstallResolver(nil)
	if ResolverInstalled() {
		t.Fatal("清除后不应显示已安装")
	}
}

// relayRequest 向本地中继发送原始请求并返回首行应答；中继在读超时后会主动断开。
func relayRequest(t *testing.T, addr, raw string) string {
	t.Helper()
	// conn 是测试中建立或接受的 TCP 连接，用完必须关闭。 err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if raw != "" {
		_, _ = io.WriteString(conn, raw)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	// line 是应答首行；中继直接断开时为空。
	line := make([]byte, 64)
	// n 是本次读取到的字节数。
	n, _ := conn.Read(line)
	return string(line[:n])
}

// TestRelayRequestHandling 验证中继对非 CONNECT 请求回 405、对内网目标回 403、对读头超时的连接直接断开，并且 Close 幂等、等待全部 goroutine 退出。
func TestRelayRequestHandling(t *testing.T) {
	// 临时关闭测试放行并缩短读头超时，验证生产默认行为。
	oldAllow, oldTimeout := relayAllowPrivateTargets, relayHeaderTimeout
	relayAllowPrivateTargets, relayHeaderTimeout = false, 200*time.Millisecond
	defer func() { relayAllowPrivateTargets, relayHeaderTimeout = oldAllow, oldTimeout }()
	// proxy 是新建的代理视图（不含密码）。
	proxy := newConnectProxy(t, "", "")
	// rel 是被测中继。
	rel, err := startRelay(context.Background(), proxy.endpoint("", ""))
	if err != nil {
		t.Fatal(err)
	}
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := relayRequest(t, rel.addr(), "GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\n\r\n"); !strings.HasPrefix(got, "HTTP/1.1 405") {
		t.Fatalf("非 CONNECT 应回 405: %q", got)
	}
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := relayRequest(t, rel.addr(), "CONNECT 169.254.169.254:80 HTTP/1.1\r\nHost: 169.254.169.254:80\r\n\r\n"); !strings.HasPrefix(got, "HTTP/1.1 403") {
		t.Fatalf("内网目标应回 403: %q", got)
	}
	// 不发请求头的连接在读超时后被断开，不会无限占用 goroutine。
	started := time.Now()
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := relayRequest(t, rel.addr(), ""); got != "" || time.Since(started) > 2*time.Second {
		t.Fatalf("读头超时应断开: %q 耗时 %v", got, time.Since(started))
	}
	// 一个挂起中的连接：Close 必须关闭它并等待 goroutine 退出。
	idle, err := net.Dial("tcp", rel.addr())
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	// done 在 Close 返回时关闭。
	done := make(chan struct{})
	go func() { rel.Close(); rel.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Close 未能在期限内返回（goroutine 泄漏或死锁）")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := net.DialTimeout("tcp", rel.addr(), 200*time.Millisecond); err == nil {
		t.Fatal("关闭后不应再接受连接")
	}
}
