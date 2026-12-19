package settings

import (
	"context"
	"strings"
	"testing"
)

// TestServiceValidateAITemperatureAndDisableThinking 验证全局采样温度范围、Anthropic 上限与关闭思考布尔值校验。
func TestServiceValidateAITemperatureAndDisableThinking(t *testing.T) {
	// ctx 是单测共用上下文。
	ctx := context.Background()

	// validCases 覆盖留空、边界值及合法开关取值。
	validCases := []map[string]string{
		{"ai_temperature": "", "ai_disable_thinking": "false"},
		{"ai_temperature": "0", "ai_disable_thinking": "true"},
		{"ai_temperature": "0.3", "ai_api_protocol": "openai"},
		{"ai_temperature": "2", "ai_api_protocol": "openai"},
		{"ai_temperature": "1", "ai_api_protocol": "anthropic"},
	}
	// values 是当前合法的系统设置变更集合。
	for _, values := range validCases {
		// repo 是每次测试独立的内存仓储。
		repo := &settingsRepositoryFake{}
		// service 是被测设置应用服务。
		service := NewService(repo, nil)
		// err 是保存合法系统设置时的返回错误，应为空。
		if err := service.ApplySystemChanges(ctx, 1, values, nil); err != nil {
			t.Fatalf("合法设置 %v 不应失败: %v", values, err)
		}
	}

	// invalidCases 覆盖非数字、负数、超上限、NaN/Inf、Anthropic 超 1 与非法布尔开关。
	invalidCases := []struct {
		values  map[string]string
		wantSub string
	}{
		{values: map[string]string{"ai_temperature": "abc"}, wantSub: "ai_temperature"},
		{values: map[string]string{"ai_temperature": "-0.1"}, wantSub: "ai_temperature"},
		{values: map[string]string{"ai_temperature": "2.1"}, wantSub: "ai_temperature"},
		{values: map[string]string{"ai_temperature": "NaN"}, wantSub: "ai_temperature"},
		{values: map[string]string{"ai_temperature": "Inf"}, wantSub: "ai_temperature"},
		{values: map[string]string{"ai_api_protocol": "anthropic", "ai_temperature": "1.2"}, wantSub: "Anthropic"},
		{values: map[string]string{"ai_disable_thinking": "maybe"}, wantSub: "ai_disable_thinking"},
	}
	// tc 是当前非法设置用例。
	for _, tc := range invalidCases {
		// repo 是每次测试独立的内存仓储。
		repo := &settingsRepositoryFake{}
		// service 是被测设置应用服务。
		service := NewService(repo, nil)
		// err 保存预期返回的校验错误。
		err := service.ApplySystemChanges(ctx, 1, tc.values, nil)
		if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
			t.Fatalf("非法设置 %v 应返回包含 %q 的错误，实际=%v", tc.values, tc.wantSub, err)
		}
	}
}
