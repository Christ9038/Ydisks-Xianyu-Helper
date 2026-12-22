package netguard

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// TestParseTrustedProxies 验证单 IP、CIDR、空项与无效项的解析结果。
func TestParseTrustedProxies(t *testing.T) {
	// prefixes、err 是合法配置的解析结果。
	prefixes, err := ParseTrustedProxies(" 127.0.0.1, 10.1.2.3/8,, ::ffff:192.0.2.1 ")
	if err != nil || len(prefixes) != 3 || prefixes[0].String() != "127.0.0.1/32" || prefixes[1].String() != "10.0.0.0/8" || prefixes[2].String() != "192.0.2.1/32" {
		t.Fatalf("解析=%v err=%v", prefixes, err)
	}
	// empty、emptyErr 是空配置结果。
	if empty, emptyErr := ParseTrustedProxies(""); emptyErr != nil || len(empty) != 0 {
		t.Fatalf("空配置=%v err=%v", empty, emptyErr)
	}
	// invalidErr 是无效项错误，不能部分生效。
	if invalid, invalidErr := ParseTrustedProxies("127.0.0.1,proxy.local"); invalidErr == nil || invalid != nil {
		t.Fatalf("无效配置=%v err=%v", invalid, invalidErr)
	}
}

// TestDialConfiguredContextPolicy 验证邮件等非 HTTP 服务默认可连内网，开启公网限制后拒绝，链路本地始终拒绝。
func TestDialConfiguredContextPolicy(t *testing.T) {
	t.Cleanup(func() { SetDefaultPublicOnly(false) })
	// listener、err 是本机监听器。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	SetDefaultPublicOnly(false)
	// conn、dialErr 是默认策略下的连接结果。
	conn, dialErr := DialConfiguredContext(context.Background(), "tcp", listener.Addr().String(), time.Second)
	if dialErr != nil {
		t.Fatal(dialErr)
	}
	_ = conn.Close()
	// metadataErr 是连接云元数据地址的错误。
	if _, metadataErr := DialConfiguredContext(context.Background(), "tcp", "169.254.169.254:25", time.Second); metadataErr == nil || !strings.Contains(metadataErr.Error(), "目标地址不被允许") {
		t.Fatalf("链路本地应拒绝: %v", metadataErr)
	}
	SetDefaultPublicOnly(true)
	// deniedErr 是公网限制开启后的错误。
	if _, deniedErr := DialConfiguredContext(context.Background(), "tcp", listener.Addr().String(), time.Second); deniedErr == nil || !strings.Contains(deniedErr.Error(), "目标地址不被允许") {
		t.Fatalf("公网限制应拒绝内网: %v", deniedErr)
	}
}
