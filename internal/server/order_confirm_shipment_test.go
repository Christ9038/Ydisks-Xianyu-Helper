package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/application/apikey"
	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/db"
)

// TestOrderConfirmShipmentEndToEnd 用完整路由验证 orders:ship 的授权边界、归属校验与各错误码映射；全程不请求平台。
func TestOrderConfirmShipmentEndToEnd(t *testing.T) {
	// srv、store、cleanup 分别是测试服务、数据库存储和资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是夹具写入上下文；handler 是完整路由树。
	ctx := context.Background()
	// handler 是包含真实认证中间件的路由树。
	handler := srv.Router()
	// owner、ownerErr 是令牌属主及读取错误。
	owner, ownerErr := store.Users.GetAdmin(ctx)
	if ownerErr != nil {
		t.Fatal(ownerErr)
	}
	// now 是令牌签发时间。
	now := time.Now().Unix()
	// issue 写入一条只含指定权限的模拟令牌并返回明文。
	issue := func(name, scope string) string {
		// token 是仅用于本测试的模拟凭证。
		token := apikey.TokenPrefix + name + "-test-token-material"
		// err 是令牌写入错误。
		if err := store.APIAccessTokens.Create(ctx, db.APIAccessToken{ID: name, UserID: owner.ID, Name: name, TokenHash: apikey.HashToken(token), Prefix: token[:len(apikey.TokenPrefix)+8], Scopes: []string{scope}, CreatedAt: now, ExpiresAt: now + 3600}); err != nil {
			t.Fatal(err)
		}
		return token
	}
	// ship、read 分别是具备与缺少确认发货权限的令牌。
	ship, read := issue("shipper-key", apikey.ScopeOrdersShip), issue("reader-key", apikey.ScopeOrdersRead)
	// call 以指定令牌发起请求，空令牌表示未登录。
	call := func(token, method, path string) *httptest.ResponseRecorder {
		// request 是无请求体的版本化请求。
		request := httptest.NewRequest(method, path, nil)
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		// recorder 捕获完整响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if strings.HasSuffix(path, "/confirm-shipment") {
			if recorder.Code == http.StatusAccepted {
				assertOpenAPIExpectedStatusResponse(t, request, recorder, http.StatusAccepted)
			} else if recorder.Code != http.StatusUnauthorized {
				assertOpenAPIResponse(t, request, recorder)
			}
		}
		return recorder
	}
	// path 是目标订单的确认发货路径。
	const path = "/api/v1/orders/ship-1/confirm-shipment"
	// createErr 是创建其他用户的错误。
	if _, createErr := store.Users.Create(ctx, "ship-other", "ship-other@example.com", "pw"); createErr != nil {
		t.Fatal(createErr)
	}
	// cookieErr 是写入其他用户账号的错误，Cookie 为虚构值。
	if _, cookieErr := store.DB.ExecContext(ctx, `INSERT INTO cookies (id,value,user_id) SELECT 'acc-other','unb=other',id FROM users WHERE username='ship-other'`); cookieErr != nil {
		t.Fatal(cookieErr)
	}
	// _、err 写入属于管理员账号的订单，以及归属其他用户账号的订单。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,buyer_id,order_status,cookie_id,chat_id) VALUES ('ship-1','item1','b1','pending_ship','acc1','chat1'),('foreign-1','item1','b1','pending_ship','acc-other','chat1')`); err != nil {
		t.Fatal(err)
	}
	// access 列出授权与归属边界。
	access := []struct {
		// token、method、path 是请求；want 是期望状态码。
		token, method, path string
		want                int
	}{
		{"", http.MethodPost, path, http.StatusUnauthorized},
		{read, http.MethodPost, path, http.StatusForbidden},
		{ship, http.MethodPost, "/api/v1/orders/no-such/confirm-shipment", http.StatusNotFound},
		{ship, http.MethodPost, "/api/v1/orders/foreign-1/confirm-shipment", http.StatusNotFound},
		{ship, http.MethodPost, "/api/v1/orders/manual-ship", http.StatusForbidden},
		{ship, http.MethodDelete, "/api/v1/orders/ship-1", http.StatusForbidden},
		{ship, http.MethodGet, "/api/v1/orders/ship-1", http.StatusForbidden},
		// 测试服务未装配自动化中心，通过归属校验后返回 500 且不泄漏细节。
		{ship, http.MethodPost, path, http.StatusInternalServerError},
	}
	// tc 是当前授权用例。
	for _, tc := range access {
		// got 是实际响应。
		if got := call(tc.token, tc.method, tc.path); got.Code != tc.want {
			t.Fatalf("%s %s: status=%d want=%d body=%s", tc.method, tc.path, got.Code, tc.want, got.Body.String())
		}
	}
	// cases 覆盖应用层结果到 HTTP 状态与错误码的映射。
	cases := []struct {
		// err 是订单 Port 返回值；want、body 是期望状态码与响应片段。
		err  error
		want int
		body string
	}{
		{nil, http.StatusAccepted, `"status":"queued"`},
		{orderapp.ErrForbidden, http.StatusNotFound, "订单不存在"},
		{&orderapp.ConfirmShipmentRejection{Code: orderapp.ConfirmShipmentCodeConsignDisabled, Reason: "未开启自动确认发货"}, http.StatusConflict, orderapp.ConfirmShipmentCodeConsignDisabled},
		{errors.New("db down"), http.StatusInternalServerError, "登记确认发货失败"},
	}
	// tc 是当前映射用例。
	for _, tc := range cases {
		// returned 固定当前用例返回值。
		returned := tc.err
		srv.applications.orders = orderAdapterPortFake{confirmShipmentFn: func(_ context.Context, userID int64, orderID string) error {
			if userID != owner.ID || orderID != "ship-1" {
				t.Fatalf("请求映射错误: user=%d order=%q", userID, orderID)
			}
			return returned
		}}
		// got 是实际响应。
		got := call(ship, http.MethodPost, path)
		if got.Code != tc.want || !strings.Contains(got.Body.String(), tc.body) || strings.Contains(got.Body.String(), "db down") {
			t.Fatalf("err=%v status=%d body=%s", tc.err, got.Code, got.Body.String())
		}
	}
}
