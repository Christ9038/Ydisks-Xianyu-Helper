package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
)

// sendOwnershipApproval 通过完整 Router 发送改挂确认请求并做 OpenAPI 契约校验；method 为 POST 或 DELETE，session 为空表示未登录。
func sendOwnershipApproval(t *testing.T, handler http.Handler, session *http.Cookie, method, orderID, body string) *httptest.ResponseRecorder {
	t.Helper()
	// request 是版本化改挂确认请求。
	request := httptest.NewRequest(method, "/api/v1/orders/"+orderID+"/ownership-approval", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if session != nil {
		request.AddCookie(session)
	}
	// recorder 捕获完整响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code >= http.StatusOK && recorder.Code < http.StatusMultipleChoices {
		assertOpenAPIRecordedSuccessResponse(t, request, recorder)
	} else if recorder.Code != http.StatusUnauthorized {
		assertOpenAPIResponse(t, request, recorder)
	}
	return recorder
}

// getOrderDetailBody 读取订单详情的原始 JSON 文本，非 200 时让测试失败。
func getOrderDetailBody(t *testing.T, handler http.Handler, session *http.Cookie, orderID string) string {
	t.Helper()
	// request 是订单详情请求。
	request := httptest.NewRequest(http.MethodGet, "/api/v1/orders/"+orderID, nil)
	request.AddCookie(session)
	// recorder 捕获详情响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("读取详情失败: %d %s", recorder.Code, recorder.Body.String())
	}
	assertOpenAPIResponse(t, request, recorder)
	return recorder.Body.String()
}

// TestOrderOwnershipApprovalEndToEnd 用真实应用服务和数据库验证改挂确认、详情展示、撤销与各状态码映射；全程不请求平台。
func TestOrderOwnershipApprovalEndToEnd(t *testing.T) {
	// srv、store、cleanup 分别是测试服务、数据库存储和资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是夹具写入上下文。
	ctx := context.Background()
	// admin、err 是固定管理员，第二个账号挂在其名下。
	admin, err := store.Users.GetByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if // err 保存第二个同用户账号创建错误。
	err := store.Cookies.CreateOwned(ctx, "acc-seller", "fixture", admin.ID); err != nil {
		t.Fatal(err)
	}
	if // err 保存错挂订单夹具写入错误。
	_, err := store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,buyer_id,order_status,cookie_id,chat_id,system_shipped) VALUES ('own-1','item1','b1','shipped','acc1','chat1',1)`); err != nil {
		t.Fatal(err)
	}
	// handler 是完整路由树。
	handler := srv.Router()
	// session 是管理员登录会话。
	session := loginHelper(t, handler)

	if // unauthenticated 是未登录请求的响应
	unauthenticated := sendOwnershipApproval(t, handler, nil, http.MethodPost, "own-1", `{"target_cookie_id":"acc-seller"}`); unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401: %d", unauthenticated.Code)
	}
	if // malformed 是非法 JSON 请求的响应
	malformed := sendOwnershipApproval(t, handler, session, http.MethodPost, "own-1", `not-json`); malformed.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 应 400: %d", malformed.Code)
	}
	if // missing 是订单不存在时的响应
	missing := sendOwnershipApproval(t, handler, session, http.MethodPost, "own-missing", `{"target_cookie_id":"acc-seller"}`); missing.Code != http.StatusNotFound {
		t.Fatalf("订单不存在应 404: %d", missing.Code)
	}
	if // foreign 是目标账号越权时的响应
	foreign := sendOwnershipApproval(t, handler, session, http.MethodPost, "own-1", `{"target_cookie_id":"no-such"}`); foreign.Code != http.StatusForbidden {
		t.Fatalf("目标账号不属于当前用户应 403: %d", foreign.Code)
	}
	if // same 是目标为当前账号时的响应
	same := sendOwnershipApproval(t, handler, session, http.MethodPost, "own-1", `{"target_cookie_id":"acc1"}`); same.Code != http.StatusConflict {
		t.Fatalf("目标为当前账号应 409: %d", same.Code)
	}
	// approved 是成功确认的响应。
	approved := sendOwnershipApproval(t, handler, session, http.MethodPost, "own-1", `{"target_cookie_id":"acc-seller"}`)
	if approved.Code != http.StatusOK {
		t.Fatalf("确认应成功: %d %s", approved.Code, approved.Body.String())
	}
	// response 是解码后的确认响应。
	var response orderOwnershipApprovalResponseDTO
	if // err 是响应反序列化错误。
	err := json.Unmarshal(approved.Body.Bytes(), &response); err != nil || !response.Success ||
		response.Data.OrderID != "own-1" || response.Data.TargetCookieID != "acc-seller" || response.Data.ApprovedAt <= 0 {
		t.Fatalf("确认响应=%+v err=%v", response, err)
	}
	// detail 是订单详情响应，必须带出待执行的确认。
	detail := getOrderDetailBody(t, handler, session, "own-1")
	if !strings.Contains(detail, `"ownership_approval":{"order_id":"own-1","target_cookie_id":"acc-seller"`) {
		t.Fatalf("详情应包含改挂确认: %s", detail)
	}
	// 确认只记录，不改订单归属。
	if order, err := store.Orders.Get(ctx, "own-1"); err != nil || order.CookieID != "acc1" {
		t.Fatalf("确认不应立即改挂: %+v err=%v", order, err)
	}
	if // missingRevoke 是撤销不存在订单的响应
	missingRevoke := sendOwnershipApproval(t, handler, session, http.MethodDelete, "own-missing", ``); missingRevoke.Code != http.StatusNotFound {
		t.Fatalf("撤销不存在订单应 404: %d", missingRevoke.Code)
	}
	// 撤销与重复撤销都成功。
	for range 2 {
		if // revoked 是撤销请求的响应
		revoked := sendOwnershipApproval(t, handler, session, http.MethodDelete, "own-1", ``); revoked.Code != http.StatusOK {
			t.Fatalf("撤销应成功: %d %s", revoked.Code, revoked.Body.String())
		}
	}
	if // detail 是撤销后的订单详情 JSON
	detail := getOrderDetailBody(t, handler, session, "own-1"); strings.Contains(detail, "ownership_approval") {
		t.Fatalf("撤销后详情不应包含确认: %s", detail)
	}
}

// TestOrderOwnershipApprovalErrorMapping 用可编程订单 Port 覆盖未知错误到 500 的映射。
func TestOrderOwnershipApprovalErrorMapping(t *testing.T) {
	// srv、cleanup 分别是测试服务和资源释放函数。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// failure 是模拟的数据库故障。
	failure := errors.New("数据库不可用")
	srv.applications.orders = orderAdapterPortFake{
		approveFn: func(context.Context, int64, string, string) (orderapp.OwnershipApproval, error) {
			return orderapp.OwnershipApproval{}, failure
		},
		revokeFn: func(context.Context, int64, string) error { return failure },
	}
	// handler 是完整路由树。
	handler := srv.Router()
	// session 是管理员登录会话。
	session := loginHelper(t, handler)
	if // approve 是确认请求的响应
	approve := sendOwnershipApproval(t, handler, session, http.MethodPost, "o", `{"target_cookie_id":"acc2"}`); approve.Code != http.StatusInternalServerError {
		t.Fatalf("未知错误应 500: %d", approve.Code)
	}
	if // revoke 是撤销请求的响应
	revoke := sendOwnershipApproval(t, handler, session, http.MethodDelete, "o", ``); revoke.Code != http.StatusInternalServerError {
		t.Fatalf("未知错误应 500: %d", revoke.Code)
	}
}
