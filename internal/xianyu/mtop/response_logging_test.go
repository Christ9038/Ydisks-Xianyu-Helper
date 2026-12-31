package mtop

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xianyu-go/internal/logging"
)

// TestPolishResponseLogging 验证擦亮接口的响应内容被记录并脱敏，未标记的请求不记录正文。
func TestPolishResponseLogging(t *testing.T) {
	// server 按路径返回业务失败或成功，响应中混入伪造的凭证。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/primary" {
			_, _ = io.WriteString(w, `{"ret":["FAIL_BIZ_NOT_SHOP::仅支持鱼小铺"],"data":{"accessToken":"fake-one","url":"https:\/\/h5api.example.com\/punish?x5secdata=fake-two"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"ret":["SUCCESS::调用成功"],"data":{"headerType":2,"exposureCoin":{"hasPolish":true}}}`)
	}))
	defer server.Close()
	// output 收集日志。
	var output bytes.Buffer
	// client 是指向本地服务的客户端。
	client := &ClientImpl{HTTPClient: server.Client(), PolishItemURL: server.URL + "/primary", SuperExposureURL: server.URL + "/state", ShopExposureURL: server.URL + "/state", Logger: logging.NewLogger(&output, "json")}
	// result、err 是未标记时的擦亮结果。
	if result, err := client.PolishAccount(context.Background(), "unb=1; _m_h5_tk=fake_1", true); err == nil {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if strings.Contains(output.String(), "MTOP 响应内容") {
		t.Fatal("未标记的请求不应记录响应内容")
	}
	// ctx 要求记录响应并附带账号。
	ctx := WithResponseLogging(logging.With(context.Background(), slog.String("account", "acc-1")))
	// result、err 是标记后的擦亮结果。
	// 业务失败的响应也必须记录。
	if result, err := client.PolishAccount(ctx, "unb=1; _m_h5_tk=fake_1", true); err == nil {
		t.Fatalf("result=%+v", result)
	}
	// state、err 是标记后的状态查询结果。
	if state, err := client.FetchPolishState(ctx, "unb=1; _m_h5_tk=fake_1"); err != nil || !state.Polished {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	// text 是全部日志。
	text := output.String()
	// want 是必须出现的诊断信息。
	for _, want := range []string{"仅支持鱼小铺", `"account":"acc-1"`, "mtop.taobao.idle.item.polish", "mtop.taobao.idle.super.exposure", "hasPolish", `"status":200`} {
		if !strings.Contains(text, want) {
			t.Fatalf("日志缺少 %q：%s", want, text)
		}
	}
	// secret 是不得出现的伪造凭证。
	for _, secret := range []string{"fake-one", "fake-two", "fake_1"} {
		if strings.Contains(text, secret) {
			t.Fatalf("日志泄漏 %q", secret)
		}
	}
	server.Close()
	output.Reset()
	// err 是连接失败的错误，也必须留下记录。
	if _, err := client.PolishAccount(ctx, "unb=1; _m_h5_tk=fake_1", true); err == nil || !strings.Contains(output.String(), "MTOP 响应内容") {
		t.Fatalf("err=%v log=%s", err, output.String())
	}
}

// TestSafeResponseText 验证网页响应保留原文，超长内容先脱敏再截断。
func TestSafeResponseText(t *testing.T) {
	// got 是网页响应的日志文本。
	if got := safeResponseText([]byte("<html>登录</html>")); got != "<html>登录</html>" {
		t.Fatalf("got=%q", got)
	}
	// long 是在截断位置附近含凭证的超长 JSON。
	long := `{"a":"` + strings.Repeat("x", responseLogLimit-30) + `","token":"fake-secret-value"}`
	// got 是截断后的文本。
	if got := safeResponseText([]byte(long)); len(got) > responseLogLimit+3 || strings.Contains(got, "fake") {
		t.Fatalf("len=%d", len(got))
	}
}
