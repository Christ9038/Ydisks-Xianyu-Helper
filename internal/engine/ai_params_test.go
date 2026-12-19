package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"xianyu-go/internal/llmclient"
)

// TestAIReplierAppliesGlobalTemperatureAndDisableThinking 验证全局采样温度与关闭思考开关经系统设置透传至模型请求体。
func TestAIReplierAppliesGlobalTemperatureAndDisableThinking(t *testing.T) {
	// captured 保存本地模型端点收到的请求体 JSON。
	var captured map[string]any
	// server 模拟支持关闭思考的 OpenAI 兼容端点。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// raw 是原始请求体字节。
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"好的，随时发您"}}]}`))
	}))
	defer server.Close()

	// store、replier 是预置好全局采样温度与关闭思考开关的测试库和 AI 回复器。
	store, replier := setupImageAI(t, server.URL+"/v1", "full_service", map[string]string{
		"ai_model":            "deepseek-chat",
		"ai_temperature":      "0.3",
		"ai_disable_thinking": "true",
	})
	_ = store

	// origClient 保存原始客户端工厂函数，测试结束恢复。
	origClient := newAIHTTPClient
	newAIHTTPClient = func(string) (*http.Client, error) { return server.Client(), nil }
	t.Cleanup(func() { newAIHTTPClient = origClient })

	// reply、err 是回复结果与调用错误。
	reply, err := replier.Reply(context.Background(), chatMsg("在吗", "item1", "chat1"))
	if err != nil || reply == nil || reply.Text == "" {
		t.Fatalf("reply=%+v err=%v", reply, err)
	}
	// gotTemp 是模型端点实际收到的采样温度字段值。
	if gotTemp := captured["temperature"]; gotTemp != 0.3 {
		t.Fatalf("temperature=%v want 0.3", gotTemp)
	}
	// thinking 是请求体中的关闭思考配置。
	thinking, ok := captured["thinking"].(map[string]any)
	if !ok || thinking["type"] != "disabled" {
		t.Fatalf("thinking=%v want {type:disabled}", captured["thinking"])
	}
}

// TestParseOptionalAITemperatureAndCrossProtocolGuard 验证非法温度回退默认以及跨协议备用模型温度防护。
func TestParseOptionalAITemperatureAndCrossProtocolGuard(t *testing.T) {
	// emptyTemp 是空字符串解析结果，应为 nil。
	if emptyTemp := parseOptionalAITemperature("", "openai"); emptyTemp != nil {
		t.Fatalf("空字符串应返回 nil，实际=%v", *emptyTemp)
	}
	// invalidTemp 是非数字文本解析结果，应为 nil。
	if invalidTemp := parseOptionalAITemperature("bad", "openai"); invalidTemp != nil {
		t.Fatalf("非法文本应返回 nil，实际=%v", *invalidTemp)
	}
	// overAnthropicTemp 是超出 Anthropic 上限的温度解析结果，应为 nil。
	if overAnthropicTemp := parseOptionalAITemperature("1.5", "anthropic"); overAnthropicTemp != nil {
		t.Fatalf("Anthropic 超上限应返回 nil，实际=%v", *overAnthropicTemp)
	}
	// zeroAnthropicTemp 是 Anthropic 允许的 0 温度解析结果，应保留。
	if zeroAnthropicTemp := parseOptionalAITemperature("0", "anthropic"); zeroAnthropicTemp == nil || *zeroAnthropicTemp != 0 {
		t.Fatalf("Anthropic 0 温度应保留，实际=%v", zeroAnthropicTemp)
	}
	// highTemp 是 OpenAI 允许但 Anthropic 不允许的采样温度。
	highTemp := 1.5
	// guarded 是切换到 Anthropic 备用端点时清洗后的请求。
	guarded := requestForEndpointProtocol(llmclientRequestWithTemp(&highTemp), "anthropic")
	if guarded.Temperature != nil {
		t.Fatalf("Anthropic 备用端点不应透传 >1 温度，实际=%v", *guarded.Temperature)
	}
}

// llmclientRequestWithTemp 构造仅含指定温度的最小 llmclient.Request 用于边界单测。
func llmclientRequestWithTemp(temp *float64) llmclient.Request {
	return llmclient.Request{UserText: "hi", Temperature: temp}
}
