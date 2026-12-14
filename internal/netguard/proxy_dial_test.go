package netguard

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

// TestProxyHostAllowed 验证代理主机策略：链路本地、云元数据、未指定与组播始终拒绝；回环和局域网在非公网模式下允许，公网模式下只允许公网。
func TestProxyHostAllowed(t *testing.T) {
	// old 保存原公网限制开关，测试结束恢复。
	old := DefaultPublicOnly()
	defer SetDefaultPublicOnly(old)
	// cases 是地址及其在两种模式下的期望。
	cases := []struct {
		ip                 string
		allowed, publicHit bool
	}{
		{"169.254.169.254", false, false},
		{"169.254.1.1", false, false},
		{"fe80::1", false, false},
		{"0.0.0.0", false, false},
		{"0.1.2.3", false, false},
		{"224.0.0.1", false, false},
		{"240.0.0.1", false, false},
		{"ff02::1", false, false},
		{"::", false, false},
		{"127.0.0.1", true, false},
		{"::1", true, false},
		{"192.168.1.10", true, false},
		{"10.0.0.5", true, false},
		{"8.8.8.8", true, true},
		{"::ffff:169.254.169.254", false, false},
	}
	// c 是表驱动用例中的当前条目，含输入与期望。
	for _, c := range cases {
		// ip 是被测代理探测出的出口 IP。
		ip := net.ParseIP(c.ip)
		SetDefaultPublicOnly(false)
		// got 是被测函数的实际输出，用来与期望值比较。
		if got := ProxyHostAllowed(ip); got != c.allowed {
			t.Errorf("非公网模式 ProxyHostAllowed(%s) = %v, 期望 %v", c.ip, got, c.allowed)
		}
		SetDefaultPublicOnly(true)
		// got 是被测函数的实际输出，用来与期望值比较。
		if got := ProxyHostAllowed(ip); got != (c.allowed && c.publicHit) {
			t.Errorf("公网模式 ProxyHostAllowed(%s) = %v, 期望 %v", c.ip, got, c.allowed && c.publicHit)
		}
	}
	if ProxyHostAllowed(nil) {
		t.Error("无效 IP 必须拒绝")
	}
}

// TestDialProxyContext 验证代理拨号：回环代理在非公网模式可连、公网模式被拒；链路本地地址在任何模式下都被拒绝且不发起连接。
func TestDialProxyContext(t *testing.T) {
	// old 保存原公网限制开关，测试结束恢复。
	old := DefaultPublicOnly()
	defer SetDefaultPublicOnly(old)
	// listener 是本地被连接的目标。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			// acceptErr 是监听器 Accept 的错误；监听器关闭后返回，用来结束接收循环。 conn 是测试中建立或接受的 TCP 连接，用完必须关闭。
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	// address 是回环目标地址。
	address := listener.Addr().String()
	// ctx 是本用例使用的请求上下文。
	ctx := context.Background()
	SetDefaultPublicOnly(false)
	// conn 是测试中建立或接受的 TCP 连接，用完必须关闭。 err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	conn, err := DialProxyContext(ctx, "tcp", address, time.Second)
	if err != nil {
		t.Fatalf("非公网模式应允许回环代理: %v", err)
	}
	_ = conn.Close()
	SetDefaultPublicOnly(true)
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := DialProxyContext(ctx, "tcp", address, time.Second); err == nil || !strings.Contains(err.Error(), "代理地址不被允许") {
		t.Fatalf("公网模式应拒绝回环代理: %v", err)
	}
	SetDefaultPublicOnly(false)
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := DialProxyContext(ctx, "tcp", "169.254.169.254:80", time.Second); err == nil || !strings.Contains(err.Error(), "代理地址不被允许") {
		t.Fatalf("链路本地地址必须始终被拒绝: %v", err)
	}
}

// TestProxyHostAlwaysDenied 验证始终拒绝网段与是否开启“仅公网”无关，且回环、局域网、公网地址不在其中。
func TestProxyHostAlwaysDenied(t *testing.T) {
	// cases 是地址及其是否应被始终拒绝。
	cases := map[string]bool{
		"169.254.169.254": true, "fe80::1": true, "0.0.0.0": true, "224.0.0.1": true, "240.0.0.1": true, "::ffff:169.254.169.254": true,
		"127.0.0.1": false, "192.168.1.1": false, "10.0.0.1": false, "8.8.8.8": false, "2001:db8::1": false,
	}
	// ip、want 是遍历 cases 时的地址与期望结果。
	for ip, want := range cases {
		// got 是被测函数对该地址的判定结果。
		if got := ProxyHostAlwaysDenied(net.ParseIP(ip)); got != want {
			t.Errorf("%s: 期望 %v，得到 %v", ip, want, got)
		}
	}
	if !ProxyHostAlwaysDenied(nil) {
		t.Error("无效地址应按拒绝处理")
	}
}
