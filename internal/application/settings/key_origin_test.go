package settings

import (
	"context"
	"errors"
	"testing"
)

// TestStoredAIKeyOnlyGoesToSavedOrigin 验证已保存密钥只能发往已保存地址的同一来源；自带密钥时不受限制，读取失败不放行。
func TestStoredAIKeyOnlyGoesToSavedOrigin(t *testing.T) {
	// cases 是请求地址、是否使用已保存密钥与期望是否要求重填。
	cases := []struct {
		target  string
		stored  bool
		reentry bool
	}{
		{"https://api.example.com/v2", true, false},
		{"https://API.example.com:443/v1", true, false},
		{"http://api.example.com/v1", true, true},
		{"https://api.example.com:8443/v1", true, true},
		{"https://evil.example/v1", true, true},
		{"https://evil.example/v1", false, false},
		{"::bad", true, true},
	}
	// service 使用已保存地址 https://api.example.com/v1。
	service := NewService(&settingsRepositoryFake{systemValues: map[string]string{"ai_api_url": "https://api.example.com/v1"}}, nil)
	// tc 是当前用例。
	for _, tc := range cases {
		// err 是密钥去向校验结果。
		if err := service.requireAIKeyReentry(context.Background(), tc.stored, "key", tc.target); errors.Is(err, ErrAIKeyReentryRequired) != tc.reentry {
			t.Fatalf("%+v: err=%v", tc, err)
		}
	}
	// readErr 是设置读取故障。
	readErr := errors.New("database down")
	// broken 是无法读取设置的服务。
	broken := NewService(&settingsRepositoryFake{systemErr: readErr}, nil)
	// err 必须保留读取故障，不能当作同源放行。
	if err := broken.requireAIKeyReentry(context.Background(), true, "key", "https://api.example.com/v1"); !errors.Is(err, readErr) {
		t.Fatalf("err=%v", err)
	}
}
