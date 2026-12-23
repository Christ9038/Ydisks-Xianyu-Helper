package mtop

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// TestUploadImageBodyBlockClassification 验证没有跳转时仍按响应正文识别风控与登录失效，且错误文本不含正文。
func TestUploadImageBodyBlockClassification(t *testing.T) {
	// cases 覆盖平台在同一上传地址直接返回拦截内容的各种形式。
	cases := []struct {
		// name 是用例名称。
		name string
		// status 是响应状态码。
		status int
		// contentType 是响应媒体类型。
		contentType string
		// body 是响应正文。
		body string
		// kind 是期望的错误分类；空串表示普通上传失败。
		kind MTopErrorKind
	}{
		{"JSON 风控", 200, "application/json", `{"ret":["RGV587_ERROR::SM::secret-body"]}`, MTopErrorRiskVerification},
		{"JSON 风控带验证链接", 200, "application/json", `{"ret":["RGV587_ERROR::SM"],"data":{"url":"https://x.test/punish?x5secdata=secret-body"}}`, MTopErrorRiskVerification},
		{"JSON 登录失效", 200, "application/json", `{"ret":["FAIL_SYS_SESSION_EXPIRED::secret-body"]}`, MTopErrorSessionExpired},
		{"JSON 令牌失效", 200, "application/json", `{"ret":["FAIL_SYS_TOKEN_EXPIRED::secret-body"]}`, MTopErrorTokenExpired},
		{"非 2xx 风控", 403, "application/json", `{"ret":["FAIL_SYS_USER_VALIDATE::secret-body"]}`, MTopErrorRiskVerification},
		{"内嵌验证的网页", 200, "text/html", `<html><script>location="/punish?x5secdata=secret-body"</script></html>`, MTopErrorRiskVerification},
		{"普通网页", 200, "text/html", `<html>secret-body</html>`, ""},
		{"普通错误", 200, "application/json", `{"message":"secret-body"}`, ""},
	}
	// testCase 是当前响应样例。
	for _, testCase := range cases {
		t.Run(testCase.name /* 执行单个响应样例。 */, func(t *testing.T) {
			// transport 用本地响应替换上传接口；任何后续请求都会因未注册而失败。
			transport := &dispatchTransport{handlers: map[string]http.HandlerFunc{
				"_upload": /* 返回当前样例。 */ func(writer http.ResponseWriter, _ *http.Request) {
					writer.Header().Set("Content-Type", testCase.contentType)
					writer.WriteHeader(testCase.status)
					fmt.Fprint(writer, testCase.body)
				},
			}}
			// client 不访问公网。
			client := &ClientImpl{HTTPClient: &http.Client{Transport: transport}}
			// err 是上传错误。
			_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: tinyPNG(t)})
			if err == nil {
				t.Fatal("拦截响应不得当作上传成功")
			}
			if // kind 是错误链中的平台分类。
			kind, _ := MTopErrorKindOf(err); kind != testCase.kind {
				t.Fatalf("分类=%q，期望=%q，err=%v", kind, testCase.kind, err)
			}
			if strings.Contains(err.Error(), "secret-body") {
				t.Fatalf("错误文本泄露响应正文: %v", err)
			}
		})
	}
}
