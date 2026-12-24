package llmclient

import (
	"context"
	"errors"
	"math"
	"testing"
)

// floatPtr 构造指向指定浮点值的指针，便于测试显式温度（含 0 值）。
func floatPtr(value float64) *float64 { return &value }

// TestOpenAITemperatureDefaultsAndExplicitZero 验证 OpenAI 协议未设温度保持 0.7，显式设置 0 与自定义值都会准确下发。
func TestOpenAITemperatureDefaultsAndExplicitZero(t *testing.T) {
	// cases 覆盖默认、显式 0 与显式自定义温度三种场景。
	cases := []struct {
		name string
		temp *float64
		want float64
	}{
		{name: "default", temp: nil, want: openAITemperature},
		{name: "zero", temp: floatPtr(0), want: 0},
		{name: "custom", temp: floatPtr(0.3), want: 0.3},
		{name: "max", temp: floatPtr(2.0), want: 2.0},
	}
	// tc 是当前被测的温度用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// server 是本地模型端点；records 保存收到的请求体。
			server, records := newTestServer(t, func(int) (int, string) { return 200, openAIOK })
			// client 是复用给测试的原始客户端，断言补丁传输器不会原地改写它。
			client := server.Client()
			// origTransport 保存调用前原始传输器引用。
			origTransport := client.Transport
			// err 是调用错误，应为空。
			_, err := Complete(context.Background(), Endpoint{BaseURL: server.URL, Model: "gpt-4o", HTTPClient: client},
				Request{UserText: "hi", Temperature: tc.temp})
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if client.Transport != origTransport {
				t.Fatal("Complete 不得原地修改调用方传入的 HTTPClient.Transport")
			}
			// gotTemp、exists 是请求体中的 temperature 值及存在标记。
			gotTemp, exists := (*records)[0].Body["temperature"]
			if !exists {
				t.Fatalf("body 缺少 temperature 字段: %v", (*records)[0].Body)
			}
			if math.Abs(gotTemp.(float64)-tc.want) > 1e-6 {
				t.Fatalf("temperature=%v want=%v", gotTemp, tc.want)
			}
		})
	}
}

// TestOpenAIDisableThinkingVendorExplicit 验证 OpenAI 兼容协议仅对已知模型族显式下发对应关闭思考字段，未知模型不附加额外字段。
func TestOpenAIDisableThinkingVendorExplicit(t *testing.T) {
	// cases 覆盖 DeepSeek/GLM/豆包、Qwen3/QwQ 与未知 OpenAI 兼容模型。
	cases := []struct {
		name       string
		model      string
		wantKey    string
		wantNested bool
	}{
		{name: "deepseek", model: "deepseek-chat", wantKey: "thinking", wantNested: true},
		{name: "deepseek_prefixed", model: "Pro/deepseek-ai/DeepSeek-V3.2", wantKey: "thinking", wantNested: true},
		{name: "glm", model: "glm-4.5-flash", wantKey: "thinking", wantNested: true},
		{name: "doubao", model: "doubao-seed-1-6", wantKey: "thinking", wantNested: true},
		{name: "qwen3", model: "qwen3-32b", wantKey: "enable_thinking", wantNested: false},
		{name: "qwen3_prefixed", model: "Qwen/Qwen3-235B-A22B", wantKey: "enable_thinking", wantNested: false},
		{name: "qwq", model: "qwq-32b", wantKey: "enable_thinking", wantNested: false},
		{name: "gpt4o_untouched", model: "gpt-4o", wantKey: ""},
		{name: "qwen_plus_untouched", model: "qwen-plus", wantKey: ""},
	}
	// tc 是当前被测的模型厂商用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// server 是本地模型端点；records 保存收到的请求体。
			server, records := newTestServer(t, func(int) (int, string) { return 200, openAIOK })
			// err 是调用错误，应为空。
			_, err := Complete(context.Background(), Endpoint{BaseURL: server.URL, Model: tc.model, HTTPClient: server.Client()},
				Request{UserText: "hi", DisableThinking: true})
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			// body 是端点收到的 JSON 请求体。
			body := (*records)[0].Body
			if tc.wantKey == "" {
				// hasThinking 表示请求体是否意外附带了 thinking 字段。
				if _, hasThinking := body["thinking"]; hasThinking {
					t.Fatalf("模型 %s 不应附带 thinking 字段: %v", tc.model, body)
				}
				// hasEnable 表示请求体是否意外附带了 enable_thinking 字段。
				if _, hasEnable := body["enable_thinking"]; hasEnable {
					t.Fatalf("模型 %s 不应附带 enable_thinking 字段: %v", tc.model, body)
				}
				return
			}
			// raw、ok 是预期字段的值及存在标记。
			raw, ok := body[tc.wantKey]
			if !ok {
				t.Fatalf("模型 %s 缺少预期字段 %s: %v", tc.model, tc.wantKey, body)
			}
			if tc.wantNested {
				// nested 是 thinking 对象内容。
				nested, isMap := raw.(map[string]any)
				if !isMap || nested["type"] != "disabled" {
					t.Fatalf("thinking=%v want {type:disabled}", raw)
				}
			} else if raw != false {
				t.Fatalf("enable_thinking=%v want false", raw)
			}
		})
	}
}

// TestAnthropicTemperatureAndDisableThinking 验证 Anthropic 协议默认省略温度、显式设置时下发（含 0）并支持关闭思考。
func TestAnthropicTemperatureAndDisableThinking(t *testing.T) {
	t.Run("default_omits_temperature_and_thinking", func(t *testing.T) {
		// server 是本地 Anthropic 端点；records 保存请求体。
		server, records := newTestServer(t, func(int) (int, string) { return 200, anthropicOK })
		// err 是调用错误，应为空。
		_, err := Complete(context.Background(), Endpoint{Protocol: ProtocolAnthropic, BaseURL: server.URL, Model: "claude-sonnet-4", HTTPClient: server.Client()},
			Request{UserText: "hi"})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		// body 是端点收到的请求体。
		body := (*records)[0].Body
		// hasTemp 表示默认请求是否意外带入了 temperature。
		if _, hasTemp := body["temperature"]; hasTemp {
			t.Fatalf("默认不应发送 temperature: %v", body)
		}
		// hasThinking 表示默认请求是否意外带入了 thinking。
		if _, hasThinking := body["thinking"]; hasThinking {
			t.Fatalf("默认不应发送 thinking: %v", body)
		}
	})

	t.Run("explicit_zero_temperature_and_disable_thinking", func(t *testing.T) {
		// server 是本地 Anthropic 端点；records 保存请求体。
		server, records := newTestServer(t, func(int) (int, string) { return 200, anthropicOK })
		// err 是调用错误，应为空。
		_, err := Complete(context.Background(), Endpoint{Protocol: ProtocolAnthropic, BaseURL: server.URL, Model: "claude-sonnet-4", HTTPClient: server.Client()},
			Request{UserText: "hi", Temperature: floatPtr(0), DisableThinking: true})
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		// body 是端点收到的请求体。
		body := (*records)[0].Body
		// gotTemp、exists 是请求体中的 temperature 值及存在标记。
		gotTemp, exists := body["temperature"]
		if !exists || gotTemp.(float64) != 0 {
			t.Fatalf("temperature=%v exists=%v want 0", gotTemp, exists)
		}
		// thinking 是请求体中的 thinking 配置对象。
		thinking, ok := body["thinking"].(map[string]any)
		if !ok || thinking["type"] != "disabled" {
			t.Fatalf("thinking=%v want {type:disabled}", body["thinking"])
		}
	})
}

// TestTemperatureValidationRejectsOutOfRange 验证超范围或非法采样温度在发出网络请求前即被拒绝。
func TestTemperatureValidationRejectsOutOfRange(t *testing.T) {
	// cases 覆盖各协议的越界值、负数、NaN 与 Inf。
	cases := []struct {
		name     string
		protocol string
		temp     float64
	}{
		{name: "openai_negative", protocol: ProtocolOpenAI, temp: -0.1},
		{name: "openai_too_high", protocol: ProtocolOpenAI, temp: 2.1},
		{name: "anthropic_too_high", protocol: ProtocolAnthropic, temp: 1.1},
		{name: "nan", protocol: ProtocolOpenAI, temp: math.NaN()},
		{name: "inf", protocol: ProtocolOpenAI, temp: math.Inf(1)},
	}
	// tc 是当前被测的非法温度用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// server 用于确认非法温度不会发出任何 HTTP 请求。
			server, records := newTestServer(t, func(int) (int, string) { return 200, openAIOK })
			// err 是预期返回的温度校验错误。
			_, err := Complete(context.Background(), Endpoint{Protocol: tc.protocol, BaseURL: server.URL, Model: "m", HTTPClient: server.Client()},
				Request{UserText: "hi", Temperature: floatPtr(tc.temp)})
			if !errors.Is(err, ErrInvalidTemperature) {
				t.Fatalf("err=%v want ErrInvalidTemperature", err)
			}
			if len(*records) != 0 {
				t.Fatalf("非法温度不应发出网络请求，实际请求次数=%d", len(*records))
			}
		})
	}
}

// TestAnthropicAlwaysThinkingModels 验证不能关闭思考的模型改用低投入，其余模型仍显式关闭思考。
func TestAnthropicAlwaysThinkingModels(t *testing.T) {
	// model、always 是模型名与是否始终思考。
	for model, always := range map[string]bool{
		"claude-opus-5-6": true, "anthropic/claude-sonnet-5-5": true, "claude-fable-5": true, "claude-mythos-preview": true,
		"claude-opus-5": false, "claude-sonnet-5": false, "claude-opus-5-20260101": false, "claude-haiku-5-5": false, "claude-opus-4-8": false,
	} {
		// server、records 是本地端点及其收到的请求。
		server, records := newTestServer(t, func(int) (int, string) { return 200, anthropicOK })
		// err 是调用错误。
		if _, err := Complete(context.Background(), Endpoint{Protocol: ProtocolAnthropic, BaseURL: server.URL, Model: model, HTTPClient: server.Client()},
			Request{UserText: "hi", DisableThinking: true}); err != nil { // err 是调用错误。
			t.Fatal(err)
		}
		// body 是请求体；hasThinking、hasEffort 表示两种控制字段是否存在。
		body := (*records)[0].Body
		// hasThinking 表示是否携带思考开关。
		_, hasThinking := body["thinking"]
		// hasEffort 表示是否携带投入等级。
		_, hasEffort := body["output_config"]
		if hasThinking == always || hasEffort != always {
			t.Fatalf("model=%s body=%v", model, body)
		}
	}
}
