package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apikeyapp "xianyu-go/internal/application/apikey"
	"xianyu-go/internal/db"
)

// TestAPITokenWriteBudgetAndAudit 验证令牌写预算超限返回 429、只读不受限、审计只记录写请求且按归属返回。
func TestAPITokenWriteBudgetAndAudit(t *testing.T) {
	// srv、store、cleanup 是完整测试服务、隔离数据库与释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是真实路由树。
	handler := srv.Router()
	// owner、err 是令牌归属用户。
	owner, err := store.Users.GetAdmin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// token 是写预算为 2 的虚构令牌。
	token := apikeyapp.TokenPrefix + "budget-fake-material"
	// now 是签发时间。
	now := time.Now().Unix()
	if err = store.APIAccessTokens.Create(context.Background(), db.APIAccessToken{ID: "budget", UserID: owner.ID, Name: "b", TokenHash: apikeyapp.HashToken(token), Prefix: token[:len(apikeyapp.TokenPrefix)+4], Scopes: []string{apikeyapp.ScopeItemsRead}, CreatedAt: now, ExpiresAt: now + 3600, WriteLimitPerHour: 2}); err != nil {
		t.Fatal(err)
	}
	// call 以令牌发起请求。
	call := func(method, path string) *httptest.ResponseRecorder {
		// request 携带 Bearer 令牌。
		request := httptest.NewRequest(method, path, strings.NewReader(`{"secret":"body-must-not-be-audited"}`))
		request.Header.Set("Authorization", "Bearer "+token)
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	// index、want 依次验证两次放行（缺权限 403 同样占预算）后第三次被限流。
	for index, want := range []int{http.StatusForbidden, http.StatusForbidden, http.StatusTooManyRequests} {
		// got 是本次调用的实际结果。
		if got := call(http.MethodDelete, "/api/v1/automation-rules/1?q=1"); got.Code != want {
			t.Fatalf("write %d: %d %s", index, got.Code, got.Body.String())
		}
	}
	// got 是本次调用的实际结果。
	if got := call(http.MethodGet, "/api/v1/items"); got.Code != http.StatusOK {
		t.Fatalf("read must not be limited: %d %s", got.Code, got.Body.String())
	}
	// info 是令牌自身权限信息，任何 scope 都可读取。
	info := call(http.MethodGet, "/api/v1/token-info")
	if info.Code != http.StatusOK || !strings.Contains(info.Body.String(), `"write_limit_per_hour":2`) || strings.Contains(info.Body.String(), token) {
		t.Fatalf("token-info: %d %s", info.Code, info.Body.String())
	}
	// session 是管理员浏览器会话。
	session := externalAPILogin(t, handler)
	// browser 以浏览器会话请求。
	browser := func(path string) *httptest.ResponseRecorder {
		// request 携带会话 Cookie。
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.AddCookie(session)
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	// audit 是审计列表响应。
	audit := browser("/api/v1/access-tokens/budget/audit")
	// body 是审计响应文本。
	body := audit.Body.String()
	if audit.Code != http.StatusOK || strings.Count(body, `"method":"DELETE"`) != 3 || !strings.Contains(body, `"status":429`) ||
		strings.Contains(body, "body-must-not-be-audited") || strings.Contains(body, "q=1") || strings.Contains(body, "/api/v1/items") {
		t.Fatalf("audit: %d %s", audit.Code, body)
	}
	// records、listErr 验证其他用户查不到该令牌记录。
	records, listErr := store.APIAccessTokens.ListWriteAudit(context.Background(), owner.ID+1, "budget", 10)
	if listErr != nil || len(records) != 0 {
		t.Fatalf("cross-user: %v %v", records, listErr)
	}
	// got 是本次调用的实际结果。
	if got := browser("/api/v1/token-info"); got.Code != http.StatusBadRequest {
		t.Fatalf("session token-info: %d", got.Code)
	}
	// 审计表不可写时写请求失败关闭。
	if _, err = store.DB.Exec(`DROP TABLE api_access_token_audit`); err != nil {
		t.Fatal(err)
	}
	// got 是本次调用的实际结果。
	if got := call(http.MethodDelete, "/api/v1/automation-rules/1"); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("fail closed: %d %s", got.Code, got.Body.String())
	}
}
