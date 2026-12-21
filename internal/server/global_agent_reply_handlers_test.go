package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xianyu-go/internal/auth"
	"xianyu-go/internal/db"
)

// TestGlobalAgentHTTPContract 验证管理员/普通用户只读写自身同一配置，真实登录、契约、无密钥响应及旧系统设置隔离。
func TestGlobalAgentHTTPContract(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "global-agent-fixture-key")
	// srv、store、cleanup 是完整隔离服务、真实 SQLite 仓储和清理函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 包含真实认证、角色权限、应用服务和配置仓储。
	handler := srv.Router()
	// admin 是管理员真实登录会话，普通用户不继承该用户的个人记录。
	admin := loginHelper(t, handler)
	// err 是普通用户创建结果；不创建任何真实平台账号。
	if _, err := store.Users.Create(t.Context(), "global-user", "global@example.test", "fixture-pw"); err != nil {
		t.Fatal(err)
	}
	// ordinary 是普通用户真实登录会话。
	ordinary := loginAsHelper(t, handler, "global-user", "fixture-pw")
	// initial 是普通用户未配置时的摘要，必须默认关闭且不含用户或账号身份。
	initial := greetingRequest(t, handler, ordinary, http.MethodGet, "/api/v1/global-agent-reply", "")
	if initial.Code != 200 || !strings.Contains(initial.Body.String(), `"enabled":false`) || !strings.Contains(initial.Body.String(), `"cookie_id":""`) {
		t.Fatal("个人默认值不正确")
	}
	// agent 只处理 ping，验证保存的令牌由普通用户自己的记录读取，而不是管理员记录。
	agent := httptest.NewServer(http.HandlerFunc( /* w、r 仅处理本地协议 ping，不提供买家发送能力。 */ func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-private-token" {
			w.WriteHeader(401)
			return
		}
		_, _ = w.Write([]byte(`{"handled":false,"working":false,"replies":[]}`))
	}))
	defer agent.Close()
	// saved 即使正文伪造 user_id，也只能保存当前登录用户；可选未知字段不影响现有通用契约。
	saved := greetingRequest(t, handler, ordinary, http.MethodPut, "/api/v1/global-agent-reply", `{"user_id":1,"enabled":true,"endpoint_url":"`+agent.URL+`","token":{"action":"replace","value":"fixture-private-token"}}`)
	if saved.Code != 200 || strings.Contains(saved.Body.String(), "fixture-private-token") || !strings.Contains(saved.Body.String(), `"token_configured":true`) {
		t.Fatal("个人保存失败或泄漏密钥")
	}
	// again 模拟从另一个页面入口重新读取同一 API，不应出现第二份个人配置。
	again := greetingRequest(t, handler, ordinary, http.MethodGet, "/api/v1/global-agent-reply", "")
	if again.Body.String() != saved.Body.String() || !strings.Contains(again.Header().Get("Cache-Control"), "no-store") {
		t.Fatal("两入口未读取同一无缓存记录")
	}
	// adminOwn 是管理员自己的记录，不能隐式跨用户管理普通用户。
	adminOwn := greetingRequest(t, handler, admin, http.MethodGet, "/api/v1/global-agent-reply", "")
	if !strings.Contains(adminOwn.Body.String(), `"enabled":false`) || strings.Contains(adminOwn.Body.String(), agent.URL) {
		t.Fatal("管理员个人入口错误跨用户读取")
	}
	// tested 使用同用户的已保存令牌，不返回 Agent 正文或凭据。
	tested := greetingRequest(t, handler, ordinary, http.MethodPost, "/api/v1/global-agent-reply/test", `{"endpoint_url":"`+agent.URL+`"}`)
	if tested.Code != 200 || !strings.Contains(tested.Body.String(), `"status":"ok"`) || strings.Contains(tested.Body.String(), "fixture-private-token") {
		t.Fatal("个人连接测试失败或泄密")
	}
	// rejected 验证换来源时不能把已经保存的令牌转发到其他服务。
	rejected := greetingRequest(t, handler, ordinary, http.MethodPost, "/api/v1/global-agent-reply/test", `{"endpoint_url":"https://other.example.test"}`)
	if rejected.Code != http.StatusBadRequest {
		t.Fatal("换来源没有要求重新输入密钥")
	}
	// system 是原有管理员系统设置接口，普通用户仍不能读取。
	system := greetingRequest(t, handler, ordinary, http.MethodGet, "/api/v1/settings/system", "")
	if system.Code != http.StatusForbidden {
		t.Fatalf("普通用户系统设置权限发生变化: %d", system.Code)
	}
	// malformed 在个人配置入口仍按统一错误信封拒绝错误 JSON。
	malformed := greetingRequest(t, handler, ordinary, http.MethodPut, "/api/v1/global-agent-reply", "{")
	if malformed.Code != 400 {
		t.Fatal("无效配置 JSON 未拒绝")
	}
	// invalidTest 是错误测试正文，不能进入外部协议客户端。
	invalidTest := greetingRequest(t, handler, ordinary, http.MethodPost, "/api/v1/global-agent-reply/test", "{")
	if invalidTest.Code != 400 {
		t.Fatal("无效测试 JSON 未拒绝")
	}
	// anonymous、anonymousRequest 验证未登录请求不能使用个人配置能力。
	anonymous := httptest.NewRecorder()
	// anonymousRequest 不携带登录会话。
	anonymousRequest := httptest.NewRequest(http.MethodGet, "/api/v1/global-agent-reply", nil)
	handler.ServeHTTP(anonymous, anonymousRequest)
	if anonymous.Code != 401 {
		t.Fatal("未登录可读取个人配置")
	}
	// created 通过真实管理端签发访问令牌，验证新接口不因为登录能力复用而开放给 Bearer。
	created := greetingRequest(t, handler, ordinary, http.MethodPost, "/api/v1/access-tokens", `{"name":"fixture","scopes":["accounts:manage"],"expires_in_days":1}`)
	// token 只在测试请求内存中使用，断言失败不输出它。
	var token apiAccessTokenCreatedResponse
	// err 是令牌创建响应的格式检查结果。
	if err := json.Unmarshal(created.Body.Bytes(), &token); err != nil || created.Code != 201 {
		t.Fatal("测试令牌未创建")
	}
	// request、denied 是使用访问令牌读取个人配置的请求和响应。
	request := httptest.NewRequest(http.MethodGet, "/api/v1/global-agent-reply", nil)
	request.Header.Set("Authorization", "Bearer "+token.Token)
	// denied 捕获令牌请求，不输出敏感请求头。
	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, request)
	if denied.Code != 403 {
		t.Fatal("访问令牌可以借用个人配置")
	}
	// call 是同一会话限定能力的三个真实处理器；直接调用验证不依赖路由的身份拒绝与存储失败收口。
	for _, call := range []func(http.ResponseWriter, *http.Request){srv.getGlobalAgentReply, srv.setGlobalAgentReply, srv.testGlobalAgentReply} {
		// noSession 是绕过中间件的匿名调用，处理器自身也必须拒绝。
		noSession := httptest.NewRecorder()
		call(noSession, httptest.NewRequest(http.MethodGet, "/", nil))
		if noSession.Code != 401 {
			t.Fatal("处理器直接调用缺少登录限制")
		}
		// bearerContext 是已认证令牌上下文，不能因存在合成 Session 而借用个人令牌。
		bearerContext := auth.WithAPIKey(auth.WithSession(t.Context(), &db.Session{UserID: 1}), auth.APIKeyIdentity{ID: "fixture-token"})
		// directDenied 捕获处理器自己的访问令牌限制。
		directDenied := httptest.NewRecorder()
		call(directDenied, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(bearerContext))
		if directDenied.Code != 403 {
			t.Fatal("处理器允许访问令牌上下文")
		}
	}
	_ = store.DB.Close()
	// call、method 逐个验证数据库失败不会变成默认成功或泄漏配置。
	for method, call := range map[string]func(http.ResponseWriter, *http.Request){http.MethodGet: srv.getGlobalAgentReply, http.MethodPut: srv.setGlobalAgentReply, http.MethodPost: srv.testGlobalAgentReply} {
		// failedRequest 只有固定用户会话和无敏感值的有效草稿，不经过需要数据库的登录中间件。
		failedRequest := httptest.NewRequest(method, "/", strings.NewReader(`{"endpoint_url":"https://fixture.example"}`)).WithContext(auth.WithSession(t.Context(), &db.Session{UserID: 1}))
		// failed 记录统一内部故障响应，不输出底层配置或密钥。
		failed := httptest.NewRecorder()
		call(failed, failedRequest)
		if failed.Code != 500 || strings.Contains(failed.Body.String(), "fixture-private-token") {
			t.Fatal("个人存储故障未正确隔离")
		}
	}
}
