package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
)

// postReviewGift 通过完整 Router 发送补发评价赠品请求并做 OpenAPI 契约校验；session 为空表示未登录。
func postReviewGift(t *testing.T, handler http.Handler, session *http.Cookie, orderID string) *httptest.ResponseRecorder {
	t.Helper()
	// request 是版本化补发评价赠品请求。
	request := httptest.NewRequest(http.MethodPost, "/api/v1/orders/"+orderID+"/review-gift", nil)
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

// TestOrderReviewGiftEndToEnd 先用真实应用服务验证鉴权、归属与离线账号拒绝，再替换订单 Port 验证成功响应与各错误码映射；全程不请求平台。
func TestOrderReviewGiftEndToEnd(t *testing.T) {
	// srv、store、cleanup 分别是测试服务、数据库存储和资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是夹具写入上下文。
	ctx := context.Background()
	if // err 保存已完成订单夹具写入错误。
	_, err := store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,buyer_id,order_status,cookie_id,chat_id,system_shipped) VALUES ('gift-1','item1','b1','completed','acc1','chat1',1)`); err != nil {
		t.Fatal(err)
	}
	// handler 是完整路由树。
	handler := srv.Router()
	// session 是管理员登录会话。
	session := loginHelper(t, handler)

	if // unauthenticated 是未登录请求的响应。
	unauthenticated := postReviewGift(t, handler, nil, "gift-1"); unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401: %d", unauthenticated.Code)
	}
	if // missing 是不存在订单的响应。
	missing := postReviewGift(t, handler, session, "no-such-order"); missing.Code != http.StatusNotFound {
		t.Fatalf("不存在订单应 404: %d %s", missing.Code, missing.Body.String())
	}
	if // unready 是测试服务未装配自动化中心时真实服务的响应；账号离线的 409 分支由应用层单测覆盖。
	unready := postReviewGift(t, handler, session, "gift-1"); unready.Code != http.StatusInternalServerError || !strings.Contains(unready.Body.String(), "补发评价赠品失败") {
		t.Fatalf("自动化中心未装配应返回 500: %d %s", unready.Code, unready.Body.String())
	}

	// cases 覆盖成功结果与应用层错误到 HTTP 状态码的映射。
	cases := []struct {
		// name 是用例名称。
		name string
		// outcome、err 是订单 Port 返回值。
		outcome orderapp.ReviewGiftOutcome
		err     error
		// want 是期望状态码，wantBody 是期望响应片段。
		want     int
		wantBody string
	}{
		{"立即发送", orderapp.ReviewGiftOutcome{Started: 1}, nil, http.StatusOK, `"status":"sent"`},
		{"延迟入队", orderapp.ReviewGiftOutcome{Started: 1, Queued: true}, nil, http.StatusOK, `"status":"queued"`},
		{"越权", orderapp.ReviewGiftOutcome{}, orderapp.ErrForbidden, http.StatusNotFound, "订单不存在"},
		{"已发送", orderapp.ReviewGiftOutcome{}, orderapp.ErrReviewGiftAlreadySent, http.StatusConflict, "不会重复发送"},
		{"等待重试", orderapp.ReviewGiftOutcome{}, orderapp.ErrReviewGiftRetryPending, http.StatusConflict, "自动重试"},
		{"不满足条件", orderapp.ReviewGiftOutcome{}, fmt.Errorf("%w：账号已停用", orderapp.ErrReviewGiftNotEligible), http.StatusConflict, "账号已停用"},
		{"无规则", orderapp.ReviewGiftOutcome{}, orderapp.ErrReviewGiftNoRule, http.StatusUnprocessableEntity, "规则"},
		{"未知错误", orderapp.ReviewGiftOutcome{}, errors.New("db down"), http.StatusInternalServerError, "补发评价赠品失败"},
	}
	// tc 是当前用例。
	for _, tc := range cases {
		// outcome、returned 固定当前用例返回值，避免闭包捕获循环变量。
		outcome, returned := tc.outcome, tc.err
		srv.applications.orders = orderAdapterPortFake{reviewGiftFn: func(_ context.Context, userID int64, orderID string) (orderapp.ReviewGiftOutcome, error) {
			if userID == 0 || orderID != "gift-1" {
				t.Fatalf("请求映射错误: user=%d order=%q", userID, orderID)
			}
			return outcome, returned
		}}
		// recorder 是当前用例响应。
		recorder := postReviewGift(t, handler, session, "gift-1")
		if recorder.Code != tc.want || !strings.Contains(recorder.Body.String(), tc.wantBody) {
			t.Fatalf("%s: status=%d want=%d body=%s", tc.name, recorder.Code, tc.want, recorder.Body.String())
		}
		if tc.want == http.StatusInternalServerError && strings.Contains(recorder.Body.String(), "db down") {
			t.Fatalf("500 不应泄漏内部错误: %s", recorder.Body.String())
		}
	}
}
