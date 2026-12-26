package egress

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestWithDialHintReplacesTarget 验证拨号覆盖只对声明的目标生效，其他目标按原地址拨号。
func TestWithDialHintReplacesTarget(t *testing.T) {
	// base 是未带覆盖的上下文。
	base := context.Background()
	// plain 是未声明覆盖时对上传域名的查询结果，必须为空表示按原地址拨号。
	plain := DialAddress(base, "stream-upload.goofish.com:443")
	if plain != "" {
		t.Fatalf("无覆盖时应返回空串: %q", plain)
	}
	// hinted 是声明了覆盖的上下文。
	hinted := WithDialHint(base, "stream-upload.goofish.com:443", "203.119.144.20:443")
	// overridden 是声明覆盖后对同一目标的查询结果。
	overridden := DialAddress(hinted, "stream-upload.goofish.com:443")
	if overridden != "203.119.144.20:443" {
		t.Fatalf("覆盖未生效: %q", overridden)
	}
	// otherHost 是同一上下文里其他 MTOP 域名的查询结果，必须保持为空。
	otherHost := DialAddress(hinted, "h5api.m.goofish.com:443")
	if otherHost != "" {
		t.Fatalf("其他目标不应被改写: %q", otherHost)
	}
	// emptyHint 是空参数构造覆盖后的查询结果，必须为空。
	emptyHint := DialAddress(WithDialHint(base, "", ""), "stream-upload.goofish.com:443")
	if emptyHint != "" {
		t.Fatalf("空参数不应建立覆盖: %q", emptyHint)
	}
}

// TestPoolDialHintStillUsesAccountProxy 验证多 IP 故障转移仍然经账号代理出站：请求成功落到指定目标地址，
// 且代理隧道计数增加，说明出口线路没有改变。
func TestPoolDialHintStillUsesAccountProxy(t *testing.T) {
	// target 是被改连的本地目标服务，代表“同域名的另一个 IP”。
	target := newTarget(t)
	// proxy 是本地 SOCKS5 代理夹具，代表账号绑定的家庭出口。
	proxy := newSocksProxy(t, "", "")
	// hintedAddr 是拨号覆盖要连接的真实地址。
	hintedAddr := strings.TrimPrefix(target.URL, "http://")
	// ctx 携带拨号覆盖；原始目标仍是上传域名，TLS/Host 语义保持不变。
	ctx := WithDialHint(context.Background(), "stream-upload.goofish.com:80", hintedAddr)
	// req 是发往上传域名的请求，由测试用明文 HTTP 代替 HTTPS 以便使用本地目标服务。
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://stream-upload.goofish.com/api/upload.api", nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	// resp 是经代理与拨号覆盖后得到的响应。
	resp, err := NewPool().Client(proxy.endpoint("", ""), 5*time.Second).Do(req)
	if err != nil {
		t.Fatalf("拨号覆盖请求失败: %v", err)
	}
	defer resp.Body.Close()
	// body 是目标服务返回的正文，用于确认请求确实落到覆盖地址。
	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil || string(body) != "target-ok" {
		t.Fatalf("未连接到覆盖地址: %q %v", body, readErr)
	}
	if proxy.tunnels.Load() != 1 {
		t.Fatalf("请求仍须经过账号代理，隧道数=%d", proxy.tunnels.Load())
	}
}

// TestPoolTransportKeepsIdleConnections 验证代理传输放宽了单主机空闲连接数并保留空闲超时，连续上传可复用长连接。
func TestPoolTransportKeepsIdleConnections(t *testing.T) {
	// pool 是新建的隧道 Transport 缓存。
	pool := NewPool()
	// ep 是一个合法的 SOCKS5 端点，用于取出缓存的 Transport。
	ep := Endpoint{Scheme: SchemeSOCKS5, Host: "127.0.0.1", Port: 1080}
	// transport 是该端点对应的 Transport。
	transport := pool.Transport(ep)
	if transport.MaxIdleConnsPerHost != idleConnsPerHost {
		t.Fatalf("单主机空闲连接数=%d 期望 %d", transport.MaxIdleConnsPerHost, idleConnsPerHost)
	}
	if transport.IdleConnTimeout <= 0 {
		t.Fatalf("空闲连接超时必须为正数: %v", transport.IdleConnTimeout)
	}
	// again 是同一端点第二次取出的 Transport，必须与首次相同才能保持连接池。
	again := pool.Transport(ep)
	if again != transport {
		t.Fatal("同一端点必须复用同一个 Transport 才能保持连接池")
	}
	if idleConnsPerHost < 4 {
		t.Fatalf("单主机空闲连接数过低会导致连接随用随关: %d", idleConnsPerHost)
	}
}

// TestDialHintThroughConnectProxy 验证 HTTP CONNECT 代理路径同样应用拨号覆盖。
func TestDialHintThroughConnectProxy(t *testing.T) {
	// target 是被改连的本地目标服务。
	target := newTarget(t)
	// proxy 是本地 CONNECT 代理夹具。
	proxy := newConnectProxy(t, "", "")
	// ctx 携带拨号覆盖：连接目标换成本地地址，域名语义不变。
	ctx := WithDialHint(context.Background(), "stream-upload.goofish.com:80", strings.TrimPrefix(target.URL, "http://"))
	// req 是发往上传域名的请求。
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://stream-upload.goofish.com/api/upload.api", nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	// resp 是经代理与拨号覆盖后得到的响应。
	resp, err := NewPool().Client(proxy.endpoint("", ""), 5*time.Second).Do(req)
	if err != nil {
		t.Fatalf("拨号覆盖请求失败: %v", err)
	}
	defer resp.Body.Close()
	// body 是目标服务返回的正文。
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "target-ok" {
		t.Fatalf("未连接到覆盖地址: %q", body)
	}
}

// TestDialAddressIgnoresNilContextHint 验证没有覆盖时 DialAddress 不影响原有拨号目标。
func TestDialAddressIgnoresNilContextHint(t *testing.T) {
	// literal 是未声明覆盖时对字面 IP 目标的查询结果，必须为空表示保持原地址。
	literal := DialAddress(context.Background(), "203.119.144.20:443")
	if literal != "" {
		t.Fatalf("不应改写字面 IP 目标: %q", literal)
	}
	// addr 用于确认空目标也不会误命中。
	addr := net.JoinHostPort("127.0.0.1", "443")
	// emptyTarget 是空目标配合覆盖时的查询结果，必须为空表示不建立覆盖。
	emptyTarget := DialAddress(WithDialHint(context.Background(), "", addr), "")
	if emptyTarget != "" {
		t.Fatalf("空目标不应命中覆盖: %q", emptyTarget)
	}
}
