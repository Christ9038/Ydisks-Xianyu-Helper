package mtop

import (
	"bytes"
	"context"
	"errors"
	"io"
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
	// writeErr 表示隔离测试的输出缓冲区未能接收探测结果。
	// connectivity 保存成功握手的地址族，writeErr 说明报告是否写入失败。
	connectivity, writeErr := probeGatewayNetwork(context.Background(), &output, dial)
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	if !connectivity.ipv4 || connectivity.ipv6 {
		t.Fatalf("预期只有 IPv4 可用：%+v", connectivity)
	}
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

// TestProbeGatewayNetworkReportsOutputFailure 验证报告写入失败会停止后续拨号并向调用方返回错误。
func TestProbeGatewayNetworkReportsOutputFailure(t *testing.T) {
	// output、reader 模拟读取端在首个拨号期间关闭的输出管道。
	reader, output := io.Pipe()
	defer output.Close()
	// headerRead 由读取方在收到标题后关闭，避免在首次写入过程中关闭管道。
	headerRead := make(chan struct{})
	go func() {
		// header 保存探测先写出的固定标题。
		header := make([]byte, len("MTOP gateway h5api.m.goofish.com:443 (direct TCP)\n"))
		_, _ = io.ReadFull(reader, header)
		close(headerRead)
	}()
	// dialCount 确认只有第一个地址族被尝试。
	dialCount := 0
	// dial 模拟收到第一条探测结果之前管道的读取方退出。
	dial := func(context.Context, string, string) (net.Conn, error) {
		<-headerRead
		_ = reader.Close()
		dialCount++
		return nil, syscall.ENETUNREACH
	}
	// writeErr 是探测输出管道关闭后返回的错误。
	_, writeErr := probeGatewayNetwork(context.Background(), output, dial)
	if !errors.Is(writeErr, io.ErrClosedPipe) || dialCount != 1 {
		t.Fatalf("输出失败应停止探测：err=%v dialCount=%d", writeErr, dialCount)
	}
	if _, writeErr = probeGatewayNetwork(context.Background(), output, dial); !errors.Is(writeErr, io.ErrClosedPipe) || dialCount != 1 {
		t.Fatalf("标题写入失败时不应拨号：err=%v dialCount=%d", writeErr, dialCount)
	}
}

// TestDialGatewayPrefersIPv4WhenSelected 验证作用域、IPv4 成功和双栈回退的拨号次序。
func TestDialGatewayPrefersIPv4WhenSelected(t *testing.T) {
	// cases 记录网关选择及预期 TCP 握手次序；其他地址可代表代理端点。
	cases := []struct {
		// address 是 HTTP 传输给拨号器的有效目标。
		address string
		// prefer 表示启动阶段选用了 IPv4 优先。
		prefer bool
		// failIPv4 控制 IPv4 优先拨号是否成功。
		failIPv4 bool
		// want 是拨号器收到的网络序列。
		want string
	}{
		{gatewayAddress, true, false, "tcp4"},
		{gatewayAddress, true, true, "tcp4,tcp"},
		{gatewayAddress, false, false, "tcp"},
		{"proxy.example:8080", true, false, "tcp"},
	}
	// testCase 是当前模拟的 TCP 拨号配置。
	for _, testCase := range cases {
		// networks 收集传输实际选择的地址族。
		var networks []string
		// conn、peer 提供无需网络的成功连接。
		conn, peer := net.Pipe()
		// dial 模拟优先握手的结果并验证地址始终保持原样。
		dial := func(_ context.Context, network, address string) (net.Conn, error) {
			if address != testCase.address {
				t.Fatalf("拨号目的发生改变：%s", address)
			}
			networks = append(networks, network)
			if network == "tcp4" && testCase.failIPv4 {
				return nil, syscall.ENETUNREACH
			}
			return conn, nil
		}
		// actual 和 dialErr 保存最终选用的连接与拨号链路结果。
		actual, dialErr := dialGateway(t.Context(), "tcp", testCase.address, testCase.prefer, dial)
		_ = conn.Close()
		_ = peer.Close()
		if dialErr != nil || actual != conn || strings.Join(networks, ",") != testCase.want {
			t.Fatalf("预期拨号顺序 %s，实际 %v：%v", testCase.want, networks, dialErr)
		}
	}
}
