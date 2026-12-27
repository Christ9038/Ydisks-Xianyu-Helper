package mtop

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestSecurityRequestsFollowRealRedirect 用本地 HTTPS 服务完成真实跳转，验证三个安全中心接口按跳转后的地址识别登录页与验证页。
func TestSecurityRequestsFollowRealRedirect(t *testing.T) {
	// testCase 是跳转目标与期望分类。
	for _, testCase := range []struct {
		// host、path 是跳转后的主机名与路径。
		host, path string
		// redirect 是跳转状态码；302 会改用 GET，307 保留 POST。
		redirect int
		// want 是期望的错误分类。
		want MTopErrorKind
	}{
		{"passport.goofish.com", "/mini_login.htm", http.StatusFound, MTopErrorSessionExpired},
		{"login.taobao.com", "/member/login.jhtml", http.StatusTemporaryRedirect, MTopErrorSessionExpired},
		{"passport.goofish.com", "/iv/mini/normal_validate.htm", http.StatusFound, MTopErrorRiskVerification},
		{"h5api.m.goofish.com", "/punish", http.StatusTemporaryRedirect, MTopErrorRiskVerification},
	} {
		// landed 记录跳转目标收到的请求数。
		landed := 0
		// server 按主机名与路径区分接口请求和跳转目标，所有页面都内嵌验证码脚本。
		server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if request.Host != testCase.host || request.URL.Path != testCase.path {
				http.Redirect(writer, request, "https://"+testCase.host+testCase.path+"?from=mtop", testCase.redirect)
				return
			}
			landed++
			writer.Header().Set("Content-Type", "text/html")
			fmt.Fprint(writer, `<html><script src="/captcha.js"></script></html>`)
		}))
		// transport 把所有平台域名连接到本地服务，不访问公网。
		transport := server.Client().Transport.(*http.Transport).Clone()
		transport.TLSClientConfig.InsecureSkipVerify = true
		transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		}
		// client 使用标准库的真实跳转处理。
		client := &ClientImpl{HTTPClient: &http.Client{Transport: transport}}
		// ctx、cookies 是请求上下文与虚构凭证。
		ctx, cookies := context.Background(), "unb=1; _m_h5_tk=token_1"
		// detailErr 是违规详情查询错误。
		_, detailErr := client.FetchViolationDetail(ctx, cookies, 1)
		// listErr 是违规列表查询错误。
		_, listErr := client.FetchViolationListPage(ctx, cookies, 1, 20, "")
		// scoreErr 是闲气值查询错误。
		_, scoreErr := client.FetchSecurityScore(ctx, cookies)
		// err 是单个接口的查询错误。
		for _, err := range []error{detailErr, listErr, scoreErr} {
			// kind 是结构化错误分类。
			if kind, _ := MTopErrorKindOf(err); kind != testCase.want {
				t.Errorf("跳转到 %s%s：分类=%v，应为 %v，err=%v", testCase.host, testCase.path, kind, testCase.want, err)
			}
		}
		if landed != 3 {
			t.Errorf("跳转到 %s%s：到达 %d 次，应为每个接口各 1 次", testCase.host, testCase.path, landed)
		}
		transport.CloseIdleConnections()
		server.Close()
	}
}
