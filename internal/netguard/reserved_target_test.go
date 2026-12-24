package netguard

import (
	"errors"
	"testing"
	"time"
)

// TestConfiguredClientRejectsReservedTargets 验证未开启公网限制时也不能访问云元数据等保留地址。
func TestConfiguredClientRejectsReservedTargets(t *testing.T) {
	// client 是允许内网的策略客户端。
	client := PolicyHTTPClient(NewOutboundPolicy(false), time.Second)
	// target 是链路本地目标的不同写法。
	for _, target := range []string{"http://169.254.169.254/latest", "http://[::ffff:169.254.169.254]/latest"} {
		// response、err 应为拒绝错误。
		response, err := client.Get(target)
		if response != nil {
			_ = response.Body.Close()
		}
		if !errors.Is(err, errReservedTarget) {
			t.Fatalf("target=%s err=%v", target, err)
		}
	}
	// address、denied 是拨号地址与是否应拒绝。
	for address, denied := range map[string]bool{"127.0.0.1:80": false, "192.168.1.2:80": false, "[fe80::1%en0]:80": true, "bad": true} {
		if err := rejectReservedTarget("tcp", address, nil); (err != nil) != denied { // err 是校验结果。
			t.Fatalf("address=%s err=%v", address, err)
		}
	}
}
