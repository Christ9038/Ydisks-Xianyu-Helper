package adapter

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/mtop"
)

// securityPageTransport 对所有请求返回同一个网页，address 是跳转后的最终地址。
type securityPageTransport struct {
	// address 是响应对应的最终地址。
	address string
	// status 是 HTTP 状态码。
	status int
	// calls 是收到的请求数。
	calls int
}

// RoundTrip 返回内嵌验证码脚本的网页，不访问网络。
func (transport *securityPageTransport) RoundTrip(*http.Request) (*http.Response, error) {
	transport.calls++
	// final 是跳转后的请求。
	final, err := http.NewRequest(http.MethodGet, transport.address, nil)
	if err != nil {
		return nil, err
	}
	// body 是登录页与验证页共有的网页内容。
	body := io.NopCloser(strings.NewReader(`<html><script src="/captcha.js"></script></html>`))
	return &http.Response{StatusCode: transport.status, Header: http.Header{}, Body: body, Request: final}, nil
}

// TestSecurityPageBlockDrivesRecovery 用真实 MTOP 客户端验证从识别网页到处理账号的整条链路：
// 登录页触发一次续期；验证页（含以 401 返回的）只暂停账号、不续期；两者都不再继续请求平台。
func TestSecurityPageBlockDrivesRecovery(t *testing.T) {
	// testCase 是平台返回的网页及期望处理结果。
	for _, testCase := range []struct {
		// name 是用例名称。
		name string
		// address 是跳转后的最终地址。
		address string
		// status 是 HTTP 状态码。
		status int
		// code 是期望返回给页面的停止码。
		code string
		// recovered 是期望的续期次数。
		recovered int
	}{
		{"登录页", "https://passport.goofish.com/mini_login.htm", http.StatusOK, "platform_session_expired", 1},
		{"401验证页", "https://h5api.m.goofish.com/h5/x", http.StatusUnauthorized, "platform_risk_verification", 0},
		{"跳转验证页", "https://passport.goofish.com/punish", http.StatusOK, "platform_risk_verification", 0},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// transport 是返回固定网页的传输层。
			transport := &securityPageTransport{address: testCase.address, status: testCase.status}
			// client 是使用该传输层的真实 MTOP 客户端。
			client := &mtop.ClientImpl{HTTPClient: &http.Client{Transport: transport}}
			// monitor、store、cleanup 提供共用夹具。
			monitor, store, cleanup := newTestMonitor(t, &fakeSecurityClient{}, &fakeNotifyRepository{}, time.Now())
			defer cleanup()
			saveSecurityCookie(t, store, "unb=1; cookie2=session; _m_h5_tk=token_1")
			// recovered 是后台续期次数。
			recovered := 0
			monitor.recovery = NewSecurityRecovery(store, func(context.Context, string, error) { recovered++ })
			// repository 使用真实客户端，并与后台扫描共用阻断记录。
			repository := NewSecurityRepository(store, func() mtop.Client { return client }, nil, nil, monitor.recovery, monitor.hold)
			// query 是违规详情查询参数。
			query := securityDetailQuery(t, store, 1206345041129)
			// attempt 是查询次序；第二次必须被阻断记录拦下。
			for attempt := 1; attempt <= 2; attempt++ {
				// err 是查询错误。
				_, err := repository.FetchViolationDetail(context.Background(), query)
				// coded 是读取停止码的接口。
				var coded interface{ PlatformBlockCode() string }
				if !errors.As(err, &coded) || coded.PlatformBlockCode() != testCase.code {
					t.Fatalf("第 %d 次查询停止码应为 %s，err=%v", attempt, testCase.code, err)
				}
			}
			// closeErr 是等待后台续期结束的错误。
			if closeErr := monitor.Close(context.Background()); closeErr != nil {
				t.Fatal(closeErr)
			}
			if transport.calls != 1 || recovered != testCase.recovered {
				t.Fatalf("请求 %d 次（应为 1），续期 %d 次（应为 %d）", transport.calls, recovered, testCase.recovered)
			}
		})
	}
}
