package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
)

// postReassignOrder 通过完整 Router 发送改挂请求，并对响应做 OpenAPI 契约校验；session 为空表示未登录。
func postReassignOrder(t *testing.T, handler http.Handler, session *http.Cookie, orderID, body string) *httptest.ResponseRecorder {
	t.Helper()
	// request 是版本化改挂请求。
	request := httptest.NewRequest(http.MethodPost, "/api/v1/orders/"+orderID+"/reassign", bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	if session != nil {
		request.AddCookie(session)
	}
	// recorder 保存响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code >= http.StatusOK && recorder.Code < http.StatusMultipleChoices {
		assertOpenAPIRecordedSuccessResponse(t, request, recorder)
	} else if recorder.Code != http.StatusUnauthorized {
		assertOpenAPIResponse(t, request, recorder)
	}
	return recorder
}

// TestReassignOrderEndToEnd 覆盖改挂的未登录、未确认、成功与冲突路径。
func TestReassignOrderEndToEnd(t *testing.T) {
	// srv、cleanup 是带真实路由的测试服务。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整 HTTP 路由。
	handler := srv.Router()
	// session 是管理员登录 Cookie。
	session := loginHelper(t, handler)

	// unauthenticated 是未登录改挂响应。
	if unauthenticated := postReassignOrder(t, handler, nil, "o1", `{"target_cookie_id":"seller","confirm":true}`); unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("未登录状态码=%d", unauthenticated.Code)
	}
	// notConfirmed 是缺少 confirm=true 的改挂响应。
	if notConfirmed := postReassignOrder(t, handler, session, "o1", `{"target_cookie_id":"seller","confirm":false}`); notConfirmed.Code != http.StatusBadRequest {
		t.Fatalf("未确认状态码=%d body=%s", notConfirmed.Code, notConfirmed.Body.String())
	}

	srv.applications.orders = orderAdapterPortFake{
		reassignFn: func(_ context.Context, request orderapp.ReassignRequest) (orderapp.ReassignResult, error) {
			return orderapp.ReassignResult{
				OrderID: request.OrderID, OldCookieID: "buyer", NewCookieID: request.TargetCookieID,
				CardsAlreadyDelivered: true, Message: "订单已改挂；该订单此前已发卡，完整发货已禁用，请仅确认平台发货状态",
			}, nil
		},
	}
	// succeeded 是改挂成功响应。
	succeeded := postReassignOrder(t, handler, session, "o1", `{"target_cookie_id":"seller","confirm":true}`)
	if succeeded.Code != http.StatusOK {
		t.Fatalf("成功状态码=%d body=%s", succeeded.Code, succeeded.Body.String())
	}
	// payload 保存成功响应。
	var payload reassignOrderResponseDTO
	// err 是成功响应解码错误。
	if err := json.Unmarshal(succeeded.Body.Bytes(), &payload); err != nil || !payload.Success || !payload.CardsAlreadyDelivered || payload.NewCookieID != "seller" {
		t.Fatalf("payload=%+v err=%v", payload, err)
	}

	srv.applications.orders = orderAdapterPortFake{
		reassignFn: func(context.Context, orderapp.ReassignRequest) (orderapp.ReassignResult, error) {
			return orderapp.ReassignResult{}, orderapp.ErrReassignConflict
		},
	}
	// conflicted 是改挂冲突响应。
	conflicted := postReassignOrder(t, handler, session, "o1", `{"target_cookie_id":"seller","confirm":true}`)
	if conflicted.Code != http.StatusConflict {
		t.Fatalf("冲突状态码=%d body=%s", conflicted.Code, conflicted.Body.String())
	}
}
