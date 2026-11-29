package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/application/apikey"
	"xianyu-go/internal/db"
)

// TestServeAPIKeyRequestAuditsBudgetsAndFailsClosed 验证只读放行、写请求审计与预算、长路径截断、
// 审计不可写时拒绝执行。
func TestServeAPIKeyRequestAuditsBudgetsAndFailsClosed(t *testing.T) {
	// service、cleanup 是带管理员账号的认证服务。
	service, cleanup := newAuth(t)
	defer cleanup()
	// principal 是每小时只允许一次写请求的令牌身份。
	principal := db.APIAccessPrincipal{ID: "budget", UserID: 1, Prefix: apikey.TokenPrefix + "abcd", WriteLimitPerHour: 1}
	// executed 记录业务处理次数。
	executed := 0
	// next 是不显式写状态码的业务处理器。
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { executed++ })
	// call 发起一次请求并返回响应记录。
	call := func(method, path string) *httptest.ResponseRecorder {
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		service.serveAPIKeyRequest(recorder, httptest.NewRequest(method, path, nil), next, principal)
		return recorder
	}
	// long 是超过审计列宽的路径。
	long := "/api/v1/" + strings.Repeat("a", maxAuditPathBytes)
	// read、first、second 依次是只读、预算内写和超预算写请求。
	read, first, second := call(http.MethodGet, "/api/v1/items"), call(http.MethodPost, long), call(http.MethodPost, "/api/v1/items")
	if read.Code != http.StatusOK || first.Code != http.StatusOK || second.Code != http.StatusTooManyRequests || second.Header().Get("Retry-After") == "" || executed != 2 {
		t.Fatalf("codes=%d,%d,%d executed=%d", read.Code, first.Code, second.Code, executed)
	}
	// records、err 是审计结果。
	records, err := service.Store.APIAccessTokens.ListWriteAudit(context.Background(), 1, "budget", 10)
	if err != nil || len(records) != 2 || records[0].Status != 429 || records[1].Status != 200 || len(records[1].Path) != maxAuditPathBytes || records[1].CreatedAt > time.Now().Unix() {
		t.Fatalf("records=%+v err=%v", records, err)
	}
	// err 是删除审计表的错误，用于模拟审计不可写。
	if _, err := service.Store.APIAccessTokens.DB.ExecContext(context.Background(), "DROP TABLE api_access_token_audit"); err != nil {
		t.Fatal(err)
	}
	// refused 是审计不可写时的写请求。
	if refused := call(http.MethodDelete, "/api/v1/items"); refused.Code != http.StatusServiceUnavailable || executed != 2 {
		t.Fatalf("code=%d executed=%d", refused.Code, executed)
	}
}
