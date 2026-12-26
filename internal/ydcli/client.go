package ydcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"xianyu-go/internal/httpapi"
)

const (
	// requestTimeout 是单次 API 请求的整体超时；发布商品等平台操作耗时较长。
	requestTimeout = 3 * time.Minute
	// maxResponseBytes 是允许读取的响应上限，避免异常响应耗尽内存。
	maxResponseBytes = 16 << 20
)

// request 描述一次待发送的 API 请求。
type request struct {
	// method 是 HTTP 方法。
	method string
	// path 是以 / 开头且已完成占位符转义的请求路径。
	path string
	// query 是查询参数。
	query url.Values
	// contentType 是请求体媒体类型；无请求体时为空。
	contentType string
	// body 是请求体字节。
	body []byte
}

// apiError 是服务端返回的失败结果；不包含访问令牌。
type apiError struct {
	// Status 是 HTTP 状态码。
	Status int `json:"status"`
	// Code 是机器可读错误码。
	Code string `json:"code"`
	// Message 是错误说明。
	Message string `json:"message"`
}

// Error 返回带状态码的错误说明。
func (e *apiError) Error() string { return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message) }

// requiresStop 判断错误是否意味着风控或会话失效；出现后 Agent 必须停止本批次。
func (e *apiError) requiresStop() bool {
	// auth_expired 是发布接口对登录失效或签名 Token 耗尽的分类，同样必须终止本批次。
	if e.Code == "platform_risk_verification" || e.Code == "platform_session_expired" || e.Code == "platform_query_paused" || e.Code == "auth_expired" {
		return true
	}
	// marker 是旧接口只在文案中体现的风控或会话失效特征。
	for _, marker := range []string{"RGV587", "FAIL_SYS_USER_VALIDATE", "FAIL_SYS_SESSION_EXPIRED", "Session 已失效", "not login", "风控", "安全验证", "登录账号已失效", "账号登录已失效", "登录凭证已失效", "会话已过期", "Session过期"} {
		if strings.Contains(e.Message, marker) {
			return true
		}
	}
	return false
}

// resolveURL 将服务根地址与请求路径、查询参数拼为完整地址。
func resolveURL(base, path string, query url.Values) (string, error) {
	// parsed、err 保存服务根地址解析结果。
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(base), "/"))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return "", errors.New("服务地址无效，应形如 http://127.0.0.1:59188")
	}
	// full 是拼接固定路径后的地址文本。
	full := parsed.String() + path
	if len(query) > 0 {
		full += "?" + query.Encode()
	}
	return full, nil
}

// send 发送一次请求并返回成功响应体。失败返回 *apiError 或传输错误；不重试、不跟随重定向。
func send(ctx context.Context, client *http.Client, config Config, input request) ([]byte, error) {
	// target、err 保存完整请求地址及地址错误。
	target, err := resolveURL(config.URL, input.path, input.query)
	if err != nil {
		return nil, err
	}
	// httpRequest、err 保存构造出的 HTTP 请求。
	httpRequest, err := http.NewRequestWithContext(ctx, input.method, target, strings.NewReader(string(input.body)))
	if err != nil {
		return nil, errors.New("构造请求失败")
	}
	if config.Token != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+config.Token)
	}
	if input.contentType != "" {
		httpRequest.Header.Set("Content-Type", input.contentType)
	}
	httpRequest.Header.Set("Accept", "application/json")
	// response、err 保存服务端响应及传输错误。
	response, err := client.Do(httpRequest)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer response.Body.Close()
	// body、err 保存限长读取的响应体。
	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败（写操作结果可能未知，请先查询再决定是否重试）: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, errors.New("响应超过大小上限")
	}
	if response.StatusCode >= http.StatusMultipleChoices {
		return nil, parseFailure(response.StatusCode, body)
	}
	// legacy 识别旧接口以 HTTP 2xx 携带 success:false 的失败结果。
	var legacy struct {
		// Success 为显式 false 时表示业务失败。
		Success *bool `json:"success"`
		// Message、Msg、Detail 是历史接口使用过的错误说明字段。
		Message, Msg, Detail string
	}
	if json.Unmarshal(body, &legacy) == nil && legacy.Success != nil && !*legacy.Success {
		return nil, &apiError{Status: response.StatusCode, Code: "operation_failed", Message: firstNonEmpty(legacy.Message, legacy.Msg, legacy.Detail, "操作失败")}
	}
	return body, nil
}

// parseFailure 将失败响应解析为统一错误；无法解析时按状态码生成。
func parseFailure(status int, body []byte) *apiError {
	// envelope 是服务端统一错误信封。
	var envelope httpapi.ErrorResponse
	_ = json.Unmarshal(body, &envelope)
	return &apiError{
		Status:  status,
		Code:    firstNonEmpty(envelope.Code, httpapi.CodeForStatus(status)),
		Message: firstNonEmpty(envelope.Message, http.StatusText(status)),
	}
}

// firstNonEmpty 返回首个非空字符串。
func firstNonEmpty(values ...string) string {
	// value 是当前候选值。
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// newHTTPClient 返回不跟随重定向的客户端，避免访问令牌被带到其他地址。
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: requestTimeout,
		// CheckRedirect 让重定向响应原样返回，由调用方当作失败处理。
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
