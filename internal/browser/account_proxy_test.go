package browser

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// fakeProxyResolver 是测试用账号代理解析器。
type fakeProxyResolver struct {
	// addr 是返回的中继地址。
	addr string
	// bound 是已绑定代理的账号。
	bound map[string]bool
	// err 非空时对已绑定账号返回该错误。
	err error
}

// RelayAddrForAccount 实现 AccountProxyResolver。
func (f fakeProxyResolver) RelayAddrForAccount(id string) (string, bool, error) {
	if !f.bound[id] {
		return "", false, nil
	}
	return f.addr, f.err == nil, f.err
}

// TestWithProxyServer 验证 --proxy-server 的替换与位置参数保持在末尾。
func TestWithProxyServer(t *testing.T) {
	// got 保存 withProxyServer 的返回值。
	got := withProxyServer([]string{"--a", "--proxy-server=http://old:1", "--b"}, "http://127.0.0.1:9")
	// want 是构造出的 []string 值，供后续调用与断言使用。
	if want := []string{"--a", "--b", "--proxy-server=http://127.0.0.1:9"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	got = withProxyServer([]string{"--a", "--proxy-server=http://old:1", "about:blank"}, "http://127.0.0.1:9")
	// want 是构造出的 []string 值，供后续调用与断言使用。
	if want := []string{"--a", "--proxy-server=http://127.0.0.1:9", "about:blank"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("位置参数应保持在最后: got %v want %v", got, want)
	}
	// got 保存 withProxyServer 的返回值。
	if got := withProxyServer(nil, "http://x"); len(got) != 1 {
		t.Fatalf("空参数应只含代理参数: %v", got)
	}
}

// TestLaunchArgsForAccountProxy 验证绑定代理的账号使用中继并覆盖环境代理，未绑定账号保持原参数，中继错误不回落直连。
func TestLaunchArgsForAccountProxy(t *testing.T) {
	t.Setenv("CAPTCHA_BROWSER_PROXY", "http://env-proxy:3128")
	// manager 保存 NewManager 的返回值。
	manager := NewManager(nil)
	// direct 保存 manager.launchArgsFor 的返回值；err 保存其失败原因，非空表示 manager.launchArgsFor 调用失败。
	direct, err := manager.launchArgsFor("any")
	if err != nil || !strings.Contains(strings.Join(direct, " "), "--proxy-server=http://env-proxy:3128") {
		t.Fatalf("未安装解析器应保持原行为: %v %v", direct, err)
	}
	manager.UseAccountProxies(fakeProxyResolver{addr: "127.0.0.1:5555", bound: map[string]bool{"bound": true}})
	// bound 保存 manager.launchArgsFor 的返回值；err 保存其失败原因，非空表示 manager.launchArgsFor 调用失败。
	bound, err := manager.launchArgsFor("bound")
	// joined 保存 strings.Join 的返回值。
	joined := strings.Join(bound, " ")
	if err != nil || !strings.Contains(joined, "--proxy-server=http://127.0.0.1:5555") || strings.Contains(joined, "env-proxy") {
		t.Fatalf("绑定账号应只使用中继: %v %v", bound, err)
	}
	// unbound 保存 manager.launchArgsFor 的返回值；err 保存其失败原因，非空表示 manager.launchArgsFor 调用失败。
	unbound, err := manager.launchArgsFor("free")
	if err != nil || !strings.Contains(strings.Join(unbound, " "), "env-proxy") {
		t.Fatalf("未绑定账号应保持原参数: %v %v", unbound, err)
	}
	// args 保存 manager.launchArgsFor 的返回值；err 保存其失败原因，非空表示 manager.launchArgsFor 调用失败。
	if args, err := manager.launchArgsFor(""); err != nil || len(args) == 0 {
		t.Fatalf("空账号 ID 应按直连处理: %v %v", args, err)
	}
	manager.UseAccountProxies(fakeProxyResolver{bound: map[string]bool{"bound": true}, err: errors.New("relay down")})
	// err 保存其失败原因，非空表示 manager.launchArgsFor 调用失败。
	if _, err := manager.launchArgsFor("bound"); err == nil {
		t.Fatal("中继不可用时必须返回错误而不是直连")
	}
	// err 保存其失败原因，非空表示 manager.accountProxyServer 调用失败。
	if _, err := manager.accountProxyServer("bound"); err == nil {
		t.Fatal("accountProxyServer 应透传中继错误")
	}
	manager.UseAccountProxies(nil)
	// server 保存 manager.accountProxyServer 的返回值；err 保存其失败原因，非空表示 manager.accountProxyServer 调用失败。
	if server, err := manager.accountProxyServer("bound"); err != nil || server != "" {
		t.Fatalf("清除解析器后应直连: %q %v", server, err)
	}
}

// TestEvictAccountsRemovesEntriesEvenWhenActive 验证代理变更驱逐会移除仍有租约的条目，其他账号不受影响。
func TestEvictAccountsRemovesEntriesEvenWhenActive(t *testing.T) {
	// manager 保存 NewManager 的返回值。
	manager := NewManager(nil)
	manager.pool["a1"] = &poolEntry{cookieID: "a1", active: 2}
	manager.pool["a2"] = &poolEntry{cookieID: "a2"}
	manager.pool["keep"] = &poolEntry{cookieID: "keep"}
	manager.EvictAccounts([]string{"a1", "a2", "missing"})
	// ok 表示被驱逐账号 a1 是否仍留在连接池中，应为否。
	if _, ok := manager.pool["a1"]; ok {
		t.Fatal("有租约的条目也必须被驱逐")
	}
	// ok 表示被驱逐账号 a2 是否仍留在连接池中，应为否。
	if _, ok := manager.pool["a2"]; ok {
		t.Fatal("a2 应被驱逐")
	}
	// ok 表示未受影响的账号 keep 是否仍留在连接池中，应为是。
	if _, ok := manager.pool["keep"]; !ok {
		t.Fatal("无关账号不应被驱逐")
	}
}
