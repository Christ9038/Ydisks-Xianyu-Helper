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
	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/db"
)

// handoffContractPort 在完整 Router 中提供不含平台能力的接管用例，授权中间件仍使用真实实现。
type handoffContractPort struct {
	// contractChatPort 保留其他聊天接口的默认契约。
	contractChatPort
	// failure 是应用层明确返回的错误，用于验证真实 handler 状态映射。
	failure error
}

// TestConversationHandoffBearerScopes 经真实认证中间件验证只读、只接管和组合令牌，不连接平台或发送消息。
func TestConversationHandoffBearerScopes(t *testing.T) {
	// srv、store、cleanup 是隔离数据库与完整路由，不启动任何真实账号。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	srv.applications.chat = handoffContractPort{}
	// ctx 是签发本地测试凭据的生命周期。
	ctx := context.Background()
	// owner、err 是固定本地账号属主，令牌不得改变请求中的实际用户身份。
	owner, err := store.Users.GetAdmin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// handler 是使用真实 Cookie/Bearer 中间件的 chi 路由。
	handler := srv.Router()
	// scenario 分别验证缺少或具备 chat:read/chat:takeover 的组合。
	for _, scenario := range []struct {
		// name 是隔离凭据记录 ID，scopes 是授予的最小能力。
		name   string
		scopes []string
		// readStatus、writeStatus 是真实中间件必须返回的权限结果。
		readStatus, writeStatus int
	}{{"read", []string{apikey.ScopeChatRead}, 200, 403}, {"takeover", []string{apikey.ScopeChatTakeover}, 403, 200}, {"both", []string{apikey.ScopeChatRead, apikey.ScopeChatTakeover}, 200, 200}} {
		// token 仅用于隔离本地认证，禁止写入失败输出或产品文档。
		token := apikey.TokenPrefix + "handoff-scope-fixture-" + scenario.name
		// record 只持久化令牌摘要，不使用真实秘密或网络目标。
		record := db.APIAccessToken{ID: "handoff-" + scenario.name, UserID: owner.ID, Name: scenario.name, TokenHash: apikey.HashToken(token), Prefix: token[:len(apikey.TokenPrefix)+8], Scopes: scenario.scopes, CreatedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()}
		// createErr 是隔离令牌摘要写入失败。
		if createErr := store.APIAccessTokens.Create(ctx, record); createErr != nil {
			t.Fatal(createErr)
		}
		// operation 是当前令牌应允许或拒绝的只读/明确动作请求。
		for _, operation := range []struct {
			// method、path 是既有公开接口，status 是该 scope 组合的期望结果。
			method, path string
			status       int
		}{{http.MethodGet, "/api/v1/chat/sessions?account_id=acc1", scenario.readStatus}, {http.MethodPut, "/api/v1/chat/sessions/handoff", scenario.writeStatus}} {
			// request 携带只对当前测试服务器有效的 Bearer，不发送任何买家消息。
			request := httptest.NewRequest(operation.method, operation.path, strings.NewReader(`{"account_id":"acc1","chat_id":"same","mode":"human","version":"0"}`))
			request.Header.Set("Authorization", "Bearer "+token)
			// response 捕获真实中间件授权后的状态。
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != operation.status {
				t.Fatalf("scope=%s method=%s status=%d want=%d", scenario.name, operation.method, response.Code, operation.status)
			}
		}
	}
}

// TransferConversation 返回实际 accountID/chatID 与 mode 对应的摘要，不创建发送端口。
func (p handoffContractPort) TransferConversation(_ context.Context, _ int64, accountID, chatID, mode, version string) (chatapp.Session, error) {
	if p.failure != nil {
		return chatapp.Session{}, p.failure
	}
	return chatapp.Session{AccountID: accountID, ChatID: chatID, Handoff: &chatapp.Handoff{Version: version, Paused: mode == "human", Explicit: mode == "human", Scope: "all"}}, nil
}

// TestConversationHandoffHandlerContract 验证真实注册路由、登录鉴权、两个明确操作及统一成功 DTO 符合 OpenAPI。
func TestConversationHandoffHandlerContract(t *testing.T) {
	// srv、store、cleanup 是隔离本地服务器，不启动平台账号。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	srv.applications.chat = handoffContractPort{}
	// handler、cookie 是真实认证路由及测试会话。
	handler := srv.Router()
	// cookie 是该隔离服务器的真实认证会话。
	cookie := loginHelper(t, handler)
	// mode 分别验证转人工与交回 AI，均采用同一公开资源变更。
	for _, mode := range []string{"human", "ai"} {
		// body、request、recorder 是当前明确动作的请求与响应捕获器。
		body := `{"account_id":"example-account","chat_id":"example-chat","mode":"` + mode + `","version":"0"}`
		// request 携带当前明确操作的具名 JSON 参数。
		request := httptest.NewRequest(http.MethodPut, "/api/v1/chat/sessions/handoff", strings.NewReader(body))
		request.AddCookie(cookie)
		// recorder 捕获统一会话摘要响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		assertOpenAPIExpectedStatusResponse(t, httptest.NewRequest(http.MethodPut, "/api/v1/chat/sessions/handoff", strings.NewReader(body)), recorder, http.StatusOK)
		if recorder.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("接管响应不可缓存")
		}
	}
	// unauthenticated、recorder 验证操作不能绕过登录会话或令牌授权。
	unauthenticated := httptest.NewRequest(http.MethodPut, "/api/v1/chat/sessions/handoff", strings.NewReader(`{}`))
	// recorder 捕获未认证请求的拒绝结果。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, unauthenticated)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("未认证状态=%d", recorder.Code)
	}
	// scenario 覆盖全部应用错误分支，不修改真实认证与路由实现。
	for _, scenario := range []struct {
		// failure 是当前应用错误，status 是统一 HTTP 映射。
		failure error
		status  int
	}{{chatapp.ErrInvalidInput, 400}, {chatapp.ErrSessionForbidden, 403}, {chatapp.ErrChatSessionNotFound, 404}, {chatapp.ErrHandoffConflict, 409}, {chatapp.ErrHandoffCapacity, 409}, {chatapp.ErrOffline, 503}, {chatapp.ErrSessionUnavailable, 503}, {errors.New("本地读取故障"), 500}} {
		srv.applications.chat = handoffContractPort{failure: scenario.failure}
		// request、response 分别是带登录态的动作与失败信封捕获器。
		request := httptest.NewRequest(http.MethodPut, "/api/v1/chat/sessions/handoff", strings.NewReader(`{"account_id":"a","chat_id":"same","mode":"ai","version":"0"}`))
		request.AddCookie(cookie)
		// response 捕获当前错误的统一状态与非敏感文案。
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != scenario.status {
			t.Fatalf("失败映射=%d want=%d", response.Code, scenario.status)
		}
	}
	// oversized 是超过 JSON 请求体上限的接管请求，必须在到达应用层前被拒绝。
	oversized := `{"account_id":"a","chat_id":"` + strings.Repeat("x", maxJSONRequestBytes+1) + `","mode":"ai","version":"0"}`
	srv.applications.chat = handoffContractPort{}
	// oversizedRequest、oversizedResponse 携带登录态发送超限请求并捕获响应。
	oversizedRequest := httptest.NewRequest(http.MethodPut, "/api/v1/chat/sessions/handoff", strings.NewReader(oversized))
	oversizedRequest.AddCookie(cookie)
	// oversizedResponse 捕获超限请求的拒绝响应。
	oversizedResponse := httptest.NewRecorder()
	handler.ServeHTTP(oversizedResponse, oversizedRequest)
	if oversizedResponse.Code != http.StatusBadRequest {
		t.Fatalf("超限请求体应返回 400，实际 %d", oversizedResponse.Code)
	}
}
