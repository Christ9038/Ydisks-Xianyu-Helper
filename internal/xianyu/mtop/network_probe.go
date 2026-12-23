package mtop

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"time"
)

// gatewayAddress 是 MTOP 网关用于探测和出站地址族选择的唯一目标。
const gatewayAddress = "h5api.m.goofish.com:443"

// preferGatewayIPv4 记录本次服务启动的探测结论，多个并发拨号可安全读取。
var preferGatewayIPv4 atomic.Bool

// gatewayConnectivity 保存同一次探测中两个地址族的 TCP 建连结果。
type gatewayConnectivity struct {
	// ipv4 和 ipv6 表示对应地址族已完成 TCP 握手。
	ipv4, ipv6 bool
}

// ProbeGatewayNetwork 分别检查闲鱼 MTOP 网关的 IPv4 和 IPv6 直连 TCP 连通性，并将诊断写到 output。
// 每种地址族最多等待三秒；探测只建连，不发送 HTTP 请求，不使用账号或代理配置。
func ProbeGatewayNetwork(ctx context.Context, output io.Writer) error {
	// dialer 对两次独立拨号分别应用短超时。
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	// reportErr 保存诊断写入错误；手工命令只报告连通性。
	_, reportErr := probeGatewayNetwork(ctx, output, dialer.DialContext)
	return reportErr
}

// ConfigureGatewayNetwork 在启动时探测直连路径，返回 MTOP 当前选用的地址族策略。
func ConfigureGatewayNetwork(ctx context.Context, output io.Writer) string {
	// dialer 与手工命令采用相同的逐地址族超时。
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	// connectivity 保存两个探测结果；reportErr 非空时保留双栈拨号。
	connectivity, reportErr := probeGatewayNetwork(ctx, output, dialer.DialContext)
	// preferIPv4 仅在已证实 IPv4 可用且 IPv6 建连失败时生效。
	preferIPv4 := reportErr == nil && connectivity.ipv4 && !connectivity.ipv6
	preferGatewayIPv4.Store(preferIPv4)
	if preferIPv4 {
		return "prefer_ipv4"
	}
	return "auto"
}

// probeGatewayNetwork 输出探测模式、固定网关和逐地址族的建连结果。
func probeGatewayNetwork(ctx context.Context, output io.Writer, dial func(context.Context, string, string) (net.Conn, error)) (gatewayConnectivity, error) {
	// connectivity 只记录已完成握手的地址族。
	var connectivity gatewayConnectivity
	// writeErr 表示探测报告的输出目标无法接收标题。
	if _, writeErr := fmt.Fprintf(output, "MTOP gateway %s (direct TCP)\n", gatewayAddress); writeErr != nil {
		return connectivity, writeErr
	}
	// network 同时用作拨号网络和输出中的地址族标签。
	for _, network := range []string{"tcp4", "tcp6"} {
		// conn 仅用于检查 TCP 握手；dialErr 保留 DNS 或系统路由的诊断信息。
		conn, dialErr := dial(ctx, network, gatewayAddress)
		// result 是当前地址族的连通状态或底层拨号诊断。
		result := "connected"
		if dialErr != nil {
			result = fmt.Sprintf("failed (%v)", dialErr)
		} else {
			_ = conn.Close()
			if network == "tcp4" {
				connectivity.ipv4 = true
			} else {
				connectivity.ipv6 = true
			}
		}
		// writeErr 表示当前地址族的报告无法写入。
		if _, writeErr := fmt.Fprintf(output, "%s: %s\n", network, result); writeErr != nil {
			return connectivity, writeErr
		}
	}
	return connectivity, nil
}
