package llmclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strings"
)

// 以下常量定义各协议允许的采样温度区间。
const (
	// minTemperature 是 OpenAI 与 Anthropic 协议共同的采样温度下限。
	minTemperature = 0.0
	// maxOpenAITemperature 是 OpenAI 兼容协议允许的采样温度上限。
	maxOpenAITemperature = 2.0
	// maxAnthropicTemperature 是 Anthropic Messages 协议允许的采样温度上限。
	maxAnthropicTemperature = 1.0
)

// ErrInvalidTemperature 表示采样温度不是有限数字或超出当前协议允许的范围。
var ErrInvalidTemperature = errors.New("AI 采样温度超出允许范围")

// validateTemperature 校验可选采样温度是否在当前协议允许范围内；为空表示沿用协议默认行为。
func validateTemperature(protocol string, temperature *float64) error {
	if temperature == nil {
		return nil
	}
	// value 是调用方显式指定的采样温度。
	value := *temperature
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("%w: 必须是有效数字", ErrInvalidTemperature)
	}
	// maxValue 按协议选择采样温度上限。
	maxValue := maxOpenAITemperature
	if protocol == ProtocolAnthropic {
		maxValue = maxAnthropicTemperature
	}
	if value < minTemperature || value > maxValue {
		return fmt.Errorf("%w: %s 协议允许范围为 %.0f 到 %.0f", ErrInvalidTemperature, protocol, minTemperature, maxValue)
	}
	return nil
}

// openAIDisableThinkingField 按厂商模型族显式返回 OpenAI 兼容端点用于关闭思考的顶层字段。
// 仅匹配已知支持该字段的模型族，避免向严格校验请求体的 OpenAI 兼容端点无条件注入未知字段导致 400。
func openAIDisableThinkingField(model string) (string, any, bool) {
	// shortName 是去掉大小写、首尾空白及厂商前缀（如 provider/model）后的模型短名。
	shortName := strings.ToLower(strings.TrimSpace(model))
	// slash 是模型名称中最后一个斜杠位置，用于剥离厂商或网关前缀。
	if slash := strings.LastIndex(shortName, "/"); slash >= 0 {
		shortName = shortName[slash+1:]
	}
	switch {
	case strings.HasPrefix(shortName, "deepseek-"),
		strings.HasPrefix(shortName, "glm-"),
		strings.HasPrefix(shortName, "doubao-"),
		strings.HasPrefix(shortName, "seed-"):
		return "thinking", map[string]string{"type": "disabled"}, true
	case strings.HasPrefix(shortName, "qwen3"),
		strings.HasPrefix(shortName, "qwq"):
		return "enable_thinking", false, true
	default:
		return "", nil, false
	}
}

// alwaysThinkingPattern 匹配收到 thinking.type=disabled 会返回 400 的 Claude 模型：Fable、Mythos 全系，以及 5.5 起的 Opus 与 Sonnet。
var alwaysThinkingPattern = regexp.MustCompile(`claude-(?:fable|mythos)-|claude-(?:opus|sonnet)-5-[5-9](?:\D|$)`)

// anthropicThinkingAlwaysOn 判断 model 是否不允许关闭思考；兼容带厂商前缀或日期后缀的模型名。
func anthropicThinkingAlwaysOn(model string) bool {
	return alwaysThinkingPattern.MatchString(strings.ToLower(model))
}

// openAIBodyPatchRoundTripper 包装底层传输器，在发出 OpenAI 兼容 JSON 请求前补写顶层字段。
// 用于解决 go-openai 结构体省略 0 温度以及无法携带厂商专属关闭思考字段的限制，不修改调用方传入的 HTTPClient。
type openAIBodyPatchRoundTripper struct {
	// base 是底层 HTTP 传输器；为空时退回 http.DefaultTransport。
	base http.RoundTripper
	// patches 保存需要写入 JSON 请求体顶层的键值。
	patches map[string]any
}

// RoundTrip 在保持原始请求头和路径不变的前提下，向 JSON 请求体顶层写入补丁字段后再转发请求。
func (rt *openAIBodyPatchRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	// baseTransport 是实际执行网络请求的底层传输器。
	baseTransport := rt.base
	if baseTransport == nil {
		baseTransport = http.DefaultTransport
	}
	if req == nil || req.Body == nil || len(rt.patches) == 0 {
		return baseTransport.RoundTrip(req)
	}
	// raw、readErr 保存 SDK 编码后的原始请求体字节与读取错误。
	raw, readErr := io.ReadAll(req.Body)
	_ = req.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	// payload 保存解码后的 JSON 请求体顶层映射。
	var payload map[string]any
	// unmarshalErr 表示原始请求体不是合法 JSON 对象。
	if unmarshalErr := json.Unmarshal(raw, &payload); unmarshalErr != nil || payload == nil {
		// 非 JSON 对象请求保持原样透传，避免干扰非预期请求。
		cloned := req.Clone(req.Context())
		cloned.Body = io.NopCloser(bytes.NewReader(raw))
		cloned.ContentLength = int64(len(raw))
		return baseTransport.RoundTrip(cloned)
	}
	// key 是待写入的顶层字段名；value 是对应的字段值。
	for key, value := range rt.patches {
		payload[key] = value
	}
	// patched、marshalErr 保存补写后的 JSON 字节与编码错误。
	patched, marshalErr := json.Marshal(payload)
	if marshalErr != nil {
		return nil, marshalErr
	}
	// cloned 是携带新请求体的浅拷贝请求，避免原地修改 SDK 请求对象。
	cloned := req.Clone(req.Context())
	cloned.Body = io.NopCloser(bytes.NewReader(patched))
	cloned.ContentLength = int64(len(patched))
	cloned.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(patched)), nil
	}
	return baseTransport.RoundTrip(cloned)
}

// clientWithOpenAIBodyPatches 浅拷贝调用方提供的 HTTPClient 并挂接 JSON 补丁传输器，避免污染共享客户端。
func clientWithOpenAIBodyPatches(base *http.Client, patches map[string]any) *http.Client {
	if len(patches) == 0 {
		return base
	}
	// cloned 继承原客户端的超时、重定向策略与连接池传输器。
	cloned := *base
	cloned.Transport = &openAIBodyPatchRoundTripper{
		base:    base.Transport,
		patches: patches,
	}
	return &cloned
}
