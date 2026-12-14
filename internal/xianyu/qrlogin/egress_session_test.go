package qrlogin

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// countingTransport 统计经过它的请求数，并总是返回固定错误，避免任何真实网络访问。
type countingTransport struct {
	// calls 是被调用次数。
	calls atomic.Int64
	// err 是每次请求返回的错误。
	err error
}

// RoundTrip 实现 http.RoundTripper。
func (c *countingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.calls.Add(1)
	return nil, c.err
}

// TestClientForPrefersSessionClient 验证会话专属客户端优先，没有时回落到 Manager 默认客户端。
func TestClientForPrefersSessionClient(t *testing.T) {
	// manager 保存 NewManager 的返回值。
	manager := NewManager(nil)
	defer func() { _ = manager.CloseContext(context.Background()) }()
	if manager.clientFor(nil) != manager.httpc || manager.clientFor(&Session{}) != manager.httpc {
		t.Fatal("没有会话客户端时应使用 Manager 默认客户端")
	}
	// own 是构造出的 http.Client 值，供后续调用与断言使用。
	own := &http.Client{}
	if manager.clientFor(&Session{httpc: own}) != own {
		t.Fatal("会话客户端应优先")
	}
}

// TestGenerateQRCodeViaUsesProvidedClientAndNeverFallsBack 验证二维码会话的平台请求只经调用方给出的客户端，
// 代理故障时直接失败，Manager 默认（直连）客户端一次都不会被使用。
func TestGenerateQRCodeViaUsesProvidedClientAndNeverFallsBack(t *testing.T) {
	// manager 保存 NewManager 的返回值。
	manager := NewManager(nil)
	defer func() { _ = manager.CloseContext(context.Background()) }()
	// direct 是默认直连传输，必须保持零调用。
	direct := &countingTransport{err: errors.New("direct must not be used")}
	manager.httpc = &http.Client{Transport: direct, Timeout: time.Second}
	// proxied 模拟代理不可用的会话客户端。
	proxyErr := errors.New("proxy unavailable")
	// proxied 是构造出的 countingTransport 值，供后续调用与断言使用。
	proxied := &countingTransport{err: proxyErr}
	// err 保存其失败原因，非空表示 manager.GenerateQRCodeVia 调用失败。
	_, _, err := manager.GenerateQRCodeVia(context.Background(), &http.Client{Transport: proxied, Timeout: time.Second})
	if !errors.Is(err, proxyErr) {
		t.Fatalf("应返回代理错误: %v", err)
	}
	if proxied.calls.Load() == 0 || direct.calls.Load() != 0 {
		t.Fatalf("请求必须只经会话客户端: proxied=%d direct=%d", proxied.calls.Load(), direct.calls.Load())
	}
}

// TestStartCredentialVerificationViaStoresClient 验证续期验证会话保存调用方给出的客户端。
func TestStartCredentialVerificationViaStoresClient(t *testing.T) {
	// manager 保存 NewManager 的返回值。
	manager := NewManager(nil)
	defer func() { _ = manager.CloseContext(context.Background()) }()
	// own 是构造出的 http.Client 值，供后续调用与断言使用。
	own := &http.Client{}
	// sessionID 保存 manager.StartCredentialVerificationVia 的返回值；err 保存其失败原因，非空表示 manager.StartCredentialVerificationVia 调用失败。
	sessionID, err := manager.StartCredentialVerificationVia(context.Background(), own, "unb=1", nil, "https://passport.example.invalid/other")
	if err != nil {
		t.Fatal(err)
	}
	manager.mu.Lock()
	// sess 是被测会话对象，用于断言其专属客户端被清理或保留。
	sess := manager.sessions[sessionID]
	manager.mu.Unlock()
	if sess == nil || sess.httpc != own {
		t.Fatal("验证会话应保存调用方给出的客户端")
	}
}
