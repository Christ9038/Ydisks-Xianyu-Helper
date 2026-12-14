package runtime

import (
	"context"
	"testing"

	"xianyu-go/internal/application/accountproxy"
)

// proxyAwareLogin 是同时具备代理登记能力的账号登录服务替身（其余方法为空）。
type proxyAwareLogin struct {
	// runtimeAccountLoginFake 提供其余账号登录方法的默认实现。
	runtimeAccountLoginFake
	// registered 记录登记的会话代理。
	registered map[string]int64
}

// RegisterQRSessionProxy 记录登记。
func (l *proxyAwareLogin) RegisterQRSessionProxy(sessionID string, proxyID int64) bool {
	if l.registered == nil {
		l.registered = map[string]int64{}
	}
	l.registered[sessionID] = proxyID
	return true
}

// TestAccountLoginTransportForwardsProxyRegistration 验证传输层把代理登记转发给支持它的组合层服务，对不支持的服务安全忽略。
func TestAccountLoginTransportForwardsProxyRegistration(t *testing.T) {
	// aware 是构造出的 proxyAwareLogin 值，供后续调用与断言使用。
	aware := &proxyAwareLogin{}
	if !(accountLoginTransport{service: aware}.RegisterQRSessionProxy("s1", 7)) {
		t.Fatal("支持登记的服务应返回成功")
	}
	if aware.registered["s1"] != 7 {
		t.Fatalf("未转发代理登记: %v", aware.registered)
	}
	// 不支持代理登记的服务不应 panic，且必须报告未登记（让调用方失败即停）。
	if (accountLoginTransport{service: runtimeAccountLoginFake{}}).RegisterQRSessionProxy("s2", 1) {
		t.Fatal("不支持登记的服务必须返回 false")
	}
}

// TestAccountProxiesPortNilSafe 验证未装配服务时不会把 nil 指针包成非空接口。
func TestAccountProxiesPortNilSafe(t *testing.T) {
	if accountProxiesPort(nil) != nil {
		t.Fatal("nil 服务应返回 nil 端口")
	}
	if accountProxiesPort(&accountproxy.Service{}) == nil {
		t.Fatal("非 nil 服务应返回端口")
	}
}

// TestQRLoginTransportProxyUnsupported 验证二维码服务或代理依赖缺失时代理扫码直接失败，而不是回落直连。
func TestQRLoginTransportProxyUnsupported(t *testing.T) {
	// err 保存其失败原因，非空表示 GenerateQRCodeViaProxy 调用失败。
	if _, _, err := (qrLoginTransport{}).GenerateQRCodeViaProxy(context.Background(), 1, 1); err == nil {
		t.Fatal("缺少依赖时必须失败")
	}
}
