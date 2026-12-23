package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"xianyu-go/internal/application/apikey"
	"xianyu-go/internal/db"
)

// TestChatOrdersRejectsAPIKey 验证会话订单接口含收货信息，只允许浏览器会话访问；即使令牌拥有订单和聊天读取权限也必须拒绝。
func TestChatOrdersRejectsAPIKey(t *testing.T) {
	// srv、store、cleanup 是隔离数据库和完整 HTTP 服务。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是测试数据库操作共用的上下文。
	ctx := context.Background()
	// owner 是令牌所属用户。
	owner, err := store.Users.GetAdmin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// err 表示准备账号失败；重复插入时保留既有夹具。
	if _, err := store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO cookies (id,value,user_id) VALUES ('acc1','cookie-value',?)`, owner.ID); err != nil {
		t.Fatal(err)
	}
	// token 是拥有订单与聊天读取权限的测试 Bearer 凭证。
	token := apikey.TokenPrefix + "chat-orders-api-key-test-token"
	// now 是令牌签发时间。
	now := time.Now().Unix()
	// record 是令牌记录。
	record := db.APIAccessToken{ID: "chat-orders-api-key", UserID: owner.ID, Name: "chat orders API test", TokenHash: apikey.HashToken(token), Prefix: token[:len(apikey.TokenPrefix)+8],
		Scopes: []string{apikey.ScopeOrdersRead, apikey.ScopeChatRead, apikey.ScopeChatManage}, CreatedAt: now, ExpiresAt: now + 3600}
	// err 是写入令牌摘要的错误。
	if err := store.APIAccessTokens.Create(ctx, record); err != nil {
		t.Fatal(err)
	}
	// request 是带 Bearer 凭证的会话订单请求。
	request := httptest.NewRequest(http.MethodGet, "/api/v1/chat/orders?account_id=acc1&buyer_id=buyer-1", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	// recorder 捕获响应。
	recorder := httptest.NewRecorder()
	srv.Router().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden && recorder.Code != http.StatusUnauthorized {
		t.Fatalf("API 令牌不得读取会话订单: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
