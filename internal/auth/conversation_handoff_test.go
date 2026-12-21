package auth

import (
	"net/http"
	"testing"
	"xianyu-go/internal/application/apikey"
)

// TestConversationHandoffScope 验证共享资源的两个明确动作只开放 chat:takeover，不开放专用 GET 或相邻路径。
func TestConversationHandoffScope(t *testing.T) {
	// scope、allowed 是既有严格路径权限解析结果。
	scope, allowed := requiredAPIKeyScope(http.MethodPut, "/api/v1/chat/sessions/handoff")
	if !allowed || scope != apikey.ScopeChatTakeover {
		t.Fatalf("接管权限=%q allowed=%v", scope, allowed)
	}
	// path 是不得误放行的相邻资源或非标准路径。
	for _, path := range []string{"/api/v1/chat/sessions/handoff/", "/api/v1/chat/sessions/handoff/other"} {
		// allowed 必须对非标准或额外子资源路径保持拒绝。
		if _, allowed := requiredAPIKeyScope(http.MethodPut, path); allowed {
			t.Fatalf("错误放行=%s", path)
		}
	}
	// allowed 对未注册的专用查询方法必须保持拒绝。
	if _, allowed := requiredAPIKeyScope(http.MethodGet, "/api/v1/chat/sessions/handoff"); allowed {
		t.Fatal("不应增加专用状态 GET")
	}
}
