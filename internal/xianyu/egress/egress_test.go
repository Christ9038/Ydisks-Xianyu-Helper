package egress

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// connectProxy 是测试用 HTTP CONNECT 代理，记录经过它的隧道次数，可要求 Basic 认证。
type connectProxy struct {
	// listener 是代理监听器。
	listener net.Listener
	// wantAuth 非空时要求 Proxy-Authorization 等于该值。
	wantAuth string
	// tunnels 统计成功建立的隧道数量。
	tunnels atomic.Int64
}

// newConnectProxy 启动测试 CONNECT 代理；authUser 为空表示不要求认证。
//
// t 为测试对象；authUser、authPass 为期望的代理凭证。返回的代理在测试结束时自动关闭。
func newConnectProxy(t *testing.T, authUser, authPass string) *connectProxy {
	t.Helper()
	// listener 保存 net.Listen 的返回值；err 保存其失败原因，非空表示 net.Listen 调用失败。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// proxy 是构造出的 connectProxy 值，供后续调用与断言使用。
	proxy := &connectProxy{listener: listener}
	if authUser != "" {
		proxy.wantAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(authUser+":"+authPass))
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			// conn 保存 listener.Accept 的返回值；err 保存其失败原因，非空表示 listener.Accept 调用失败。
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go proxy.handle(conn)
		}
	}()
	return proxy
}

// handle 处理一个 CONNECT 请求并转发数据。
func (p *connectProxy) handle(client net.Conn) {
	defer client.Close()
	// reader 保存 bufio.NewReader 的返回值。
	reader := bufio.NewReader(client)
	// req 保存 http.ReadRequest 的返回值；err 保存其失败原因，非空表示 http.ReadRequest 调用失败。
	req, err := http.ReadRequest(reader)
	if err != nil || req.Method != http.MethodConnect {
		return
	}
	if p.wantAuth != "" && req.Header.Get("Proxy-Authorization") != p.wantAuth {
		_, _ = io.WriteString(client, "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n")
		return
	}
	// upstream 保存 net.Dial 的返回值；err 保存其失败原因，非空表示 net.Dial 调用失败。
	upstream, err := net.Dial("tcp", req.Host)
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer upstream.Close()
	p.tunnels.Add(1)
	_, _ = io.WriteString(client, "HTTP/1.1 200 OK\r\n\r\n")
	// done 保存 make 的返回值。
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, reader); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}

// endpoint 返回指向该代理的 HTTP 端点。
func (p *connectProxy) endpoint(user, pass string) Endpoint {
	// addr 保存 p.listener.Addr 的返回值。
	addr := p.listener.Addr().(*net.TCPAddr)
	return Endpoint{ID: 1, Scheme: SchemeHTTP, Host: "127.0.0.1", Port: addr.Port, Username: user, Password: pass}
}

// socksProxy 是测试用 SOCKS5 代理，支持无认证与用户名密码认证。
type socksProxy struct {
	// listener 是代理监听器。
	listener net.Listener
	// user、pass 非空时要求用户名密码认证。
	user, pass string
	// tunnels 统计成功建立的隧道数量。
	tunnels atomic.Int64
}

// newSocksProxy 启动测试 SOCKS5 代理。
func newSocksProxy(t *testing.T, user, pass string) *socksProxy {
	t.Helper()
	// listener 保存 net.Listen 的返回值；err 保存其失败原因，非空表示 net.Listen 调用失败。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// proxy 是构造出的 socksProxy 值，供后续调用与断言使用。
	proxy := &socksProxy{listener: listener, user: user, pass: pass}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			// conn 保存 listener.Accept 的返回值；err 保存其失败原因，非空表示 listener.Accept 调用失败。
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go proxy.handle(conn)
		}
	}()
	return proxy
}

// handle 实现最小 SOCKS5 服务端握手并转发数据。
func (p *socksProxy) handle(client net.Conn) {
	defer client.Close()
	// head 保存 make 的返回值。
	head := make([]byte, 2)
	// err 保存其失败原因，非空表示 io.ReadFull 调用失败。
	if _, err := io.ReadFull(client, head); err != nil {
		return
	}
	// methods 保存 make 的返回值。
	methods := make([]byte, head[1])
	// err 保存其失败原因，非空表示 io.ReadFull 调用失败。
	if _, err := io.ReadFull(client, methods); err != nil {
		return
	}
	if p.user != "" {
		_, _ = client.Write([]byte{5, 2})
		// ver 保存 make 的返回值。
		ver := make([]byte, 2)
		// err 保存其失败原因，非空表示 io.ReadFull 调用失败。
		if _, err := io.ReadFull(client, ver); err != nil {
			return
		}
		// u 保存 make 的返回值。
		u := make([]byte, ver[1])
		_, _ = io.ReadFull(client, u)
		// plen 保存 make 的返回值。
		plen := make([]byte, 1)
		_, _ = io.ReadFull(client, plen)
		// pw 保存 make 的返回值。
		pw := make([]byte, plen[0])
		_, _ = io.ReadFull(client, pw)
		if string(u) != p.user || string(pw) != p.pass {
			_, _ = client.Write([]byte{1, 1})
			return
		}
		_, _ = client.Write([]byte{1, 0})
	} else {
		_, _ = client.Write([]byte{5, 0})
	}
	// req 保存 make 的返回值。
	req := make([]byte, 4)
	// err 保存其失败原因，非空表示 io.ReadFull 调用失败。
	if _, err := io.ReadFull(client, req); err != nil {
		return
	}
	// host 是 string 类型的待填充变量，由后续流程写入。
	var host string
	switch req[3] {
	case 1:
		// ip 保存 make 的返回值。
		ip := make([]byte, 4)
		_, _ = io.ReadFull(client, ip)
		host = net.IP(ip).String()
	case 3:
		// l 保存 make 的返回值。
		l := make([]byte, 1)
		_, _ = io.ReadFull(client, l)
		// name 保存 make 的返回值。
		name := make([]byte, l[0])
		_, _ = io.ReadFull(client, name)
		host = string(name)
	default:
		return
	}
	// port 保存 make 的返回值。
	port := make([]byte, 2)
	_, _ = io.ReadFull(client, port)
	// upstream 保存 net.Dial 的返回值；err 保存其失败原因，非空表示 net.Dial 调用失败。
	upstream, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(port[0])<<8|int(port[1]))))
	if err != nil {
		_, _ = client.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer upstream.Close()
	p.tunnels.Add(1)
	_, _ = client.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	// done 保存 make 的返回值。
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(upstream, client); done <- struct{}{} }()
	go func() { _, _ = io.Copy(client, upstream); done <- struct{}{} }()
	<-done
}

// endpoint 返回指向该代理的 SOCKS5 端点。
func (p *socksProxy) endpoint(user, pass string) Endpoint {
	// addr 保存 p.listener.Addr 的返回值。
	addr := p.listener.Addr().(*net.TCPAddr)
	return Endpoint{ID: 2, Scheme: SchemeSOCKS5, Host: "127.0.0.1", Port: addr.Port, Username: user, Password: pass}
}

// newTarget 启动一个返回固定文本的目标服务器。
func newTarget(t *testing.T) *httptest.Server {
	t.Helper()
	// server 保存 httptest.NewServer 的返回值。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "target-ok") }))
	t.Cleanup(server.Close)
	return server
}

// get 通过客户端请求 URL 并返回正文。
func get(t *testing.T, client *http.Client, url string) (string, error) {
	t.Helper()
	// resp 保存 client.Get 的返回值；err 保存其失败原因，非空表示 client.Get 调用失败。
	resp, err := client.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	// body 保存 io.ReadAll 的返回值。
	body, _ := io.ReadAll(resp.Body)
	return string(body), nil
}

// TestEndpointValidate 覆盖端点字段校验的各分支。
func TestEndpointValidate(t *testing.T) {
	// good 是构造出的 Endpoint 值，供后续调用与断言使用。
	good := Endpoint{Scheme: SchemeSOCKS5, Host: "127.0.0.1", Port: 1080}
	// err 保存其失败原因，非空表示 good.Validate 调用失败。
	if err := good.Validate(); err != nil {
		t.Fatalf("合法端点被拒绝: %v", err)
	}
	// cases 是构造出的 map[string]Endpoint 值，供后续调用与断言使用。
	cases := map[string]Endpoint{
		"协议":    {Scheme: "ftp", Host: "h", Port: 1},
		"空主机":   {Scheme: SchemeHTTP, Host: "", Port: 1},
		"含路径":   {Scheme: SchemeHTTP, Host: "a/b", Port: 1},
		"首尾空白":  {Scheme: SchemeHTTP, Host: " h", Port: 1},
		"端口小":   {Scheme: SchemeHTTP, Host: "h", Port: 0},
		"端口大":   {Scheme: SchemeHTTP, Host: "h", Port: 70000},
		"密码无用户": {Scheme: SchemeHTTP, Host: "h", Port: 1, Password: "x"},
		"凭证过长":  {Scheme: SchemeHTTP, Host: "h", Port: 1, Username: strings.Repeat("u", 256)},
	}
	// ep、name 是遍历 cases 时的当前元素，只在本次循环体内使用。
	for name, ep := range cases {
		if ep.Validate() == nil {
			t.Errorf("%s: 期望校验失败", name)
		}
	}
}

// TestEndpointRedaction 验证 String、GoString 与指纹不泄露密码，且密码变化会改变指纹。
func TestEndpointRedaction(t *testing.T) {
	// ep 是构造出的 Endpoint 值，供后续调用与断言使用。
	ep := Endpoint{Scheme: SchemeHTTP, Host: "h", Port: 8080, Username: "user", Password: "secret-pass"}
	// text 是遍历 []string{ep.String(), ep.GoString(), ep.Fingerprint()} 时的当前元素，只在本次循环体内使用。
	for _, text := range []string{ep.String(), ep.GoString(), ep.Fingerprint()} {
		if strings.Contains(text, "secret-pass") || strings.Contains(text, "user") {
			t.Fatalf("输出泄露凭证: %s", text)
		}
	}
	// changed 是修改了端口的端点副本，用于断言指纹随参数变化。
	changed := ep
	changed.Password = "other"
	if ep.Fingerprint() == changed.Fingerprint() {
		t.Fatal("密码变化必须改变指纹")
	}
}

// TestPoolHTTPProxy 验证 HTTP 代理（含认证）能转发请求，错误凭证返回 ErrProxyUnavailable。
func TestPoolHTTPProxy(t *testing.T) {
	// target 保存 newTarget 的返回值。
	target := newTarget(t)
	// proxy 保存 newConnectProxy 的返回值。
	proxy := newConnectProxy(t, "u", "p")
	// pool 保存 NewPool 的返回值。
	pool := NewPool()
	// body 保存 get 的返回值；err 保存其失败原因，非空表示 get 调用失败。
	body, err := get(t, pool.Client(proxy.endpoint("u", "p"), 5*time.Second), target.URL)
	if err != nil || body != "target-ok" {
		t.Fatalf("经代理请求失败: %q %v", body, err)
	}
	if proxy.tunnels.Load() != 1 {
		t.Fatalf("请求未经过代理: %d", proxy.tunnels.Load())
	}
	_, err = get(t, pool.Client(proxy.endpoint("u", "bad"), 5*time.Second), target.URL)
	if !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("认证失败应返回 ErrProxyUnavailable: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "bad") {
		t.Fatalf("错误文本泄露密码: %v", err)
	}
}

// TestPoolSOCKS5Proxy 验证 SOCKS5 无认证与认证两种模式，以及认证失败。
func TestPoolSOCKS5Proxy(t *testing.T) {
	// target 保存 newTarget 的返回值。
	target := newTarget(t)
	// pool 保存 NewPool 的返回值。
	pool := NewPool()
	// open 保存 newSocksProxy 的返回值。
	open := newSocksProxy(t, "", "")
	// body 保存 get 的返回值；err 保存其失败原因，非空表示 get 调用失败。
	if body, err := get(t, pool.Client(open.endpoint("", ""), 5*time.Second), target.URL); err != nil || body != "target-ok" {
		t.Fatalf("无认证 SOCKS5 失败: %q %v", body, err)
	}
	// auth 保存 newSocksProxy 的返回值。
	auth := newSocksProxy(t, "u", "p")
	// body 保存 get 的返回值；err 保存其失败原因，非空表示 get 调用失败。
	if body, err := get(t, pool.Client(auth.endpoint("u", "p"), 5*time.Second), target.URL); err != nil || body != "target-ok" {
		t.Fatalf("认证 SOCKS5 失败: %q %v", body, err)
	}
	// err 保存其失败原因，非空表示 get 调用失败。
	if _, err := get(t, pool.Client(auth.endpoint("u", "x"), 5*time.Second), target.URL); !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("SOCKS5 认证失败应为 ErrProxyUnavailable: %v", err)
	}
	if auth.tunnels.Load() != 1 {
		t.Fatalf("认证失败不应建立隧道: %d", auth.tunnels.Load())
	}
}

// TestPoolProxyDownNeverFallsBackDirect 验证代理不可达时请求失败且目标服务器没有收到任何直连请求。
func TestPoolProxyDownNeverFallsBackDirect(t *testing.T) {
	// direct 是 atomic.Int64 类型的待填充变量，由后续流程写入。
	var direct atomic.Int64
	// target 保存 httptest.NewServer 的返回值。
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { direct.Add(1) }))
	defer target.Close()
	// listener 保存 net.Listen 的返回值。
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	// port 保存 listener.Addr 的返回值。
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	// err 保存其失败原因，非空表示 get 调用失败。
	_, err := get(t, NewPool().Client(Endpoint{Scheme: SchemeHTTP, Host: "127.0.0.1", Port: port}, 3*time.Second), target.URL)
	if !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("代理不可达应为 ErrProxyUnavailable: %v", err)
	}
	if direct.Load() != 0 {
		t.Fatal("代理失败时不得直连目标")
	}
}

// TestPoolTargetUnreachableThroughProxy 验证代理无法连到目标时按代理不可用处理（502 / SOCKS 拒绝）。
func TestPoolTargetUnreachableThroughProxy(t *testing.T) {
	// listener 保存 net.Listen 的返回值。
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	// dead 保存 listener.Addr 的返回值。
	dead := listener.Addr().String()
	_ = listener.Close()
	// ep 是遍历 []Endpoint{newConnectProxy(t, "", "").endpoint("", ""), newSocksProxy(t, "", "").endpoint("", "")} 时的当前元素，只在本次循环体内使用。
	for _, ep := range []Endpoint{newConnectProxy(t, "", "").endpoint("", ""), newSocksProxy(t, "", "").endpoint("", "")} {
		// err 保存其失败原因，非空表示 get 调用失败。
		if _, err := get(t, NewPool().Client(ep, 3*time.Second), "http://"+dead); !errors.Is(err, ErrProxyUnavailable) {
			t.Errorf("%s: 期望 ErrProxyUnavailable: %v", ep.Scheme, err)
		}
	}
}

// TestPoolContextCancel 验证握手期间取消 Context 会及时返回。
func TestPoolContextCancel(t *testing.T) {
	// blackhole 保存 net.Listen 的返回值。
	blackhole, _ := net.Listen("tcp", "127.0.0.1:0")
	defer blackhole.Close()
	// ep 是构造出的 Endpoint 值，供后续调用与断言使用。
	ep := Endpoint{Scheme: SchemeSOCKS5, Host: "127.0.0.1", Port: blackhole.Addr().(*net.TCPAddr).Port}
	// cancel、ctx 保存 context.WithTimeout 的返回值。
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	// req 保存 http.NewRequestWithContext 的返回值。
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1/", nil)
	// start 保存 time.Now 的返回值。
	start := time.Now()
	// err 保存其失败原因，非空表示 NewPool 调用失败。
	_, err := NewPool().Client(ep, 0).Do(req)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("取消应及时返回: %v %v", err, time.Since(start))
	}
}

// TestPoolReusesAndRetains 验证同一端点复用 Transport，Retain 会移除不再使用的条目。
func TestPoolReusesAndRetains(t *testing.T) {
	// pool 保存 NewPool 的返回值。
	pool := NewPool()
	// ep 是构造出的 Endpoint 值，供后续调用与断言使用。
	ep := Endpoint{Scheme: SchemeHTTP, Host: "h", Port: 1}
	// first、second 是对同一端点两次取得的 Transport，必须是同一个实例。
	first, second := pool.Transport(ep), pool.Transport(ep)
	if first != second {
		t.Fatal("同一端点应复用 Transport")
	}
	pool.Retain(map[string]struct{}{})
	if len(pool.transports) != 0 {
		t.Fatal("Retain 应移除未保留的 Transport")
	}
}

// TestRegistryRoutesAndRelay 验证路由查询、替换、本地中继转发与关闭幂等。
func TestRegistryRoutesAndRelay(t *testing.T) {
	// target 保存 newTarget 的返回值。
	target := newTarget(t)
	// proxy 保存 newSocksProxy 的返回值。
	proxy := newSocksProxy(t, "u", "p")
	// ep 保存 proxy.endpoint 的返回值。
	ep := proxy.endpoint("u", "p")
	// registry 保存 NewRegistry 的返回值。
	registry := NewRegistry()
	defer registry.Close()
	registry.Replace([]Route{{AccountID: "a1", Endpoint: ep}, {AccountID: "bad", Endpoint: Endpoint{}}})
	// ok 保存 registry.EndpointForAccount 的返回值。
	if _, ok := registry.EndpointForAccount("a1"); !ok {
		t.Fatal("a1 应已绑定")
	}
	// ok 保存 registry.EndpointForAccount 的返回值。
	if _, ok := registry.EndpointForAccount("bad"); ok {
		t.Fatal("非法端点不应当作可用绑定")
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, _, err := registry.TransportForAccount("bad"); !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("非法端点账号必须被隔离而不是直连: %v", err)
	}
	// bound 表示账号当前是否已绑定代理（路由是否经代理）。 err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。 transport 是账号绑定代理的传输；账号未绑定时为空。
	if transport, bound, err := registry.TransportForAccount("a1"); err != nil || !bound || transport == nil {
		t.Fatalf("a1 应能解析 Transport: %v", err)
	}
	// bound 表示账号当前是否已绑定代理（路由是否经代理）。 err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, bound, err := registry.TransportForAccount("none"); bound || err != nil {
		t.Fatal("未绑定账号应直连")
	}
	// client、bound 保存 registry.ClientForAccount 的返回值。
	if client, bound := registry.ClientForAccount("a1", time.Second); !bound || client == nil {
		t.Fatal("a1 应有代理客户端")
	}
	// client、bound 保存未绑定账号的动态客户端；客户端永不为空，bound 为 false。
	if client, bound := registry.ClientForAccount("zz", time.Second); bound || client == nil {
		t.Fatal("未绑定账号的客户端应为直连动态客户端")
	}
	// addr、ok 保存 registry.RelayAddrForAccount 的返回值；err 保存其失败原因，非空表示 registry.RelayAddrForAccount 调用失败。
	addr, ok, err := registry.RelayAddrForAccount("a1")
	if err != nil || !ok {
		t.Fatalf("中继启动失败: %v", err)
	}
	// bound 保存 registry.RelayAddrForAccount 的返回值。
	if _, bound, _ := registry.RelayAddrForAccount("zz"); bound {
		t.Fatal("未绑定账号不应有中继")
	}
	// 经中继（HTTP 代理形态，无认证）访问目标，应落到带认证的 SOCKS5 上游。
	relayClient := NewPool().Client(Endpoint{Scheme: SchemeHTTP, Host: "127.0.0.1", Port: mustPort(t, addr)}, 5*time.Second)
	// body 保存 get 的返回值；err 保存其失败原因，非空表示 get 调用失败。
	if body, err := get(t, relayClient, target.URL); err != nil || body != "target-ok" {
		t.Fatalf("经中继请求失败: %q %v", body, err)
	}
	if proxy.tunnels.Load() != 1 {
		t.Fatal("中继没有经过上游代理")
	}
	// 非 CONNECT 方法被拒绝。
	conn, _ := net.Dial("tcp", addr)
	_, _ = io.WriteString(conn, "GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\n\r\n")
	// line 保存 bufio.NewReader 的返回值。
	line, _ := bufio.NewReader(conn).ReadString('\n')
	_ = conn.Close()
	if !strings.Contains(line, "405") {
		t.Fatalf("非 CONNECT 应返回 405: %q", line)
	}
	// 替换为空后中继被关闭，再次连接失败。
	registry.Replace(nil)
	// c 保存 net.DialTimeout 的返回值；err 保存其失败原因，非空表示 net.DialTimeout 调用失败。
	if c, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		_ = c.Close()
		t.Fatal("路由移除后中继应已关闭")
	}
	registry.Close()
	registry.Close()
	// err 保存其失败原因，非空表示 registry.RelayAddrForEndpoint 调用失败。
	if _, err := registry.RelayAddrForEndpoint(ep); err == nil {
		t.Fatal("关闭后不应再创建中继")
	}
}

// TestRelayUpstreamFailureReturns502 验证上游代理不可用时中继返回 502 而不是直连。
func TestRelayUpstreamFailureReturns502(t *testing.T) {
	// listener 保存 net.Listen 的返回值。
	listener, _ := net.Listen("tcp", "127.0.0.1:0")
	// port 保存 listener.Addr 的返回值。
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	// registry 保存 NewRegistry 的返回值。
	registry := NewRegistry()
	defer registry.Close()
	// addr 保存 registry.RelayAddrForEndpoint 的返回值；err 保存其失败原因，非空表示 registry.RelayAddrForEndpoint 调用失败。
	addr, err := registry.RelayAddrForEndpoint(Endpoint{Scheme: SchemeSOCKS5, Host: "127.0.0.1", Port: port})
	if err != nil {
		t.Fatal(err)
	}
	// conn 保存 net.Dial 的返回值；err 保存其失败原因，非空表示 net.Dial 调用失败。
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "CONNECT 127.0.0.1:9 HTTP/1.1\r\nHost: 127.0.0.1:9\r\n\r\n")
	// line 保存 bufio.NewReader 的返回值。
	line, _ := bufio.NewReader(conn).ReadString('\n')
	if !strings.Contains(line, "502") {
		t.Fatalf("期望 502: %q", line)
	}
}

// mustPort 解析 host:port 中的端口。
func mustPort(t *testing.T, addr string) int {
	t.Helper()
	// text 保存 net.SplitHostPort 的返回值；err 保存其失败原因，非空表示 net.SplitHostPort 调用失败。
	_, text, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	// port 保存 strconv.Atoi 的返回值。
	port, _ := strconv.Atoi(text)
	return port
}

// TestRoutingByAccountScope 验证按账号作用域路由：绑定走代理、未绑定直连、隔离与漏标失败即停、匿名直连。
func TestRoutingByAccountScope(t *testing.T) {
	// target 是直连目标；proxy 是带认证的上游代理。
	target := newTarget(t)
	// proxy 是新建后的代理视图（不含密码）。
	proxy := newSocksProxy(t, "u", "p")
	// registry 是被测的进程内账号路由表，测试结束时关闭。
	registry := NewRegistry()
	defer registry.Close()
	registry.Replace([]Route{{AccountID: "bound", Endpoint: proxy.endpoint("u", "p")}, {AccountID: "blocked", Blocked: "代理密码无法解密"}})
	InstallResolver(registry)
	defer InstallResolver(nil)
	// client 经路由传输发请求；fallback 为默认直连传输。
	client := &http.Client{Transport: NewRoutingTransport(http.DefaultTransport), Timeout: 5 * time.Second}
	// do 以给定账号标记和 Cookie 发起请求。
	do := func(account, cookie string) error {
		// req 是发往测试目标的 HTTP 请求。
		req, _ := http.NewRequestWithContext(WithAccount(context.Background(), account), http.MethodGet, target.URL, nil)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。 resp 是 HTTP 响应，使用后必须关闭 Body。
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("bound", "unb=x"); err != nil || proxy.tunnels.Load() != 1 {
		t.Fatalf("绑定账号必须经代理: %v tunnels=%d", err, proxy.tunnels.Load())
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("blocked", "unb=x"); !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("被隔离账号必须失败即停: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("free", "unb=x"); err != nil || proxy.tunnels.Load() != 1 {
		t.Fatalf("未绑定账号应直连: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("", "unb=x"); !errors.Is(err, ErrAccountScopeMissing) {
		t.Fatalf("存在绑定时漏标账号的带 Cookie 请求必须被拒绝: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("", ""); err != nil {
		t.Fatalf("匿名请求应直连: %v", err)
	}
	// Block 立即生效，Replace 后解除。
	registry.Block([]string{"bound"}, "刷新失败")
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("bound", "unb=x"); !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("Block 后必须失败: %v", err)
	}
	registry.Replace([]Route{{AccountID: "bound", Endpoint: proxy.endpoint("u", "p")}})
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("bound", "unb=x"); err != nil {
		t.Fatalf("Replace 后应恢复: %v", err)
	}
}

// TestRegistryClosedRefusesRoutes 验证关闭后 Replace 为空操作且账号请求被拒绝。
func TestRegistryClosedRefusesRoutes(t *testing.T) {
	// registry 是被测的进程内账号路由表，测试结束时关闭。
	registry := NewRegistry()
	registry.Close()
	registry.Replace([]Route{{AccountID: "a", Endpoint: Endpoint{Scheme: SchemeHTTP, Host: "h", Port: 1}}})
	if registry.AnyBound() {
		t.Fatal("关闭后不应再接受路由")
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, _, err := registry.TransportForAccount("a"); !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("关闭后必须失败即停: %v", err)
	}
}

// TestRelayTargetForbidden 验证本地中继拒绝回环、私网、链路本地和 localhost 目标，放行公网域名与公网 IP。
func TestRelayTargetForbidden(t *testing.T) {
	// cases 是目标及其期望是否被拒绝。
	cases := map[string]bool{
		"127.0.0.1:80": true, "10.1.2.3:443": true, "192.168.0.5:22": true, "169.254.169.254:80": true,
		"[::1]:80": true, "localhost:8080": true, "api.localhost:80": true, "printer.local:631": true,
		"[64:ff9b::a9fe:a9fe]:80": true, "[2002:7f00:1::]:80": true, "[64:ff9b:1::1]:80": true, "[fe80::1%en0]:80": true, "[64:ff9b::808:808]:443": false,
		"www.goofish.com:443": false, "8.8.8.8:443": false,
	}
	// target 是 CONNECT 目标 host:port。 want 是该目标是否应被本地中继拒绝。
	for target, want := range cases {
		// got 是 relayTargetForbidden 对该目标的实际判定。
		if got := relayTargetForbidden(target); got != want {
			t.Errorf("relayTargetForbidden(%q) = %v, 期望 %v", target, got, want)
		}
	}
}

// TestMain 在测试进程内放行回环 CONNECT 目标（测试服务器都在 127.0.0.1）；目标判定函数另有专门用例直接验证。
func TestMain(m *testing.M) {
	relayAllowPrivateTargets = true
	os.Exit(m.Run())
}

// stubResolver 是只回答 AnyBound 的解析器，用于验证作用域校验函数。
type stubResolver struct{ anyBound bool }

// TransportForAccount 把任何账号视为未绑定。
func (stubResolver) TransportForAccount(string) (http.RoundTripper, bool, error) {
	return nil, false, nil
}

// AnyBound 返回预置值。
func (s stubResolver) AnyBound() bool { return s.anyBound }

// TestRequireAccountScope 验证作用域校验：只有“存在绑定 + 带 Cookie + 未声明账号”才被拒绝。
func TestRequireAccountScope(t *testing.T) {
	defer InstallResolver(nil)
	// newReq 构造带或不带 Cookie、带或不带账号标记的请求。
	newReq := func(account, cookie string) *http.Request {
		// req 是发往被测传输的 HTTP 请求。
		req, _ := http.NewRequestWithContext(WithAccount(context.Background(), account), http.MethodGet, "http://example.invalid/", nil)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		return req
	}
	InstallResolver(nil)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := RequireAccountScope(newReq("", "unb=1")); err != nil {
		t.Fatalf("未安装解析器不应拒绝: %v", err)
	}
	InstallResolver(stubResolver{anyBound: false})
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := RequireAccountScope(newReq("", "unb=1")); err != nil {
		t.Fatalf("没有任何绑定时不应拒绝: %v", err)
	}
	InstallResolver(stubResolver{anyBound: true})
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := RequireAccountScope(newReq("", "unb=1")); !errors.Is(err, ErrAccountScopeMissing) || !errors.Is(err, ErrProxyUnavailable) {
		t.Fatalf("存在绑定且漏标应拒绝: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := RequireAccountScope(newReq("a", "unb=1")); err != nil {
		t.Fatalf("已声明账号应放行: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := RequireAccountScope(newReq("", "")); err != nil {
		t.Fatalf("匿名请求应放行: %v", err)
	}
}
