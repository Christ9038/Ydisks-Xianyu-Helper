package logsafe

import (
	"strings"
	"testing"
)

// TestTextRedactsCommonCredentialForms 验证认证头、完整 Cookie 序列、JSON 与带前缀键名中的秘密都会被清理。
func TestTextRedactsCommonCredentialForms(t *testing.T) {
	// raw 是包含 SECRETVALUE 的诊断文本。
	for _, raw := range []string{
		`Authorization: Bearer SECRETVALUE`, `Cookie: a=1; cookie2=SECRETVALUE; _m_h5_tk=SECRETVALUE_1; end`,
		`{"token":"SECRETVALUE"}`, `{\"client_secret\":\"SECRETVALUE\"}`, `app_secret=SECRETVALUE`, `_m_h5_tk=SECRETVALUE`, `cookies="unb=1; sgcookie=SECRETVALUE"`,
	} {
		if got := Text(raw); strings.Contains(got, "SECRETVALUE") { // got 是清理后的文本。
			t.Fatalf("泄露: %s => %s", raw, got)
		}
	}
	if got := Text("连接失败，max_tokens 超限，共 3 个账号"); got != "连接失败，max_tokens 超限，共 3 个账号" { // got 应保持原样。
		t.Fatalf("普通文本被改写: %s", got)
	}
}
