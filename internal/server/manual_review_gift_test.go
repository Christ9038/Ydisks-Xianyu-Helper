package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
)

// postManualReviewGift 通过完整 Router 发送评价赠品补发请求，并对响应做 OpenAPI 契约校验；session 为空表示未登录。
func postManualReviewGift(t *testing.T, handler http.Handler, session *http.Cookie, orderID string) *httptest.ResponseRecorder {
	t.Helper()
	// request 是版本化评价赠品补发请求。
	request := httptest.NewRequest(http.MethodPost, "/api/v1/orders/"+orderID+"/manual-review-gift", nil)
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

// TestManualReviewGiftEndToEnd 覆盖评价赠品补发的未登录、不存在、成功和业务拒绝路径。
func TestManualReviewGiftEndToEnd(t *testing.T) {
	// srv、store、cleanup 是带真实路由的测试服务。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整 HTTP 路由。
	handler := srv.Router()
	// session 是管理员登录 Cookie。
	session := loginHelper(t, handler)
	// upsertErr 保存写入补发夹具订单失败原因。
	if _, upsertErr := store.DB.ExecContext(context.Background(), `INSERT INTO orders (order_id,item_id,buyer_id,order_status,cookie_id,chat_id) VALUES ('gift-ok','item-1','buyer-1','completed','acc1','chat-1')`); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// unauthenticated 是未携带会话时的响应，必须被认证中间件拦截。
	if unauthenticated := postManualReviewGift(t, handler, nil, "gift-ok"); unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("未登录状态码=%d", unauthenticated.Code)
	}
	// missing 是订单不存在时的响应。
	if missing := postManualReviewGift(t, handler, session, "gift-missing"); missing.Code != http.StatusNotFound {
		t.Fatalf("缺失订单状态码=%d body=%s", missing.Code, missing.Body.String())
	}
	// 注入可成功的应用层端口，避免依赖真实自动化中心与规则。
	srv.applications.orders = orderAdapterPortFake{
		manualReviewGiftFn: func(_ context.Context, request orderapp.ManualReviewGiftRequest) (orderapp.ManualReviewGiftResult, error) {
			if request.OrderID != "gift-ok" {
				return orderapp.ManualReviewGiftResult{}, orderapp.ErrNotFound
			}
			return orderapp.ManualReviewGiftResult{OrderID: request.OrderID, SentCount: 1, Status: "succeeded", Message: "评价赠品补发成功，已发送1条消息给买家"}, nil
		},
	}
	// succeeded 保存成功响应。
	succeeded := postManualReviewGift(t, handler, session, "gift-ok")
	if succeeded.Code != http.StatusOK {
		t.Fatalf("成功状态码=%d body=%s", succeeded.Code, succeeded.Body.String())
	}
	// 注入业务拒绝路径。
	srv.applications.orders = orderAdapterPortFake{
		manualReviewGiftFn: func(context.Context, orderapp.ManualReviewGiftRequest) (orderapp.ManualReviewGiftResult, error) {
			return orderapp.ManualReviewGiftResult{}, errors.Join(orderapp.ErrReviewGiftRejected, errors.New("该订单已成功发送评价赠品"))
		},
	}
	// rejected 保存冲突响应。
	rejected := postManualReviewGift(t, handler, session, "gift-ok")
	if rejected.Code != http.StatusConflict {
		t.Fatalf("拒绝状态码=%d body=%s", rejected.Code, rejected.Body.String())
	}
}
