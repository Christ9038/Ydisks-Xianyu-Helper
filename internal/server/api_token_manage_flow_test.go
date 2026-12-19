package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xianyu-go/internal/application/apikey"
)

// TestBearerTokenManageScopes 验证新增的账号、商品、聊天、统计、通知与卡密权限经完整路由可用，
// 且凭据、导出、发货等接口即使授予全部权限仍被拒绝。
func TestBearerTokenManageScopes(t *testing.T) {
	// srv、store、cleanup 是被测 HTTP 服务、测试数据库和释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler、session 是完整路由树和管理员浏览器会话。
	handler := srv.Router()
	// session 用于签发令牌。
	session := loginHelper(t, handler)
	// statement 是预置账号与商品的写库语句。
	for _, statement := range []string{
		`INSERT OR IGNORE INTO cookies (id,value,user_id) VALUES ('acc1','cookie-value',1)`,
		`INSERT INTO item_info (cookie_id,item_id,item_title) VALUES ('acc1','item1','测试商品')`,
	} {
		// err 是预置数据错误。
		if _, err := store.DB.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	// issue 签发带指定权限和写预算的令牌并返回明文。
	issue := func(scopes []string, writeLimit int) string {
		t.Helper()
		// body、marshalErr 是签发请求体与编码错误。
		body, marshalErr := json.Marshal(map[string]any{"name": "manage", "scopes": scopes, "expires_in_days": 1, "write_limit_per_hour": writeLimit})
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		// issued 是签发响应。
		issued := libraryRequest(t, handler, session, http.MethodPost, "/api/v1/access-tokens", "application/json", body)
		// token 保存一次性令牌明文。
		var token apiAccessTokenCreatedResponse
		// err 是签发响应解析错误。
		if err := json.Unmarshal(issued.Body.Bytes(), &token); err != nil || !strings.HasPrefix(token.Token, apikey.TokenPrefix) {
			t.Fatalf("issue token status=%d body=%s", issued.Code, issued.Body.String())
		}
		return token.Token
	}
	// call 以令牌身份执行一次请求；2xx 响应同时校验 OpenAPI 契约。
	call := func(token, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		// request 是当前令牌请求。
		request := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		request.Header.Set("Authorization", "Bearer "+token)
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code >= http.StatusOK && recorder.Code < http.StatusMultipleChoices {
			assertOpenAPIRecordedSuccessResponse(t, request, recorder)
		}
		return recorder
	}
	// full 是授予全部可签发权限的令牌。
	full := issue(apikey.SupportedScopes(), 100)
	// expect 断言请求返回指定状态。
	expect := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		// recorder 是当前响应。
		recorder := call(full, method, path, body)
		if recorder.Code != status {
			t.Fatalf("%s %s status=%d want=%d body=%s", method, path, recorder.Code, status, recorder.Body.String())
		}
		return recorder
	}

	expect(http.MethodPut, "/api/v1/accounts/acc1/auto-confirm", `{"auto_confirm":false,"auto_consign":false}`, http.StatusOK)
	// switches 是回读的账号开关。
	if switches := expect(http.MethodGet, "/api/v1/accounts/acc1/auto-confirm", "", http.StatusOK); !strings.Contains(switches.Body.String(), `"auto_confirm":false`) {
		t.Fatalf("switches not saved: %s", switches.Body.String())
	}
	expect(http.MethodPut, "/api/v1/accounts/acc1/pause-duration", `{"pause_duration":5}`, http.StatusOK)
	expect(http.MethodGet, "/api/v1/accounts/acc1/pause-duration", "", http.StatusOK)
	expect(http.MethodPut, "/api/v1/accounts/acc1/remark", `{"remark":"备注"}`, http.StatusOK)
	expect(http.MethodPut, "/api/v1/accounts/acc1/status", `{"enabled":false}`, http.StatusOK)

	// omitted 列出漏传或写错字段名的开关请求，令牌调用必须拒绝而不是按零值保存。
	for _, omitted := range [][2]string{
		{"/api/v1/accounts/acc1/auto-confirm", `{"auto_consign":true}`},
		{"/api/v1/accounts/acc1/status", `{}`},
		{"/api/v1/accounts/acc1/remark", `{"remark":null}`},
		{"/api/v1/accounts/acc1/pause-duration", `{}`},
		{"/api/v1/items/acc1/item1/multi-spec", `{"enabled":true}`},
		{"/api/v1/items/acc1/item1/multi-quantity-delivery", `{}`},
		{"/api/v1/chat/buyer-notes/buyer1", `{"account_id":"acc1"}`},
	} {
		expect(http.MethodPut, omitted[0], omitted[1], http.StatusBadRequest)
	}
	expect(http.MethodPut, "/api/v1/accounts/acc1/remark", `{`, http.StatusBadRequest)

	expect(http.MethodPut, "/api/v1/items/acc1/item1/multi-spec", `{"is_multi_spec":true}`, http.StatusOK)
	expect(http.MethodPut, "/api/v1/items/acc1/item1/multi-quantity-delivery", `{"multi_quantity_delivery":true}`, http.StatusOK)

	expect(http.MethodPut, "/api/v1/chat/buyer-notes/buyer1", `{"account_id":"acc1","content":"老客户"}`, http.StatusOK)
	// created 是新建的快捷回复响应。
	created := expect(http.MethodPost, "/api/v1/chat/quick-replies", `{"account_id":"acc1","content":"您好"}`, http.StatusCreated)
	// quickReply 保存快捷回复标识。
	var quickReply chatQuickReplyResponse
	// err 是快捷回复响应解析错误。
	if err := json.Unmarshal(created.Body.Bytes(), &quickReply); err != nil || quickReply.ID == 0 {
		t.Fatalf("quick reply body=%s", created.Body.String())
	}
	expect(http.MethodDelete, "/api/v1/chat/quick-replies/"+itoa(quickReply.ID)+"?account_id=acc1", "", http.StatusOK)

	// cardRecorder 是创建库存卡密组的响应。
	cardRecorder := expect(http.MethodPost, "/api/v1/cards", `{"name":"库存","type":"data","data_content":"A","enabled":true}`, http.StatusOK)
	// card 保存卡密组主键。
	var card mutationIDResponse
	// err 是卡密组响应解析错误。
	if err := json.Unmarshal(cardRecorder.Body.Bytes(), &card); err != nil || card.ID == 0 {
		t.Fatalf("create card body=%s", cardRecorder.Body.String())
	}
	expect(http.MethodPost, "/api/v1/cards/"+itoa(card.ID)+"/append-data", `{"content":"B\nC"}`, http.StatusOK)
	// sales 是售出记录响应，含卡密明文因此禁止缓存。
	if sales := expect(http.MethodGet, "/api/v1/cards/"+itoa(card.ID)+"/sale-records", "", http.StatusOK); !strings.Contains(sales.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("sale records cache-control=%q", sales.Header().Get("Cache-Control"))
	}
	expect(http.MethodGet, "/api/v1/orders/missing/delivered-cards", "", http.StatusNotFound)

	// path 是统计与通知只读接口。
	for _, path := range []string{"/api/v1/analytics/dashboard", "/api/v1/analytics/sales", "/api/v1/analytics/orders", "/api/v1/analytics/orders/valid", "/api/v1/notifications/messages"} {
		expect(http.MethodGet, path, "", http.StatusOK)
	}

	// denied 列出即使授予全部权限也必须拒绝的请求。
	for _, denied := range [][2]string{
		{http.MethodPut, "/api/v1/accounts/acc1/settings"},
		{http.MethodPut, "/api/v1/accounts/acc1/long-login"},
		{http.MethodPut, "/api/v1/accounts/acc1/login-info"},
		{http.MethodGet, "/api/v1/cards/" + itoa(card.ID) + "/export?scope=unsold"},
		{http.MethodPost, "/api/v1/orders/manual-ship"},
		{http.MethodGet, "/api/v1/notifications/channels"},
		{http.MethodDelete, "/api/v1/chat/sessions"},
	} {
		expect(denied[0], denied[1], `{}`, http.StatusForbidden)
	}

	// readOnly 只持有统计权限，其他新接口一律 403。
	readOnly := issue([]string{apikey.ScopeAnalyticsRead}, 1)
	// recorder 是无权限请求的响应。
	if recorder := call(readOnly, http.MethodPut, "/api/v1/accounts/acc1/remark", `{"remark":"x"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("missing scope status=%d", recorder.Code)
	}
	// limited 的写预算为一次，第二次写请求应被限流。
	limited := issue([]string{apikey.ScopeAccountsManage}, 1)
	// index、status 是写请求序号与期望状态。
	for index, status := range []int{http.StatusOK, http.StatusTooManyRequests} {
		// recorder 是当前写请求响应。
		if recorder := call(limited, http.MethodPut, "/api/v1/accounts/acc1/remark", `{"remark":"x"}`); recorder.Code != status {
			t.Fatalf("write %d status=%d want=%d", index, recorder.Code, status)
		}
	}
}
