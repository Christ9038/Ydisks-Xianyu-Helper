package cards

import (
	"strings"
	"testing"
)

// TestNormalizeAPIRefundConfigDefaultsAndValidation 验证退款配置的默认值补齐、未配置收敛和地址、方法、超时校验。
func TestNormalizeAPIRefundConfigDefaultsAndValidation(t *testing.T) {
	// config、err 是带最小退款配置的归一结果及错误。
	config, err := ParseAPIConfig(`{"url":"https://example.com/card","refund":{"enabled":true,"url":" https://example.com/refund "}}`)
	if err != nil || config.Refund == nil {
		t.Fatalf("最小退款配置应可解析 refund=%+v err=%v", config.Refund, err)
	}
	// refund 是补齐默认值后的退款配置。
	refund := config.Refund
	if refund.URL != "https://example.com/refund" || refund.Method != "POST" || refund.Timeout != 10 || refund.ContentType != "application/json" ||
		refund.Headers == nil || refund.Params == nil || refund.Body == nil || !refund.Enabled {
		t.Fatalf("退款默认值补齐错误: %+v", refund)
	}
	// disabledEmpty 是未启用且没有地址的退款配置，应视为未配置。
	disabledEmpty, err := ParseAPIConfig(`{"url":"https://example.com","refund":{"enabled":false,"url":""}}`)
	if err != nil || disabledEmpty.Refund != nil {
		t.Fatalf("未启用且无地址的退款配置应视为未配置 refund=%+v err=%v", disabledEmpty.Refund, err)
	}
	// disabledKept 是关闭但保留地址的退款配置，应原样保存且不计入已配置摘要。
	disabledKept, err := normalizeAPIConfig(`{"url":"https://example.com","refund":{"enabled":false,"url":"https://example.com/r","method":"get"}}`, "")
	if err != nil || !strings.Contains(disabledKept, `"refund"`) {
		t.Fatalf("关闭的退款配置应保留 config=%q err=%v", disabledKept, err)
	}
	if // summary 是关闭退款配置的摘要。
	summary := SummarizeAPIConfig(disabledKept); summary.RefundConfigured || !summary.Ready {
		t.Fatalf("关闭的退款配置不应计为已配置: %+v", summary)
	}
	// invalid 列出每一种应被拒绝的退款配置及期望错误片段。
	invalid := map[string]string{
		`{"url":"https://example.com","refund":{"enabled":true}}`:                                                  "必须填写退款接口地址",
		`{"url":"https://example.com","refund":{"enabled":true,"url":"ftp://example.com"}}`:                        "HTTP(S)",
		`{"url":"https://example.com","refund":{"enabled":true,"url":"https://u:p@example.com"}}`:                  "用户凭据",
		`{"url":"https://example.com","refund":{"enabled":true,"url":"https://example.com","method":"PUT"}}`:       "GET 或 POST",
		`{"url":"https://example.com","refund":{"enabled":true,"url":"https://example.com","timeout_seconds":61}}`: "1 到 60",
	}
	// raw、want 分别是待校验配置和期望的错误片段。
	for raw, want := range invalid {
		if // invalidErr 是非法配置的校验错误。
		_, invalidErr := ParseAPIConfig(raw); invalidErr == nil || !strings.Contains(invalidErr.Error(), want) {
			t.Fatalf("配置 %s 应因 %q 被拒绝，实际 err=%v", raw, want, invalidErr)
		}
	}
}

// TestNormalizeAPIRefundConfigRetainReplaceClear 验证编辑时省略 refund 保留旧配置、提交对象整体替换、显式 null 清除。
func TestNormalizeAPIRefundConfigRetainReplaceClear(t *testing.T) {
	// existing 是包含退款密钥模板的旧配置。
	existing := `{"url":"https://example.com","refund":{"enabled":true,"url":"https://example.com/refund","headers":{"Authorization":"secret"}}}`
	// retained、err 是省略 refund 字段时的归一结果。
	retained, err := normalizeAPIConfig(`{"url":"https://example.com/new"}`, existing)
	if err != nil || !strings.Contains(retained, `"Authorization":"secret"`) {
		t.Fatalf("省略 refund 应保留旧退款配置 config=%q err=%v", retained, err)
	}
	if // summary 是保留后的配置摘要。
	summary := SummarizeAPIConfig(retained); !summary.RefundConfigured {
		t.Fatalf("保留的启用退款配置应计入摘要: %+v", summary)
	}
	// replaced 是提交新退款对象时的归一结果，旧请求头不应残留。
	replaced, err := normalizeAPIConfig(`{"url":"https://example.com","refund":{"enabled":true,"url":"https://example.com/v2"}}`, existing)
	if err != nil || strings.Contains(replaced, "secret") || !strings.Contains(replaced, "/v2") {
		t.Fatalf("提交 refund 对象应整体替换 config=%q err=%v", replaced, err)
	}
	// cleared 是显式 null 时的归一结果。
	cleared, err := normalizeAPIConfig(`{"url":"https://example.com","refund":null}`, existing)
	if err != nil || strings.Contains(cleared, `"refund"`) {
		t.Fatalf("refund 为 null 应清除退款配置 config=%q err=%v", cleared, err)
	}
}

// TestRefundEditorView 验证编辑视图在未配置时为空，配置后带出完整模板文本。
func TestRefundEditorView(t *testing.T) {
	if refundEditorView(nil) != nil {
		t.Fatal("未配置退款时编辑视图应为空")
	}
	// view 是带模板的退款编辑视图。
	view := refundEditorView(&APIRefundConfig{Enabled: true, URL: "https://example.com/r", Method: "POST", Timeout: 5, ContentType: "application/json",
		Headers: map[string]any{"X-Key": "k"}, Params: map[string]any{}, Body: map[string]any{"order": "{order_id}"}})
	if view == nil || !view.Enabled || view.TimeoutSeconds != 5 || view.Headers != `{"X-Key":"k"}` || !strings.Contains(view.Body, `"order": "{order_id}"`) || view.Params != "{}" {
		t.Fatalf("退款编辑视图错误: %+v", view)
	}
}
