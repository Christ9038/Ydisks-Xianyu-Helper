package cards

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// APIRequestTestInput 保存前端临时测试的完整配置文本；测试不会写入卡券库存。
type APIRequestTestInput struct {
	// Config 是与卡券保存接口相同的 API 配置 JSON 文本。
	Config string
}

// APIRequestTestResult 保存一次测试请求的非敏感诊断结果。
type APIRequestTestResult struct {
	// Status 表示远端请求是否返回 2xx。
	Status string `json:"status"`
	// StatusCode 是远端 HTTP 状态码；网络错误时为 0。
	StatusCode int `json:"status_code"`
	// ResponseContentType 是远端响应声明的媒体类型。
	ResponseContentType string `json:"response_content_type"`
	// ResponseFields 是 JSON 顶层字段名称，不包含字段值。
	ResponseFields []string `json:"response_fields"`
	// ExtractedValue 是按响应路径提取的限长文本。
	ExtractedValue string `json:"extracted_value,omitempty"`
	// ResponsePreview 是限长响应预览，便于用户诊断返回格式。
	ResponsePreview string `json:"response_preview,omitempty"`
}

// APIRequestTester 定义卡密 API 测试请求的最小应用能力。
type APIRequestTester interface {
	Test(context.Context, APIRequestTestInput) (APIRequestTestResult, error)
}

// apiConfigDocument 是 API 卡券持久化使用的规范化 JSON 文档。
type apiConfigDocument struct {
	URL          string         `json:"url"`
	Method       string         `json:"method"`
	Timeout      int            `json:"timeout_seconds"`
	Headers      map[string]any `json:"headers"`
	Params       map[string]any `json:"params"`
	Body         map[string]any `json:"body"`
	ContentType  string         `json:"content_type"`
	ResponsePath string         `json:"response_path,omitempty"`
	RetryEnabled bool           `json:"retry_enabled,omitempty"`
	// Refund 是挂在同一张 API 卡上的可选退款回调配置；为空表示未配置退款 API。
	Refund *apiRefundConfigDocument `json:"refund,omitempty"`
}

// apiRefundConfigDocument 是 API 卡退款回调的规范化配置；请求头、参数和正文可能携带第三方密钥，与发货模板同样加密保存。
// 买家发起退款时按它回调用户服务器，服务器返回是否可以退款以及可选的回复买家文案。
type apiRefundConfigDocument struct {
	// Enabled 表示是否在收到退款消息时回调；关闭时保留配置但不回调。
	Enabled bool `json:"enabled"`
	// URL 是退款判断接口地址，只允许 HTTP(S) 且不能包含用户凭据。
	URL string `json:"url"`
	// Method 是请求方法，只允许 GET 或 POST，缺省 POST。
	Method string `json:"method"`
	// Timeout 是单次请求超时秒数，范围 1 到 60，缺省 10。
	Timeout int `json:"timeout_seconds"`
	// Headers 是请求头模板，值支持与发货相同的占位符。
	Headers map[string]any `json:"headers"`
	// Params 是查询参数模板；POST 且正文为空时沿用发货的兼容规则作为正文。
	Params map[string]any `json:"params"`
	// Body 是 POST 正文模板；与参数都为空时发送内置默认正文。
	Body map[string]any `json:"body"`
	// ContentType 是 POST 正文编码类型，缺省 application/json。
	ContentType string `json:"content_type"`
}

// APIRefundConfig 是退款回调适配器读取的规范化退款配置；模板只在服务端内部流转。
type APIRefundConfig = apiRefundConfigDocument

// APIConfig 是自动发货适配器读取的规范化 API 请求配置；Headers 与 Params 只在服务端内部流转。
type APIConfig = apiConfigDocument

// ParseAPIConfig 解析执行所需的完整 API 卡券配置，供自动化适配器读取已解密的专用配置。
// 执行路径只强制结构与兼容约束：历史配置即使已不满足最新的幂等重试前置条件，也必须保持可发卡，
// 是否真正重试由发送层按本次出站请求是否携带幂等键兜底判定，避免拒绝发卡造成更大故障。
func ParseAPIConfig(raw string) (APIConfig, error) {
	// document 保存结构与兼容归一后的执行配置；错误只表示配置无法执行。
	document, err := normalizeAPIConfigDocument(raw, "")
	if err != nil {
		return APIConfig{}, err
	}
	return document, nil
}

// APIConfigSummary 是卡券查询接口允许返回的 API 配置脱敏摘要。
type APIConfigSummary struct {
	URL               string `json:"url"`
	Method            string `json:"method"`
	TimeoutSeconds    int    `json:"timeout_seconds"`
	ContentType       string `json:"content_type"`
	ResponsePath      string `json:"response_path,omitempty"`
	RetryEnabled      bool   `json:"retry_enabled"`
	HeadersConfigured bool   `json:"headers_configured"`
	ParamsConfigured  bool   `json:"params_configured"`
	// RefundConfigured 表示已配置并启用退款 API；不返回退款地址或模板。
	RefundConfigured bool   `json:"refund_configured"`
	Ready            bool   `json:"ready"`
	ValidationError  string `json:"validation_error,omitempty"`
}

// SummarizeAPIConfig 将完整配置转换为不含请求模板、密钥或响应正文的查询摘要。
func SummarizeAPIConfig(raw string) APIConfigSummary {
	// summary 保存不包含请求模板值的脱敏状态。
	var summary APIConfigSummary
	// normalized 保存兼容旧字段、补齐默认值后的规范化 JSON。
	normalized, err := normalizeAPIConfig(raw, "")
	if err != nil {
		summary.ValidationError = err.Error()
		return summary
	}
	// fields 保存规范化配置的 JSON 字段。
	var fields map[string]json.RawMessage
	// normalized 已由 normalizeAPIConfig 通过 json.Marshal 生成，解析失败不可能发生。
	_ = json.Unmarshal([]byte(normalized), &fields)
	// document 保存摘要解析出的执行配置；规范化阶段已保证解码成功。
	document, _ := decodeAPIConfigForSummary(fields)
	summary.URL, summary.Method, summary.TimeoutSeconds = document.URL, document.Method, document.Timeout
	summary.ResponsePath, summary.RetryEnabled = document.ResponsePath, document.RetryEnabled
	summary.ContentType = document.ContentType
	summary.HeadersConfigured, summary.ParamsConfigured = len(document.Headers) > 0, len(document.Params) > 0
	summary.RefundConfigured = document.Refund != nil && document.Refund.Enabled
	// document 已由 normalizeAPIConfig 校验通过，摘要阶段不会再产生新的校验错误。
	_ = validateAPIConfig(document)
	summary.Ready = true
	return summary
}

// decodeAPIConfigForSummary 在不泄漏字段值的前提下解析摘要所需的配置结构。
func decodeAPIConfigForSummary(fields map[string]json.RawMessage) (apiConfigDocument, error) {
	// document 保存摘要使用的执行配置模型。
	var document apiConfigDocument
	// err 表示配置字段解码错误。
	if err := decodeAPIConfig(fields, &document); err != nil {
		return apiConfigDocument{}, err
	}
	return document, nil
}

// apiIdempotencyKeyPlaceholder 是启用幂等重试时必须出现在出站请求中的稳定占位符。
// 只有落在真正发送的载荷里才算满足前置条件：请求头必定发送，GET 的查询参数发送，POST 只发送正文。
const apiIdempotencyKeyPlaceholder = "{idempotency_key}"

// normalizeAPIConfig 归一化保存请求中的 API 配置，并强制重试时幂等键必须随请求真正发送。
func normalizeAPIConfig(raw, existing string) (string, error) {
	// document 保存结构与兼容归一后的执行配置。
	document, err := normalizeAPIConfigDocument(raw, existing)
	if err != nil {
		return "", err
	}
	// err 表示幂等重试前置条件错误；保存路径必须拒绝不会真正携带幂等键的重试配置。
	if err := validateAPIRetryIdempotency(document); err != nil {
		return "", err
	}
	// document 由 JSON 字段解码而来，只包含可编码的基础值，重新编码不会失败。
	encoded, _ := json.Marshal(document)
	return string(encoded), nil
}

// normalizeAPIConfigDocument 归一化新旧 API 配置并校验地址、方法和超时范围等结构约束。
// 保存路径在返回值上追加幂等重试约束，执行路径直接使用返回值；函数不返回 JSON 文本。
func normalizeAPIConfigDocument(raw, existing string) (apiConfigDocument, error) {
	if strings.TrimSpace(raw) == "" {
		raw = existing
	}
	if strings.TrimSpace(raw) == "" {
		return apiConfigDocument{}, errors.New("API 卡密缺少配置")
	}
	// fields 保存新旧 API 配置字段，后续会清理兼容控制字段。
	var fields map[string]json.RawMessage
	// err 表示配置 JSON 解析错误。
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return apiConfigDocument{}, fmt.Errorf("API 配置 JSON 无效: %w", err)
	}
	if fields == nil {
		return apiConfigDocument{}, errors.New("API 配置必须是 JSON 对象")
	}
	// previous 保存更新前的敏感模板，用于 retain 三态操作。
	var previous map[string]json.RawMessage
	if strings.TrimSpace(existing) != "" {
		_ = json.Unmarshal([]byte(existing), &previous)
	}
	// action 表示请求头模板的三态更新意图。
	if err := mergeAPISecretField(fields, previous, "headers"); err != nil {
		return apiConfigDocument{}, err
	}
	// action 表示请求参数模板的三态更新意图。
	if err := mergeAPISecretField(fields, previous, "params"); err != nil {
		return apiConfigDocument{}, err
	}
	// body 字段也可能携带调用方秘密；普通编辑未提交它时必须保留历史模板。
	if fields["body"] == nil && previous != nil && previous["body"] != nil {
		fields["body"] = previous["body"]
	}
	// 退款配置同样可能携带密钥：请求省略 refund 时保留历史配置，显式 null 表示清除，对象表示整体替换。
	// refundPresent 表示本次请求是否显式提交了 refund 字段。
	if _, refundPresent := fields["refund"]; !refundPresent && previous != nil && previous["refund"] != nil {
		fields["refund"] = previous["refund"]
	}
	delete(fields, "headers_action")
	delete(fields, "params_action")
	// timeout 表示历史配置使用的兼容超时字段。
	if timeout := rawString(fields["timeout"]); timeout != "" && fields["timeout_seconds"] == nil {
		fields["timeout_seconds"] = json.RawMessage(strconv.Itoa(parseIntDefault(timeout, 10)))
	}
	if fields["method"] == nil {
		fields["method"] = json.RawMessage(`"GET"`)
	}
	if fields["timeout_seconds"] == nil {
		fields["timeout_seconds"] = json.RawMessage("10")
	}
	if fields["headers"] == nil {
		fields["headers"] = json.RawMessage(`{}`)
	}
	if fields["params"] == nil {
		fields["params"] = json.RawMessage(`{}`)
	}
	if fields["body"] == nil {
		fields["body"] = json.RawMessage(`{}`)
	}
	if fields["content_type"] == nil {
		fields["content_type"] = json.RawMessage(`"application/json"`)
	}
	// document 保存规范化后的 API 执行配置。
	var document apiConfigDocument
	// err 表示兼容字段解码错误。
	if err := decodeAPIConfig(fields, &document); err != nil {
		return apiConfigDocument{}, err
	}
	// err 表示规范化配置的结构校验错误。
	if err := validateAPIConfig(document); err != nil {
		return apiConfigDocument{}, err
	}
	// refund、refundErr 是补齐默认值并校验后的退款配置及其错误。
	refund, refundErr := normalizeAPIRefundConfig(document.Refund)
	if refundErr != nil {
		return apiConfigDocument{}, refundErr
	}
	document.Refund = refund
	return document, nil
}

// normalizeAPIRefundConfig 为退款配置补齐默认值并校验地址、方法与超时；未启用且没有地址的配置视为未配置并返回 nil。
func normalizeAPIRefundConfig(refund *apiRefundConfigDocument) (*apiRefundConfigDocument, error) {
	if refund == nil {
		return nil, nil
	}
	// normalized 是待返回的副本，避免修改调用方持有的解码结果。
	normalized := *refund
	normalized.URL = strings.TrimSpace(normalized.URL)
	if normalized.URL == "" {
		if normalized.Enabled {
			return nil, errors.New("启用退款 API 时必须填写退款接口地址")
		}
		return nil, nil
	}
	normalized.Method = strings.ToUpper(strings.TrimSpace(normalized.Method))
	if normalized.Method == "" {
		normalized.Method = "POST"
	}
	if normalized.Timeout == 0 {
		normalized.Timeout = 10
	}
	if strings.TrimSpace(normalized.ContentType) == "" {
		normalized.ContentType = "application/json"
	}
	if normalized.Headers == nil {
		normalized.Headers = map[string]any{}
	}
	if normalized.Params == nil {
		normalized.Params = map[string]any{}
	}
	if normalized.Body == nil {
		normalized.Body = map[string]any{}
	}
	// parsed、err 是退款地址解析结果及格式错误；错误文本不回显地址。
	parsed, err := url.Parse(normalized.URL)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("退款 API 地址必须是 HTTP(S) 地址且不能包含用户凭据")
	}
	if normalized.Method != "GET" && normalized.Method != "POST" {
		return nil, errors.New("退款 API 请求方法只能是 GET 或 POST")
	}
	if normalized.Timeout < 1 || normalized.Timeout > 60 {
		return nil, errors.New("退款 API 超时时间必须在 1 到 60 秒之间")
	}
	return &normalized, nil
}

// mergeAPISecretField 在请求没有提交敏感模板时保留数据库中的旧值。
func mergeAPISecretField(fields, previous map[string]json.RawMessage, name string) error {
	// action 表示当前模板字段的三态更新意图。
	action := strings.ToLower(strings.TrimSpace(rawString(fields[name+"_action"])))
	switch action {
	case "":
		if fields[name] == nil && previous != nil && previous[name] != nil {
			fields[name] = previous[name]
		}
	case "retain":
		if previous != nil && previous[name] != nil {
			fields[name] = previous[name]
		} else if fields[name] == nil {
			fields[name] = json.RawMessage(`{}`)
		}
	case "replace":
		if fields[name] == nil {
			return fmt.Errorf("%s_action=replace 时必须提供 JSON 对象", name)
		}
	case "clear":
		fields[name] = json.RawMessage(`{}`)
	default:
		return fmt.Errorf("%s_action 必须是 retain、replace 或 clear", name)
	}
	return nil
}

// decodeAPIConfig 把兼容字段映射为执行器使用的规范化模型。
func decodeAPIConfig(fields map[string]json.RawMessage, document *apiConfigDocument) error {
	// name 表示需要兼容旧版 JSON 字符串表示的敏感模板字段。
	for _, name := range []string{"headers", "params"} {
		// raw 保存当前模板字段的原始 JSON。
		raw := fields[name]
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		// encodedString、encodedObject 分别保存旧字符串模板和规范对象模板。
		var encodedString string
		// encodedObject 保存旧版字符串字段解析后的 JSON 对象。
		var encodedObject map[string]any
		if json.Unmarshal(raw, &encodedString) == nil {
			if strings.TrimSpace(encodedString) == "" {
				fields[name] = json.RawMessage(`{}`)
				continue
			}
			// err 表示旧版模板字符串不是 JSON 对象的错误。
			if err := json.Unmarshal([]byte(encodedString), &encodedObject); err != nil {
				return fmt.Errorf("解析 API %s 模板失败: %w", name, err)
			}
			// encodedObject 由 JSON 解码得到，只包含可编码的基础值，转换编码不会失败。
			converted, _ := json.Marshal(encodedObject)
			fields[name] = converted
		}
	}
	// encoded、err 保存字段集合重新编码后的 JSON 和编码错误。
	encoded, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	// err 表示规范字段解码到执行模型时的错误。
	if err := json.Unmarshal(encoded, document); err != nil {
		return fmt.Errorf("解析 API 配置失败: %w", err)
	}
	if document.Headers == nil {
		document.Headers = map[string]any{}
	}
	if document.Params == nil {
		document.Params = map[string]any{}
	}
	document.Method = strings.ToUpper(strings.TrimSpace(document.Method))
	return nil
}

// validateAPIConfig 校验 API 地址、请求方法和超时范围等结构约束。
// 幂等重试的前置条件由 validateAPIRetryIdempotency 单独负责，执行路径不得复用它。
func validateAPIConfig(document apiConfigDocument) error {
	// parsed、err 保存 API 地址解析结果及地址格式错误。
	parsed, err := url.Parse(strings.TrimSpace(document.URL))
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return errors.New("API 地址必须是 HTTP(S) 地址且不能包含用户凭据")
	}
	if document.Method != "GET" && document.Method != "POST" {
		return errors.New("API 请求方法只能是 GET 或 POST")
	}
	if document.Timeout < 1 || document.Timeout > 60 {
		return errors.New("API 超时时间必须在 1 到 60 秒之间")
	}
	return nil
}

// validateAPIRetryIdempotency 校验启用重试时幂等键会真正随请求发送，否则保存路径必须拒绝。
// GET 只发送请求头和查询参数；POST 只发送请求头和正文，正文为空时才按历史兼容把参数当作正文发送。
func validateAPIRetryIdempotency(document apiConfigDocument) error {
	if !document.RetryEnabled || apiConfigDeliversIdempotencyKey(document) {
		return nil
	}
	if document.Method == "GET" {
		return errors.New("启用 API 重试时，GET 请求的请求头或查询参数必须包含 {idempotency_key}")
	}
	return errors.New("启用 API 重试时，POST 请求的请求头或请求正文必须包含 {idempotency_key}（正文为空时可用查询参数）")
}

// apiConfigDeliversIdempotencyKey 判断配置中的幂等占位符是否落在真实发送的载荷里。
func apiConfigDeliversIdempotencyKey(document apiConfigDocument) bool {
	if containsAPIPlaceholder(document.Headers, apiIdempotencyKeyPlaceholder) {
		return true
	}
	if document.Method == "GET" {
		return containsAPIPlaceholder(document.Params, apiIdempotencyKeyPlaceholder)
	}
	// POST 只有在正文为空时才会把参数回退成正文，其余情况参数不会出现在出站请求中。
	if len(document.Body) > 0 {
		return containsAPIPlaceholder(document.Body, apiIdempotencyKeyPlaceholder)
	}
	return containsAPIPlaceholder(document.Params, apiIdempotencyKeyPlaceholder)
}

// containsAPIPlaceholder 递归判断 JSON 模板中是否包含指定占位符。
func containsAPIPlaceholder(value any, placeholder string) bool {
	// current 保存当前递归节点，用于查找幂等键变量。
	switch current := value.(type) {
	case string:
		return strings.Contains(current, placeholder)
	case map[string]any:
		// child 表示对象中的递归模板值。
		for _, child := range current {
			if containsAPIPlaceholder(child, placeholder) {
				return true
			}
		}
	case []any:
		// child 表示数组中的递归模板值。
		for _, child := range current {
			if containsAPIPlaceholder(child, placeholder) {
				return true
			}
		}
	}
	return false
}

// rawString 读取 JSON 字段的字符串表示，兼容数字和旧版字符串字段。
func rawString(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	// value 保存字符串类型的 JSON 字段值。
	var value string
	if json.Unmarshal(raw, &value) == nil {
		return value
	}
	// generic 保存非字符串 JSON 字段的通用值。
	var generic any
	if json.Unmarshal(raw, &generic) == nil {
		return fmt.Sprint(generic)
	}
	return ""
}

// parseIntDefault 将兼容字符串数字转为整数并提供稳定默认值。
func parseIntDefault(raw string, fallback int) int {
	// value、err 保存兼容超时字段的整数值及解析错误。
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return fallback
	}
	return value
}
