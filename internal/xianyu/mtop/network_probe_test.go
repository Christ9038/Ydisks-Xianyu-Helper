package mtop

import (
	"bytes"
	"context"
	"net"
	"strings"
	"syscall"
	"testing"
)

// TestProbeGatewayNetworkReportsBothFamilies 验证探测分别报告 IPv4 成功和 IPv6 路由失败，并关闭成功建立的连接。
func TestProbeGatewayNetworkReportsBothFamilies(t *testing.T) {
	// output 保存命令生成的诊断。
	var output bytes.Buffer
	// networks 记录拨号顺序。
	var networks []string
	// conn 和 peer 模拟成功建立的连接。
	conn, peer := net.Pipe()
	defer peer.Close()
	// dial 分别模拟 IPv4 建连成功与 IPv6 失败，记录真实拨号参数。
	dial := func(_ context.Context, network, address string) (net.Conn, error) {
		networks = append(networks, network)
		if address != "h5api.m.goofish.com:443" {
			t.Fatalf("拨号目标错误：%s", address)
		}
		if network == "tcp4" {
			return conn, nil
		}
		return nil, syscall.ENETUNREACH
	}
	probeGatewayNetwork(context.Background(), &output, dial)
	if len(networks) != 2 || networks[0] != "tcp4" || networks[1] != "tcp6" {
		t.Fatalf("预期分别探测两个地址族：%v", networks)
	}
	if !strings.Contains(output.String(), "tcp4: connected") || !strings.Contains(output.String(), "tcp6: failed") {
		t.Fatalf("诊断结果缺失：%s", output.String())
	}
	// 另一端在探测结束后应看到连接已关闭。
	if _, writeErr := peer.Write([]byte("fixture")); writeErr == nil {
		t.Fatal("探测未关闭已建立的连接")
	}
}
