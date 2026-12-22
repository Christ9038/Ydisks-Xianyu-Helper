package mtop

import (
	"context"
	"fmt"
	"io"
	"net"
	"time"
)

// ProbeGatewayNetwork 分别检查闲鱼 MTOP 网关的 IPv4 和 IPv6 直连 TCP 连通性，并将诊断写到 output。
// 每种地址族最多等待三秒；探测只建连，不发送 HTTP 请求，不使用账号或代理配置。
func ProbeGatewayNetwork(ctx context.Context, output io.Writer) error {
	// dialer 对两次独立拨号分别应用短超时。
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	return probeGatewayNetwork(ctx, output, dialer.DialContext)
}

// probeGatewayNetwork 输出探测模式、固定网关和逐地址族的建连结果。
func probeGatewayNetwork(ctx context.Context, output io.Writer, dial func(context.Context, string, string) (net.Conn, error)) error {
	// gateway 是正常 MTOP 请求使用的公网网关和 HTTPS 端口。
	const gateway = "h5api.m.goofish.com:443"
	// writeErr 表示探测报告的输出目标无法接收标题。
	if _, writeErr := fmt.Fprintf(output, "MTOP gateway %s (direct TCP)\n", gateway); writeErr != nil {
		return writeErr
	}
	// network 同时用作拨号网络和输出中的地址族标签。
	for _, network := range []string{"tcp4", "tcp6"} {
		// conn 仅用于检查 TCP 握手；dialErr 保留 DNS 或系统路由的诊断信息。
		conn, dialErr := dial(ctx, network, gateway)
		// result 是当前地址族的连通状态或底层拨号诊断。
		result := "connected"
		if dialErr != nil {
			result = fmt.Sprintf("failed (%v)", dialErr)
		} else {
			_ = conn.Close()
		}
		// writeErr 表示当前地址族的报告无法写入。
		if _, writeErr := fmt.Fprintf(output, "%s: %s\n", network, result); writeErr != nil {
			return writeErr
		}
	}
	return nil
}
