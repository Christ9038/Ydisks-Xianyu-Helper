package engine

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/egress"
	"xianyu-go/internal/xianyu/renew"
)

// fakeEgress 是测试用代理解析器，记录被查询的账号和超时参数。
type fakeEgress struct {
	// bound 是已绑定代理的账号集合。
	bound map[string]bool
	// timeouts 记录每次查询使用的超时参数。
	timeouts []time.Duration
}

// ClientForAccount 实现 EgressResolver。
func (f *fakeEgress) ClientForAccount(accountID string, timeout time.Duration) (*http.Client, bool) {
	f.timeouts = append(f.timeouts, timeout)
	// 与真实注册表一致：客户端永不为空，bound 只报告账号当前是否绑定。
	return &http.Client{Timeout: timeout}, f.bound[accountID]
}

// TestNewWiresEgressIntoDialerAndRenewer 验证账号把动态路由客户端注入 WebSocket 拨号器和续期服务。
func TestNewWiresEgressIntoDialerAndRenewer(t *testing.T) {
	// resolver 是构造出的 fakeEgress 值，供后续调用与断言使用。
	resolver := &fakeEgress{bound: map[string]bool{"proxied": true}}
	// proxied 保存 New 的返回值。
	proxied := New(Config{CookieID: "proxied", CookieStr: "unb=1", Egress: resolver})
	// dialer、ok 是已绑定代理账号的 WS 拨号器及其类型断言结果。
	dialer, ok := proxied.wsDialer.(defaultDialer)
	if !ok || dialer.httpClient == nil || dialer.httpClient.Timeout != 0 {
		t.Fatalf("绑定代理的账号应向 WS 注入无整体超时的代理客户端: %#v", proxied.wsDialer)
	}
	// svc、ok 是已绑定代理账号的续期服务及其类型断言结果。
	svc, ok := proxied.renewer.(renew.Service)
	if !ok || svc.HTTPClient == nil {
		t.Fatalf("绑定代理的账号应向续期服务注入代理客户端: %#v", proxied.renewer)
	}
	// direct 保存 New 的返回值。
	direct := New(Config{CookieID: "direct", CookieStr: "unb=2", Egress: resolver})
	// d 是未绑定账号的 WS 拨号器：同样拿到动态客户端，由路由表在每次请求时决定直连，绑定变化后无需重建。
	if d := direct.wsDialer.(defaultDialer); d.httpClient == nil {
		t.Fatal("所有账号都应使用动态路由客户端")
	}
	// svc 是未绑定账号的续期服务，同样使用动态客户端。
	if svc := direct.renewer.(renew.Service); svc.HTTPClient == nil {
		t.Fatal("续期应使用动态路由客户端")
	}
}

// TestProxyFailureKeepsCredentialsAndNotifiesOnce 验证代理故障只重试并发一次专用告警，不进入凭证失效状态。
func TestProxyFailureKeepsCredentialsAndNotifiesOnce(t *testing.T) {
	// acc、cleanup 保存 newRunAccount 的返回值。
	acc, _, _, cleanup := newRunAccount(t, &fakeRunMtop{token: "tok-1"})
	defer cleanup()
	acc.dialRetryDelayFn = func(int) time.Duration { return 0 }
	// proxyErr 是构造出的 egress.ProxyError 值，供后续调用与断言使用。
	proxyErr := &egress.ProxyError{Endpoint: "socks5://127.0.0.1:1", Stage: "dial", Err: errors.New("refused")}
	// coordinator 是构造出的 connectionCoordinator 值，供后续调用与断言使用。
	coordinator := &connectionCoordinator{account: acc}
	// err 保存其失败原因，非空表示 coordinator.handleWSOpenFailure 调用失败。
	if err := coordinator.handleWSOpenFailure(context.Background(), proxyErr); err != nil {
		t.Fatalf("代理故障应退避重试: %v", err)
	}
	// state 保存 acc.RuntimeStatus 的返回值。
	if state := acc.RuntimeStatus().State; state != RuntimeReconnecting {
		t.Fatalf("状态=%q，期望重连中而非凭证失效", state)
	}
	acc.runtimeMu.Lock()
	// notified、failures 是代理故障前后的离线通知标记与连接失败计数；代理故障不应累计失败计数。
	notified, failures := acc.offlineNotified, acc.connFailures
	acc.runtimeMu.Unlock()
	if !notified {
		t.Fatal("代理故障应立即发送一次告警")
	}
	if failures != 0 {
		t.Fatalf("代理故障不应累计拨号失败计数: %d", failures)
	}
	// tokenCtx 限制 Token 阶段的退避等待，避免测试真实等待 30 秒以上；超时即说明走到了退避分支。
	tokenCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	// retry 保存 coordinator.handleTokenAcquisitionFailure 的返回值；err 保存其失败原因，非空表示 coordinator.handleTokenAcquisitionFailure 调用失败。
	retry, err := coordinator.handleTokenAcquisitionFailure(tokenCtx, &fakeWSConn{closeCh: make(chan struct{})}, proxyErr)
	if retry || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Token 阶段代理故障应进入退避等待: retry=%v err=%v", retry, err)
	}
	// state 保存 acc.RuntimeStatus 的返回值。
	if state := acc.RuntimeStatus().State; state != RuntimeReconnecting {
		t.Fatalf("状态=%q，期望重连中", state)
	}
}

// TestCancelledProxyDialDoesNotAlert 验证账号被停止或重启（上下文已取消）时，代理拨号错误不会被当作代理故障：
// 不发代理不可用告警，也不设置离线已通知标记（否则会压住之后真正的离线通知）。
func TestCancelledProxyDialDoesNotAlert(t *testing.T) {
	// acc 是被测的账号运行时。 cleanup 释放临时测试库，由 defer 调用。
	acc, _, _, cleanup := newRunAccount(t, &fakeRunMtop{token: "tok-1"})
	defer cleanup()
	acc.dialRetryDelayFn = func(int) time.Duration { return 0 }
	// proxyErr 是被取消的拨号返回的代理错误。
	proxyErr := &egress.ProxyError{Endpoint: "socks5://127.0.0.1:1", Stage: "dial", Err: context.Canceled}
	// coordinator 是被测的连接协调器。
	coordinator := &connectionCoordinator{account: acc}
	// ctx 是已取消的账号上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// err 是拨号失败的处理结果；取消后不应走代理告警分支。
	_ = coordinator.handleWSOpenFailure(ctx, proxyErr)
	acc.runtimeMu.Lock()
	// notified 表示是否已发出离线/代理告警。
	notified := acc.offlineNotified
	acc.runtimeMu.Unlock()
	if notified {
		t.Fatal("取消不应触发代理不可用告警")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := coordinator.handleTokenAcquisitionFailure(ctx, &fakeWSConn{closeCh: make(chan struct{})}, proxyErr); err == nil {
		t.Fatal("取消应返回上下文错误")
	}
	acc.runtimeMu.Lock()
	notified = acc.offlineNotified
	acc.runtimeMu.Unlock()
	if notified {
		t.Fatal("Token 阶段取消同样不应触发代理告警")
	}
}
