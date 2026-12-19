package engine

import (
	"math"
	"strconv"
	"strings"

	"xianyu-go/internal/llmclient"
)

// parseOptionalAITemperature 解析全局采样温度配置：留空或超出当前协议范围时返回 nil，沿用协议默认行为。
func parseOptionalAITemperature(raw, protocol string) *float64 {
	// trimmed 是去除首尾空白后的采样温度文本。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	// parsed、err 保存解析后的浮点数值与格式错误。
	parsed, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed < 0 {
		return nil
	}
	// maxAllowed 是当前协议允许的温度上限（OpenAI 为 2，Anthropic 为 1）。
	maxAllowed := 2.0
	if protocol == llmclient.ProtocolAnthropic {
		maxAllowed = 1.0
	}
	if parsed > maxAllowed {
		return nil
	}
	return &parsed
}

// requestForEndpointProtocol 避免主备跨协议切换时把超出 Anthropic 上限的温度透传给 Anthropic 端点。
func requestForEndpointProtocol(req llmclient.Request, protocol string) llmclient.Request {
	if protocol == llmclient.ProtocolAnthropic && req.Temperature != nil && *req.Temperature > 1.0 {
		req.Temperature = nil
	}
	return req
}
