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
	if writeErr := probeGatewayNetwork(context.Background(), &output, dial); writeErr != nil {
		t.Fatal(writeErr)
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
	writeErr := probeGatewayNetwork(context.Background(), output, dial)
	if !errors.Is(writeErr, io.ErrClosedPipe) || dialCount != 1 {
		t.Fatalf("输出失败应停止探测：err=%v dialCount=%d", writeErr, dialCount)
	}
	if writeErr = probeGatewayNetwork(context.Background(), output, dial); !errors.Is(writeErr, io.ErrClosedPipe) || dialCount != 1 {
		t.Fatalf("标题写入失败时不应拨号：err=%v dialCount=%d", writeErr, dialCount)
	}
}
