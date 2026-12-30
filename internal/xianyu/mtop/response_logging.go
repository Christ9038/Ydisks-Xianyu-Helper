package mtop

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"xianyu-go/internal/logging"
	"xianyu-go/internal/logsafe"
)

// responseLogLimit 是单条响应日志保留的最大字节数，避免整页商品列表撑大日志。
const responseLogLimit = 2000

// responseLoggingContextKey 是上下文中标记“记录平台响应内容”的私有键。
type responseLoggingContextKey struct{}

// WithResponseLogging 标记 ctx 派生的商品列表与账号任务请求（含擦亮状态查询）记录平台响应内容，供区分接口问题与账号问题。
// 目前只用于擦亮；响应经脱敏并截断，不记录请求 Cookie、签名和响应头。
func WithResponseLogging(ctx context.Context) context.Context {
	return context.WithValue(ctx, responseLoggingContextKey{}, true)
}

// logPlatformResponse 在 ctx 已标记时记录接口 api 的响应内容；itemID 为空表示不针对单个商品。
// resp 为空或 err 非空表示没有取得完整响应，此时记录失败原因。使用 Info 等级，避免相同失败被重复抑制而缺失。
func (c *ClientImpl) logPlatformResponse(ctx context.Context, api, itemID string, resp *http.Response, raw []byte, err error) {
	// enabled 表示调用方要求记录响应内容。
	if enabled, _ := ctx.Value(responseLoggingContextKey{}).(bool); !enabled {
		return
	}
	// logger 是当前客户端的日志器，未注入时使用进程默认日志器。
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}
	// args 是响应日志的结构化属性。
	args := []any{"log_source", "mtop", "api", api}
	if itemID != "" {
		args = append(args, "item_id", itemID)
	}
	if resp != nil {
		args = append(args, "status", resp.StatusCode, "content_type", resp.Header.Get("Content-Type"), "bytes", len(raw), "response", safeResponseText(raw))
	}
	if err != nil {
		args = append(args, "err", logsafe.Error(err))
	}
	logging.LogAt(ctx, logger, 1, slog.LevelInfo, "MTOP 响应内容", args...)
}

// safeResponseText 返回脱敏并截断的响应正文；JSON 先还原转义，使其中的链接和凭证字段能被统一脱敏规则识别。
func safeResponseText(raw []byte) string {
	// text 是待脱敏的正文，默认使用原始内容。
	text := string(raw)
	// decoded 是保留数字原文的 JSON 内容。
	var decoded any
	// decoder 解析响应 JSON，网页等非 JSON 内容解析失败时沿用原文。
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&decoded) == nil {
		// buffer 保存不转义 HTML 字符的紧凑 JSON。
		var buffer bytes.Buffer
		// encoder 重新编码响应内容。
		encoder := json.NewEncoder(&buffer)
		encoder.SetEscapeHTML(false)
		if encoder.Encode(decoded) == nil {
			text = buffer.String()
		}
	}
	// 截断必须在脱敏之后，避免被切开的凭证片段逃过匹配。
	return truncate(mtopSensitivePattern.ReplaceAllString(logsafe.Text(strings.TrimSpace(text)), "$1=<redacted>"), responseLogLimit)
}
