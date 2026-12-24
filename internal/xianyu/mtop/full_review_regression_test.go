package mtop

import (
	"encoding/json"
	"errors"
	"testing"
	"unicode/utf8"
)

// TestStandardSoldRefundFinishedIsClosed 验证退款结束后残留的退款标记不会把订单一直停在退款中。
func TestStandardSoldRefundFinishedIsClosed(t *testing.T) {
	// raw、want 是平台订单原文与期望的本地状态。
	for raw, want := range map[string]string{
		`{"bizOrderId":"1","orderStatus":"6","orderStatusMsg":"交易关闭","fastRefund":true}`: "cancelled",
		`{"bizOrderId":"1","orderStatus":"","orderStatusMsg":"退款成功"}`:                    "cancelled",
		`{"bizOrderId":"1","orderStatus":"2","orderStatusMsg":"买家申请退款"}`:                 "refunding",
		`{"bizOrderId":"1","orderStatus":"3","fastRefund":true}`:                         "refunding",
	} {
		// order、ok 是解析结果。
		order, ok := parseStandardSoldOrder(json.RawMessage(raw))
		if !ok || order.OrderStatus != want {
			t.Fatalf("raw=%s status=%s want=%s", raw, order.OrderStatus, want)
		}
	}
}

// TestPublishErrorKeepsPlatformCause 验证发布错误保留底层类型，并且正文里的 login 字样不会误判登录失效。
func TestPublishErrorKeepsPlatformCause(t *testing.T) {
	// expired 是平台明确返回的会话失效。
	expired := classifyPublishError([]string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}, map[string]any{})
	if !IsSessionExpiredErr(expired) {
		t.Fatalf("应识别为会话失效: %v", expired)
	}
	// business 是正文带有 login 字样的普通业务失败。
	business := classifyPublishError([]string{"FAIL_BIZ::标题违规"}, map[string]any{"trace": "login_page"})
	// publishErr 是断言后的发布错误。
	var publishErr *PublishError
	if !errors.As(business, &publishErr) || publishErr.Code != PublishErrorUnknown || publishErr.Unwrap() != nil {
		t.Fatalf("业务失败不应判为登录失效: %v", business)
	}
}

// TestFindStringDeepIsDeterministic 验证同一响应按字段优先级稳定取值。
func TestFindStringDeepIsDeterministic(t *testing.T) {
	// payload 同时包含目标字段和更低优先级的 id。
	payload := map[string]any{"id": "trace", "itemId": "item", "z": map[string]any{"itemId": "z"}, "a": map[string]any{"id": "a"}}
	for range 50 {
		// got 是本次提取结果。
		if got := findStringDeep(payload, "itemId", "id"); got != "item" {
			t.Fatalf("got=%s", got)
		}
		if got := findStringDeep(map[string]any{"b": map[string]any{"id": "b"}, "a": map[string]any{"id": "a"}}, "id"); got != "a" { // got 是子树提取结果。
			t.Fatalf("got=%s", got)
		}
	}
}

// TestTruncateKeepsValidUTF8 验证截断不会切断中文字符。
func TestTruncateKeepsValidUTF8(t *testing.T) {
	// limit 是字节上限。
	for limit := range 7 {
		if got := truncate("闲鱼助", limit); !utf8.ValidString(got) { // got 是截断结果。
			t.Fatalf("limit=%d got=%q", limit, got)
		}
	}
}
