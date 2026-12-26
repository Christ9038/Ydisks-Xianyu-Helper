package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// TestSecurityViolationsContract 验证安全中心违规列表的成功响应符合 OpenAPI 契约。
func TestSecurityViolationsContract(t *testing.T) {
	// gateway 是本用例独占的模拟平台。
	gateway := mtopsim.New()
	// srv、store 是接入模拟平台的测试服务器。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	setTestMTop(srv, gateway.Client())
	// ctx 是夹具写入上下文。
	ctx := context.Background()
	// admin、err 是账号归属用户。
	admin, err := store.Users.GetAdmin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// cookieErr 保存写入模拟账号凭证的错误。
	if cookieErr := store.Cookies.Save(ctx, "acc-security", gateway.AddAccount("seller-security", "模拟卖家"), admin.ID); cookieErr != nil {
		t.Fatal(cookieErr)
	}
	// handler 是包含版本化路由的真实 chi Router。
	handler := srv.Router()
	// sessionCookie 是管理员会话 Cookie。
	sessionCookie := loginHelper(t, handler)
	// violationsRequest 是带账号和分页参数的安全中心违规列表查询。
	violationsRequest := httptest.NewRequest(http.MethodGet, "/api/v1/security/violations?cookie_id=acc-security&page=1&page_size=20", nil)
	violationsRequest.AddCookie(sessionCookie)
	// violationsRecorder 是捕获违规列表响应的记录器。
	violationsRecorder := httptest.NewRecorder()
	handler.ServeHTTP(violationsRecorder, violationsRequest)
	assertOpenAPISuccessResponse(t, violationsRequest, violationsRecorder)
}

// TestSecurityViolationsPlatformBlock 验证风控与登录失效返回停止类错误码，且阻断期间不再请求平台。
func TestSecurityViolationsPlatformBlock(t *testing.T) {
	// testCase 是平台阻断方式与期望错误码。
	for _, testCase := range []struct {
		// code 是期望的停止类错误码。
		code string
		// block 让模拟平台进入对应阻断状态。
		block func(*mtopsim.Gateway)
	}{
		{"platform_risk_verification", func(gateway *mtopsim.Gateway) { gateway.SetRiskControl("seller-security", true) }},
		{"platform_session_expired", func(gateway *mtopsim.Gateway) { gateway.ExpireSession("seller-security") }},
	} {
		t.Run(testCase.code, func(t *testing.T) {
			// gateway 是本用例独占的模拟平台。
			gateway := mtopsim.New()
			// srv、store、cleanup 是接入模拟平台的测试服务器。
			srv, store, cleanup := newTestServer(t)
			defer cleanup()
			setTestMTop(srv, gateway.Client())
			// ctx 是夹具写入上下文。
			ctx := context.Background()
			// admin、err 是账号归属用户。
			admin, err := store.Users.GetAdmin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			// saveErr 保存写入模拟账号凭证的错误。
			if saveErr := store.Cookies.Save(ctx, "acc-security", gateway.AddAccount("seller-security", "模拟卖家"), admin.ID); saveErr != nil {
				t.Fatal(saveErr)
			}
			testCase.block(gateway)
			// handler 是包含版本化路由的真实 Router。
			handler := srv.Router()
			// sessionCookie 是管理员会话 Cookie。
			sessionCookie := loginHelper(t, handler)
			// 第二次请求必须由本地阻断直接返回同一错误码。
			for range 2 {
				// request 是违规列表查询。
				request := httptest.NewRequest(http.MethodGet, "/api/v1/security/violations?cookie_id=acc-security", nil)
				request.AddCookie(sessionCookie)
				// recorder 捕获错误响应。
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, request)
				if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), testCase.code) {
					t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
				}
			}
			// calls 是到达平台的违规列表请求数。
			if calls := gateway.CallCount(mtopsim.APIViolationList); calls != 1 {
				t.Fatalf("阻断期间不应继续请求平台，calls=%d", calls)
			}
		})
	}
}
