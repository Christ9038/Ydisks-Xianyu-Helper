package server

import (
	"context"
	"net/http"
	"net/http/httptest"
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
