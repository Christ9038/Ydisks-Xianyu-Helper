package adapter

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	settingsapp "xianyu-go/internal/application/settings"
)

// TestAIModelClientMarksInputErrors 使用真实地址校验确认输入问题带 400 标记，远端失败不带。
func TestAIModelClientMarksInputErrors(t *testing.T) {
	// ctx 是测试调用上下文。
	ctx := context.Background()
	// client 是生产装配的模型客户端；非法地址在发出请求前即被拒绝。
	client := NewAIModelClient()
	// endpoint 是固定返回 401 的本地模型端点。
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer endpoint.Close()
	// protocol 是被测模型协议。
	for _, protocol := range []string{"openai", "anthropic"} {
		// baseURL 是缺失或格式错误的服务地址。
		for _, baseURL := range []string{"", "api.example.test/v1", "ftp://example.test", "http://exa mple.test", "://bad"} {
			// listErr 是模型目录读取错误。
			_, listErr := client.Fetch(ctx, baseURL, "k", protocol)
			// testErr 是连接测试错误。
			_, testErr := client.TestConnection(ctx, baseURL, "k", "m", protocol)
			// err 是两个入口依次返回的错误。
			for _, err := range []error{listErr, testErr} {
				// input 接收输入问题标记。
				var input *settingsapp.AIInputError
				if !errors.As(err, &input) {
					t.Errorf("%s %q 应归为输入问题: %v", protocol, baseURL, err)
				}
			}
		}
		// modelErr 是未选择模型时的连接测试错误。
		_, modelErr := client.TestConnection(ctx, endpoint.URL, "k", " ", protocol)
		// input 接收输入问题标记。
		var input *settingsapp.AIInputError
		if !errors.As(modelErr, &input) {
			t.Errorf("%s 未选择模型应归为输入问题: %v", protocol, modelErr)
		}
		// listErr 是远端拒绝认证时的目录读取错误。
		_, listErr := client.Fetch(ctx, endpoint.URL, "k", protocol)
		// testErr 是远端拒绝认证时的连接测试错误。
		_, testErr := client.TestConnection(ctx, endpoint.URL, "k", "m", protocol)
		// err 是两个入口依次返回的远端错误。
		for _, err := range []error{listErr, testErr} {
			if err == nil || errors.As(err, &input) {
				t.Errorf("%s 远端失败不应归为输入问题: %v", protocol, err)
			}
		}
	}
}
