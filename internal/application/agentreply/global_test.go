package agentreply

import (
	"errors"
	"testing"
)

// TestGlobalAgentConfigurationWorkflow 验证个人与账号共用兼容、校验与令牌工作流，个人摘要不伪装账号身份。
func TestGlobalAgentConfigurationWorkflow(t *testing.T) {
	// repository、tester 是当前个人范围独立的内存仓储与出站测试替身。
	repository := &fakeRepository{}
	// tester 不执行网络或买家发送，只记录交给通用协议层的输入。
	tester := &fakeTester{result: TestResult{Status: TestStatusOK}}
	// service 账号范围与个人范围使用不同仓储，不能共用配置键空间。
	service := NewServiceWithGlobal(&fakeRepository{owner: 1}, repository, tester)
	// settings、err 是未配置时的个人默认值。
	settings, err := service.GetGlobal(t.Context(), 1)
	if err != nil || settings.Enabled || settings.CookieID != "" || settings.Protocol != ProtocolV1 {
		t.Fatal("个人配置应独立默认关闭")
	}
	if _, err = service.UpdateGlobal(t.Context(), 1, Draft{Enabled: true}); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("个人配置未复用地址必填校验")
	}
	settings, err = service.UpdateGlobal(t.Context(), 1, Draft{Enabled: true, EndpointURL: "https://agent.example.test"})
	if err != nil || !settings.Enabled || settings.CookieID != "" {
		t.Fatal("个人保存失败或泄漏了内部配置键")
	}
	if _, err = service.TestGlobal(t.Context(), 1, TestInput{EndpointURL: "https://agent.example.test"}); err != nil {
		t.Fatal(err)
	}
	if tester.got.URL != "https://agent.example.test" {
		t.Fatal("个人测试未复用通用出站测试")
	}
	if _, err = service.GetGlobal(t.Context(), 0); !errors.Is(err, ErrInvalidUser) {
		t.Fatal("非法用户被放行")
	}
	if _, err = service.UpdateGlobal(t.Context(), 0, Draft{}); !errors.Is(err, ErrInvalidUser) {
		t.Fatal("非法用户可保存")
	}
	if _, err = service.TestGlobal(t.Context(), 0, TestInput{}); !errors.Is(err, ErrInvalidUser) {
		t.Fatal("非法用户可借用令牌测试")
	}
	// accountOnly 是历史账号专用构造，不应意外启用个人配置功能。
	accountOnly := NewService(repository, tester)
	if _, err = accountOnly.GetGlobal(t.Context(), 1); !errors.Is(err, ErrUnavailable) {
		t.Fatal("缺失个人配置依赖未拒绝")
	}
	if _, err = accountOnly.UpdateGlobal(t.Context(), 1, Draft{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("缺失个人保存依赖未拒绝")
	}
	if _, err = accountOnly.TestGlobal(t.Context(), 1, TestInput{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal("缺失个人测试依赖未拒绝")
	}
}
