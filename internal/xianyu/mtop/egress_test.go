package mtop

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"xianyu-go/internal/xianyu/egress"
)

// fakeResolver 是测试用解析器：只为 boundAccount 返回给定传输，blockedAccount 被隔离。
type fakeResolver struct {
	// boundAccount 是绑定了代理的本地账号 ID。
	boundAccount string
	// blockedAccount 是被隔离的本地账号 ID。
	blockedAccount string
	// transport 是绑定账号使用的传输。
	transport http.RoundTripper
}

// TransportForAccount 实现 TransportResolver。
func (f fakeResolver) TransportForAccount(id string) (http.RoundTripper, bool, error) {
	if id == f.blockedAccount && id != "" {
		return nil, false, egress.ErrProxyUnavailable
	}
	if id == f.boundAccount {
		return f.transport, true, nil
	}
	return nil, false, nil
}

// AnyBound 实现 TransportResolver：测试解析器总是存在绑定。
func (f fakeResolver) AnyBound() bool { return true }

// TestRoutingTransportSelectsByAccountScope 验证按账号作用域路由：绑定走代理，未绑定直连，隔离与漏标失败即停。
func TestRoutingTransportSelectsByAccountScope(t *testing.T) {
	// direct 是直连目标收到的请求数。
	var direct atomic.Int64
	// server 是直连目标。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		direct.Add(1)
		_, _ = io.WriteString(w, "direct")
	}))
	defer server.Close()
	// proxied 是代理传输收到的请求数。
	var proxied atomic.Int64
	egress.InstallResolver(fakeResolver{boundAccount: "bound", blockedAccount: "blocked", transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		proxied.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(http.NoBody), Header: http.Header{}}, nil
	})})
	defer egress.InstallResolver(nil)
	if !egress.ResolverInstalled() {
		t.Fatal("解析器应已安装")
	}
	// client 保存 httpClient 的返回值。
	client := (&ClientImpl{}).httpClient()
	// do 以给定账号作用域发请求。
	do := func(account string) error {
		// req 是发往测试目标的 HTTP 请求。
		req, _ := http.NewRequestWithContext(WithAccountScope(context.Background(), account), http.MethodGet, server.URL, nil)
		req.Header.Set("Cookie", "unb=whatever")
		// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。 resp 是 HTTP 响应，使用后必须关闭 Body。
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("bound"); err != nil || proxied.Load() != 1 {
		t.Fatalf("绑定账号应走代理: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("free"); err != nil || direct.Load() != 1 {
		t.Fatalf("未绑定账号应直连: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("blocked"); !errors.Is(err, egress.ErrProxyUnavailable) {
		t.Fatalf("被隔离账号必须失败: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do(""); !errors.Is(err, egress.ErrAccountScopeMissing) {
		t.Fatalf("漏标账号作用域必须被拒绝: %v", err)
	}
	if direct.Load() != 1 {
		t.Errorf("失败即停的请求不得到达直连目标，直连数 = %d", direct.Load())
	}
}

// TestRoutingTransportProxyErrorDoesNotFallBack 验证代理传输返回错误时不会改走直连。
func TestRoutingTransportProxyErrorDoesNotFallBack(t *testing.T) {
	// direct 是 atomic.Int64 类型的待填充变量，由后续流程写入。
	var direct atomic.Int64
	// server 保存 httptest.NewServer 的返回值。
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { direct.Add(1) }))
	defer server.Close()
	// boom 保存 errors.New 的返回值。
	boom := errors.New("proxy down")
	egress.InstallResolver(fakeResolver{boundAccount: "bound", transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, boom })})
	defer egress.InstallResolver(nil)
	// req 保存 http.NewRequest 的返回值。
	req, _ := http.NewRequestWithContext(WithAccountScope(context.Background(), "bound"), http.MethodGet, server.URL, nil)
	req.Header.Set("Cookie", "unb=bound")
	// err 保存其失败原因，非空表示 httpClient 调用失败。
	if _, err := (&ClientImpl{}).httpClient().Do(req); !errors.Is(err, boom) {
		t.Fatalf("期望代理错误透传: %v", err)
	}
	if direct.Load() != 0 {
		t.Fatal("代理失败不得回落直连")
	}
}

// TestInstallTransportResolverNilClears 验证传 nil 会清除解析器。
func TestInstallTransportResolverNilClears(t *testing.T) {
	egress.InstallResolver(fakeResolver{})
	egress.InstallResolver(nil)
	if egress.ResolverInstalled() {
		t.Fatal("传 nil 应清除解析器")
	}
}

// TestScopeGuardTransportAppliesToInjectedClients 验证作用域守卫对注入了测试传输的客户端同样生效：
// 存在代理绑定时带 Cookie 却未声明账号的请求在到达传输之前失败；声明了账号或没有 Cookie 的请求照常放行。
func TestScopeGuardTransportAppliesToInjectedClients(t *testing.T) {
	// reached 统计到达底层传输的请求数。
	var reached atomic.Int64
	// client 是注入了测试传输的 MTOP 客户端，经 httpClient() 获得带守卫的传输。
	client := (&ClientImpl{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		reached.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(http.NoBody), Header: http.Header{}}, nil
	})}}).httpClient()
	// do 发出一个请求；account 为空表示不声明账号，cookie 为空表示不带 Cookie。
	do := func(account, cookie string) error {
		// req 是发往被测传输的 HTTP 请求。
		req, _ := http.NewRequestWithContext(WithAccountScope(context.Background(), account), http.MethodGet, "http://example.invalid/", nil)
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
	// 未安装解析器：不限制。
	egress.InstallResolver(nil)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("", "unb=1"); err != nil {
		t.Fatalf("未安装解析器时不应限制: %v", err)
	}
	// 安装“存在绑定”的解析器后：漏标被拒绝且不到达传输。
	egress.InstallResolver(fakeResolver{boundAccount: "bound"})
	defer egress.InstallResolver(nil)
	// before 是请求前到达底层传输的次数，用于断言被拒请求没有到达传输。
	before := reached.Load()
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("", "unb=1"); !errors.Is(err, egress.ErrAccountScopeMissing) || reached.Load() != before {
		t.Fatalf("漏标必须在到达传输前失败: err=%v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("acc", "unb=1"); err != nil {
		t.Fatalf("声明了账号的请求应放行: %v", err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := do("", ""); err != nil {
		t.Fatalf("没有 Cookie 的匿名请求应放行: %v", err)
	}
}
