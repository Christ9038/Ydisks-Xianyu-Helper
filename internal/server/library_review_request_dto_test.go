package server

import (
	"encoding/json"
	"testing"
)

// TestLibraryTemplateReviewRequestDefaultsOmittedWaitHours 验证资源库模板求评价 DTO：省略或为 null 的 after_shipped_hours
// 按默认 72 小时解码，显式 0（立即发送）与其他整数原样保留，非法 JSON 返回错误。
func TestLibraryTemplateReviewRequestDefaultsOmittedWaitHours(t *testing.T) {
	// cases 是请求 JSON 到期望等待小时的表。
	cases := map[string]int{
		`{"enabled":true,"message":"请评价","max_attempts":1}`:                            72,
		`{"enabled":true,"after_shipped_hours":null,"message":"请评价","max_attempts":1}`: 72,
		`{"enabled":true,"after_shipped_hours":0,"message":"请评价","max_attempts":1}`:    0,
		`{"enabled":true,"after_shipped_hours":24,"message":"请评价","max_attempts":1}`:   24,
	}
	// raw、want 是当前请求 JSON 与期望值。
	for raw, want := range cases {
		// decoded 是解码后的求评价 DTO。
		var decoded libraryTemplateReviewRequest
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil || decoded.AfterShippedHours != want || !decoded.Enabled || decoded.Message != "请评价" { // err 是解码错误。
			t.Errorf("%s => %+v err=%v want hours %d", raw, decoded, err, want)
		}
	}
	// nested 验证作为自动化配置字段时同样生效。
	var nested libraryTemplateAutomation
	if err := json.Unmarshal([]byte(`{"review_request":{"enabled":true,"message":"m","max_attempts":1}}`), &nested); err != nil || nested.ReviewRequest.AfterShippedHours != 72 { // err 是嵌套解码错误。
		t.Fatalf("嵌套解码应默认 72: %+v err=%v", nested.ReviewRequest, err)
	}
	// invalid 是类型错误的请求，必须返回解码错误。
	var invalid libraryTemplateReviewRequest
	if err := json.Unmarshal([]byte(`{"after_shipped_hours":"abc"}`), &invalid); err == nil { // err 是期望的解码错误。
		t.Fatal("非法类型应返回解码错误")
	}
}
