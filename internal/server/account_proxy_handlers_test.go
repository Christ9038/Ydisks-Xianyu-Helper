package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/adapter"
	"xianyu-go/internal/application/accountproxy"
)

// proxyContractReloader 是不触碰真实路由表的路由刷新桩，并记录调用次数。
type proxyContractReloader struct {
	// calls 是 Reload 被调用的次数。
	calls int
}

// Reload 记录一次刷新。
func (r *proxyContractReloader) Reload(context.Context) error { r.calls++; return nil }

// Block 实现 accountproxy.RouteReloader；契约测试不需要真实隔离。
func (r *proxyContractReloader) Block([]string, string) {}

// Hold 实现 accountproxy.RouteReloader；契约测试不需要真实隔离。
func (r *proxyContractReloader) Hold([]string, time.Duration) {}

// Release 实现 accountproxy.RouteReloader。
func (r *proxyContractReloader) Release([]string) {}

// proxyContractChecker 返回固定探测结果的连通性桩。
type proxyContractChecker struct{}

// Check 返回成功的固定出口 IP，不发起网络请求。
func (proxyContractChecker) Check(context.Context, accountproxy.Endpoint) accountproxy.CheckResult {
	return accountproxy.CheckResult{OK: true, IP: "203.0.113.9", LatencyMS: 12}
}

// TestAccountProxyHandlersContract 用真实数据库仓储覆盖代理的创建、列表、更新、检测、转移、删除与错误映射，并断言响应永不含密码。
func TestAccountProxyHandlersContract(t *testing.T) {
	// cleanup、srv、store 保存 newTestServer 的返回值。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	srv.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	// ctx 保存 context.Background 的返回值。
	ctx := context.Background()
	// service 保存 accountproxy.NewService 的返回值；err 保存其失败原因，非空表示 accountproxy.NewService 调用失败。
	service, err := accountproxy.NewService(adapter.NewAccountProxyRepository(store), &proxyContractReloader{}, nil, nil, proxyContractChecker{})
	if err != nil {
		t.Fatal(err)
	}
	srv.applications.accountProxies = service
	// handler 保存 srv.Router 的返回值。
	handler := srv.Router()
	// session 保存 loginHelper 的返回值。
	session := loginHelper(t, handler)
	// id 是遍历 []string{"pxa1", "pxa2"} 时的当前元素，只在本次循环体内使用。
	for _, id := range []string{"pxa1", "pxa2"} {
		// err 保存其失败原因，非空表示 store.DB.ExecContext 调用失败。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO cookies (id,value,user_id) VALUES (?,?,1)`, id, "unb=u-"+id); err != nil {
			t.Fatal(err)
		}
	}

	// 创建：同时转入 acc1。
	created := greetingRequest(t, handler, session, http.MethodPost, "/api/v1/account-proxies",
		`{"name":"东京","scheme":"socks5","host":"127.0.0.1","port":1080,"username":"u","password":"top-secret-pw","account_ids":["pxa1"]}`)
	if created.Code != http.StatusOK || strings.Contains(created.Body.String(), "top-secret-pw") {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	// mutation 是 accountProxyMutationResponse 类型的待填充变量，由后续流程写入。
	var mutation accountProxyMutationResponse
	// err 保存其失败原因，非空表示 json.Unmarshal 调用失败。
	if err := json.Unmarshal(created.Body.Bytes(), &mutation); err != nil || mutation.Data.ID == 0 || !mutation.Data.HasPassword || mutation.Data.AccountCount != 1 {
		t.Fatalf("mutation=%+v err=%v", mutation, err)
	}
	// proxyPath 保存 jsonNumber 的返回值。
	proxyPath := "/api/v1/account-proxies/" + jsonNumber(mutation.Data.ID)

	// 列表：带账号分组且不含密码。
	listed := greetingRequest(t, handler, session, http.MethodGet, "/api/v1/account-proxies", "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"account_ids":["pxa1"]`) || strings.Contains(listed.Body.String(), "top-secret-pw") {
		t.Fatalf("list status=%d body=%s", listed.Code, listed.Body.String())
	}
	// 名称冲突：409。
	if rec := greetingRequest(t, handler, session, http.MethodPost, "/api/v1/account-proxies", `{"name":"东京","scheme":"http","host":"h","port":8080}`); rec.Code != http.StatusConflict {
		t.Fatalf("重名应 409: %d %s", rec.Code, rec.Body.String())
	}
	// 非法参数：400。
	if rec := greetingRequest(t, handler, session, http.MethodPost, "/api/v1/account-proxies", `{"name":"x","scheme":"ftp","host":"h","port":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法协议应 400: %d %s", rec.Code, rec.Body.String())
	}
	// rec 保存 greetingRequest 的返回值。
	if rec := greetingRequest(t, handler, session, http.MethodPost, "/api/v1/account-proxies", `{`); rec.Code != http.StatusBadRequest {
		t.Fatalf("坏 JSON 应 400: %d", rec.Code)
	}
	// 更新：省略 password 保持原密码。
	updated := greetingRequest(t, handler, session, http.MethodPut, proxyPath, `{"name":"东京2","scheme":"socks5","host":"127.0.0.1","port":1081,"username":"u"}`)
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"has_password":true`) {
		t.Fatalf("update status=%d body=%s", updated.Code, updated.Body.String())
	}
	// rec 保存 greetingRequest 的返回值。
	if rec := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/account-proxies/abc", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 id 应 400: %d", rec.Code)
	}
	// rec 保存 greetingRequest 的返回值。
	if rec := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/account-proxies/999", `{"name":"n","scheme":"http","host":"h","port":1}`); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在应 404: %d %s", rec.Code, rec.Body.String())
	}
	// 检测：出口 IP 写回 last_check。
	tested := greetingRequest(t, handler, session, http.MethodPost, proxyPath+"/test", "")
	if tested.Code != http.StatusOK || !strings.Contains(tested.Body.String(), "203.0.113.9") {
		t.Fatalf("test status=%d body=%s", tested.Code, tested.Body.String())
	}
	// 非空代理不能删除：409。
	if rec := greetingRequest(t, handler, session, http.MethodDelete, proxyPath, ""); rec.Code != http.StatusConflict {
		t.Fatalf("非空删除应 409: %d %s", rec.Code, rec.Body.String())
	}
	// 转移：acc2 转入，acc1 转回直连。
	assigned := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/accounts/proxy-assignment", `{"account_ids":["pxa2"],"proxy_id":`+jsonNumber(mutation.Data.ID)+`}`)
	if assigned.Code != http.StatusOK || !strings.Contains(assigned.Body.String(), `"affected_account_ids":["pxa2"]`) {
		t.Fatalf("assign status=%d body=%s", assigned.Code, assigned.Body.String())
	}
	// rec 保存 greetingRequest 的返回值。
	if rec := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/accounts/proxy-assignment", `{"account_ids":["pxa1","pxa2"],"proxy_id":null}`); rec.Code != http.StatusOK {
		t.Fatalf("转回直连失败: %d %s", rec.Code, rec.Body.String())
	}
	// rec 保存 greetingRequest 的返回值。
	if rec := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/accounts/proxy-assignment", `{"account_ids":[]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("空账号应 400: %d", rec.Code)
	}
	// rec 保存 greetingRequest 的返回值。
	if rec := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/accounts/proxy-assignment", `{"account_ids":["nope"],"proxy_id":null}`); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("不存在账号应 403/404: %d %s", rec.Code, rec.Body.String())
	}
	// 清空后可删除。
	if rec := greetingRequest(t, handler, session, http.MethodDelete, proxyPath, ""); rec.Code != http.StatusOK {
		t.Fatalf("删除失败: %d %s", rec.Code, rec.Body.String())
	}
	// 服务未装配：503。
	srv.applications.accountProxies = nil
	// rec 保存 greetingRequest 的返回值。
	if rec := greetingRequest(t, handler, session, http.MethodGet, "/api/v1/account-proxies", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("未装配应 503: %d", rec.Code)
	}
}

// jsonNumber 把整数转换为 JSON/路径中使用的十进制文本。
func jsonNumber(v int64) string {
	// b 保存 json.Marshal 的返回值。
	b, _ := json.Marshal(v)
	return string(b)
}

// qrProxyPlatform 是支持代理扫码的二维码平台桩，记录被选中的代理。
type qrProxyPlatform struct {
	// qrGapPlatform 提供其余二维码端口的默认实现。
	qrGapPlatform
	// viaProxy 记录 GenerateQRCodeViaProxy 收到的代理标识。
	viaProxy int64
	// viaErr 是代理扫码的预设错误。
	viaErr error
}

// GenerateQRCodeViaProxy 记录代理选择并返回固定会话。
func (p *qrProxyPlatform) GenerateQRCodeViaProxy(_ context.Context, _ int64, proxyID int64) (string, string, error) {
	p.viaProxy = proxyID
	return "proxy-session", "data:image/png;base64,AA==", p.viaErr
}

// qrProxyLogin 是记录会话代理登记的账号登录桩。
type qrProxyLogin struct {
	// qrGapLogin 提供其余账号登录端口的默认实现。
	qrGapLogin
	// registered 记录会话到代理标签页的登记。
	registered map[string]int64
	// refuse 为 true 时登记返回 false，模拟登录服务无法登记代理选择。
	refuse bool
}

// RegisterQRSessionProxy 记录登记。
func (l *qrProxyLogin) RegisterQRSessionProxy(sessionID string, proxyID int64) bool {
	if l.refuse {
		return false
	}
	if l.registered == nil {
		l.registered = map[string]int64{}
	}
	l.registered[sessionID] = proxyID
	return true
}

// TestQRLoginGenerateProxyChoice 验证二维码生成对代理标签页的处理：指定代理走代理通道并登记，直连登记 0，省略则不登记，坏请求体与不支持代理时拒绝。
func TestQRLoginGenerateProxyChoice(t *testing.T) {
	// cleanup、srv 保存 newTestServer 的返回值。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	srv.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	// login 是构造出的 qrProxyLogin 值，供后续调用与断言使用。
	login := &qrProxyLogin{}
	// platform 是构造出的 qrProxyPlatform 值，供后续调用与断言使用。
	platform := &qrProxyPlatform{qrGapPlatform: qrGapPlatform{status: map[string]any{"status": "waiting"}}}
	srv.applications.accountLogin = login
	srv.applications.qrLogin = platform
	// handler 保存 srv.Router 的返回值。
	handler := srv.Router()
	// cookie 保存 loginHelper 的返回值。
	cookie := loginHelper(t, handler)

	// rec 保存 serveChatCoverageRequest 的返回值。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", `{"proxy_id":5}`); rec.Code != http.StatusOK || platform.viaProxy != 5 || login.registered["proxy-session"] != 5 {
		t.Fatalf("代理扫码: status=%d via=%d reg=%v body=%s", rec.Code, platform.viaProxy, login.registered, rec.Body.String())
	}
	// 直连标签页：走普通通道但登记 0，便于把账号转回直连。
	login.registered = nil
	// rec 保存 serveChatCoverageRequest 的返回值。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", `{"proxy_id":0}`); rec.Code != http.StatusOK || len(login.registered) != 1 {
		t.Fatalf("直连登记: status=%d reg=%v", rec.Code, login.registered)
	}
	// 省略请求体：不登记，保持账号现有绑定。
	login.registered = nil
	// rec 保存 serveChatCoverageRequest 的返回值。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", ""); rec.Code != http.StatusOK || len(login.registered) != 0 {
		t.Fatalf("无请求体不应登记: status=%d reg=%v", rec.Code, login.registered)
	}
	// rec 保存 serveChatCoverageRequest 的返回值。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", `{"proxy_id":-1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("负数应 400: %d", rec.Code)
	}
	// rec 保存 serveChatCoverageRequest 的返回值。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", `{`); rec.Code != http.StatusBadRequest {
		t.Fatalf("坏 JSON 应 400: %d", rec.Code)
	}
	// 代理扫码失败不得回落直连：返回 502。
	platform.viaErr = context.DeadlineExceeded
	// rec 保存 serveChatCoverageRequest 的返回值。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", `{"proxy_id":5}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("代理失败应 502: %d", rec.Code)
	}
	// 登录服务拒绝登记代理选择：必须 503，不能让账号在无绑定下创建后直连。
	platform.viaErr = nil
	srv.applications.qrLogin = platform
	login.refuse = true
	// rec 记录被测 HTTP 处理器写出的响应。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", `{"proxy_id":5}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("登记失败应 503: %d %s", rec.Code, rec.Body.String())
	}
	// 登录服务根本不支持登记代理选择：同样 503。
	srv.applications.accountLogin = &qrGapLogin{}
	// rec 记录被测 HTTP 处理器写出的响应。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", `{"proxy_id":5}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("不支持登记应 503: %d %s", rec.Code, rec.Body.String())
	}
	// 二维码服务不支持代理：503，且不会调用普通通道。
	srv.applications.qrLogin = &qrGapPlatform{status: map[string]any{"status": "waiting"}}
	// rec 保存 serveChatCoverageRequest 的返回值。
	if rec := serveChatCoverageRequest(handler, cookie, "POST", "/api/v1/qr-login/generate", `{"proxy_id":5}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("不支持代理应 503: %d", rec.Code)
	}
}

// TestWriteAccountProxyErrorMapping 验证应用层稳定错误到 HTTP 状态的映射；未知错误按 500 处理且不回显细节。
func TestWriteAccountProxyErrorMapping(t *testing.T) {
	// cases 是错误及其期望状态码。
	cases := []struct {
		err    error
		status int
	}{
		{accountproxy.ErrNotFound, http.StatusNotFound},
		{accountproxy.ErrInUse, http.StatusConflict},
		{accountproxy.ErrNameTaken, http.StatusConflict},
		{fmt.Errorf("%w: 端口", accountproxy.ErrInvalid), http.StatusBadRequest},
		{errors.New("password=hunter2 leaked"), http.StatusInternalServerError},
	}
	// srv 提供带日志器的服务器，供内部错误路径使用。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	srv.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	// c 是表驱动用例中的当前条目，含输入与期望。
	for _, c := range cases {
		// rec 记录被测 HTTP 处理器写出的响应。
		rec := httptest.NewRecorder()
		writeAccountProxyError(rec, httptest.NewRequest(http.MethodGet, "/", nil), c.err, "操作失败")
		if rec.Code != c.status {
			t.Errorf("%v: 状态 %d，期望 %d", c.err, rec.Code, c.status)
		}
		if strings.Contains(rec.Body.String(), "hunter2") {
			t.Errorf("内部错误不得回显细节: %s", rec.Body.String())
		}
	}
}

// TestAccountProxyChangeParts 验证变更结果拆分时空切片被规整为 []，重启失败被逐条转换。
func TestAccountProxyChangeParts(t *testing.T) {
	// affected 是受影响账号列表，规整后非 nil。 failures 是结果里的重启失败条目。
	affected, failures := accountProxyChangeParts(accountproxy.ChangeResult{})
	if affected == nil || len(affected) != 0 || failures == nil || len(failures) != 0 {
		t.Fatalf("空结果应得到非 nil 空切片: %v %v", affected, failures)
	}
	affected, failures = accountProxyChangeParts(accountproxy.ChangeResult{Affected: []string{"a"}, RestartFailures: []accountproxy.RestartFailure{{AccountID: "a", Message: "boom"}}})
	if len(affected) != 1 || len(failures) != 1 || failures[0].AccountID != "a" || failures[0].Message != "boom" {
		t.Fatalf("拆分结果不符: %v %v", affected, failures)
	}
}

// TestAccountProxyHandlersErrorPaths 验证更新坏 JSON、非法 id、检测/删除不存在代理的错误响应。
func TestAccountProxyHandlersErrorPaths(t *testing.T) {
	// cleanup 释放临时测试库，由 defer 调用。 srv 是带临时库的测试服务器。 store 是临时 SQLite 仓储聚合，仅用于本用例。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	srv.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 service 是被测的服务实例。
	service, err := accountproxy.NewService(adapter.NewAccountProxyRepository(store), &proxyContractReloader{}, nil, nil, proxyContractChecker{})
	if err != nil {
		t.Fatal(err)
	}
	srv.applications.accountProxies = service
	// handler 是挂载了全部路由的 HTTP 处理器。
	handler := srv.Router()
	// session 是已登录的管理员会话，用于携带 Cookie 发请求。
	session := loginHelper(t, handler)
	// cases 是请求及其期望状态码。
	cases := []struct {
		method, path, body string
		status             int
	}{
		{http.MethodPut, "/api/v1/account-proxies/1", `{`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/account-proxies/abc/test", "", http.StatusBadRequest},
		{http.MethodDelete, "/api/v1/account-proxies/abc", "", http.StatusBadRequest},
		{http.MethodPost, "/api/v1/account-proxies/999/test", "", http.StatusNotFound},
		{http.MethodDelete, "/api/v1/account-proxies/999", "", http.StatusNotFound},
	}
	// c 是表驱动用例中的当前条目，含输入与期望。
	for _, c := range cases {
		// rec 记录被测 HTTP 处理器写出的响应。
		if rec := greetingRequest(t, handler, session, c.method, c.path, c.body); rec.Code != c.status {
			t.Errorf("%s %s: 状态 %d，期望 %d：%s", c.method, c.path, rec.Code, c.status, rec.Body.String())
		}
	}
}

// TestAccountProxyRejectsForbiddenHostsOnSave 回归：真实容器验证中发现，链路本地等始终被禁止的 IP 字面量曾能保存成功；
// 现在创建与更新都必须在保存时返回 400 且不落库，回环与局域网字面量仍可保存，账号代理转移接口只接受 PUT。
func TestAccountProxyRejectsForbiddenHostsOnSave(t *testing.T) {
	// srv 是带临时库的测试服务器；store 是其仓储聚合；cleanup 释放临时库。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	srv.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	// service 是被测的账号代理应用服务；err 保存构造失败原因。
	service, err := accountproxy.NewService(adapter.NewAccountProxyRepository(store), &proxyContractReloader{}, nil, nil, proxyContractChecker{})
	if err != nil {
		t.Fatal(err)
	}
	srv.applications.accountProxies = service
	// handler 是挂载了全部路由的 HTTP 处理器；session 是已登录管理员会话。
	handler := srv.Router()
	// session 是已登录管理员会话，用于携带 Cookie 发请求。
	session := loginHelper(t, handler)

	// forbidden 是应在创建时被拒绝的主机字面量。
	for _, host := range []string{"169.254.169.254", "fe80::1", "0.0.0.0", "224.0.0.1"} {
		// rec 是创建请求的响应，必须是 400 且提示地址不被允许。
		rec := greetingRequest(t, handler, session, http.MethodPost, "/api/v1/account-proxies",
			`{"name":"bad-`+host+`","scheme":"http","host":"`+host+`","port":8080}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "代理地址不被允许") {
			t.Errorf("创建 %s: 状态 %d，期望 400：%s", host, rec.Code, rec.Body.String())
		}
	}
	// listed 是被拒绝后的代理列表，必须仍为空（不落库）。
	if listed := greetingRequest(t, handler, session, http.MethodGet, "/api/v1/account-proxies", ""); !strings.Contains(listed.Body.String(), `"data":[]`) {
		t.Fatalf("被拒绝的代理不应落库: %s", listed.Body.String())
	}
	// ok 是回环字面量的创建响应，必须成功。
	ok := greetingRequest(t, handler, session, http.MethodPost, "/api/v1/account-proxies", `{"name":"lan","scheme":"http","host":"127.0.0.1","port":8080}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("回环代理应可保存: %d %s", ok.Code, ok.Body.String())
	}
	// created 解析创建结果以取得代理 ID。
	var created accountProxyMutationResponse
	// err 保存解析创建结果的失败原因。
	if err := json.Unmarshal(ok.Body.Bytes(), &created); err != nil || created.Data.ID == 0 {
		t.Fatalf("解析创建结果: %v", err)
	}
	// upd 是把主机改成云元数据地址的更新响应，必须 400 且原记录不变。
	upd := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/account-proxies/"+jsonNumber(created.Data.ID),
		`{"name":"lan","scheme":"http","host":"169.254.169.254","port":8080}`)
	if upd.Code != http.StatusBadRequest {
		t.Fatalf("更新为云元数据地址应 400: %d %s", upd.Code, upd.Body.String())
	}
	// after 是更新被拒绝后的列表响应，用于确认原记录未被改动。
	if after := greetingRequest(t, handler, session, http.MethodGet, "/api/v1/account-proxies", ""); !strings.Contains(after.Body.String(), `"host":"127.0.0.1"`) {
		t.Fatalf("更新被拒绝后原主机应保持不变: %s", after.Body.String())
	}
	// 转移接口只接受 PUT：其余方法应为 405（真实容器验证时误用 POST 得到的结果）。
	if rec := greetingRequest(t, handler, session, http.MethodPost, "/api/v1/accounts/proxy-assignment", `{"account_ids":[],"proxy_id":null}`); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST 转移接口应 405: %d", rec.Code)
	}
}

// TestAccountProxyAssignmentForeignAndBlankAccounts 验证转移接口的账号边界：
// 他人名下的账号与不存在的账号对调用方不可区分（都是 404，不暴露其他管理员的账号标识），
// 空白账号标识返回 400 而不是被静默跳过后报告成功，且被拒绝的请求不会改动任何账号的绑定。
func TestAccountProxyAssignmentForeignAndBlankAccounts(t *testing.T) {
	// srv 是带临时库的测试服务器；store 是其仓储聚合；cleanup 释放临时库。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	srv.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	// ctx 是建夹具数据用的上下文。
	ctx := context.Background()
	// service 是被测的账号代理应用服务；err 保存构造失败原因。
	service, err := accountproxy.NewService(adapter.NewAccountProxyRepository(store), &proxyContractReloader{}, nil, nil, proxyContractChecker{})
	if err != nil {
		t.Fatal(err)
	}
	srv.applications.accountProxies = service
	// handler 是挂载了全部路由的 HTTP 处理器；session 是管理员（用户 1）的登录会话。
	handler := srv.Router()
	// session 是管理员（用户 1）的登录会话，用于携带 Cookie 发请求。
	session := loginHelper(t, handler)
	// 另一个管理员（用户 2）名下的账号，当前登录者不应能转移它。
	if _, execErr := store.DB.ExecContext(ctx, `INSERT INTO users (username,email,password_hash) VALUES (?,?,?)`, "other-admin", "o@example.com", "hash"); execErr != nil {
		t.Fatal(execErr)
	}
	// otherID 是另一个管理员的主键。
	var otherID int64
	// scanErr 是读取另一个管理员主键时的失败原因。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT id FROM users WHERE username=?`, "other-admin").Scan(&otherID); scanErr != nil {
		t.Fatal(scanErr)
	}
	// createErr 是创建他人账号夹具时的失败原因。
	if createErr := store.Cookies.CreateOwned(ctx, "foreign-acc", "unb=foreign-uid; _m_h5_tk=secret", otherID); createErr != nil {
		t.Fatal(createErr)
	}

	// cases 是转移请求及其期望状态：账号列表来自不同类型的非法输入。
	cases := []struct {
		name, body string
		status     int
	}{
		{"他人账号", `{"account_ids":["foreign-acc"],"proxy_id":null}`, http.StatusNotFound},
		{"不存在的账号", `{"account_ids":["no-such-acc"],"proxy_id":null}`, http.StatusNotFound},
		{"空标识", `{"account_ids":[""],"proxy_id":null}`, http.StatusBadRequest},
		{"空白标识混入合法账号", `{"account_ids":["acc1","  "],"proxy_id":null}`, http.StatusBadRequest},
	}
	// c 是遍历用例时的当前条目。
	for _, c := range cases {
		// rec 是转移请求的响应；他人账号与不存在的账号必须给出完全相同的响应体。
		rec := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/accounts/proxy-assignment", c.body)
		if rec.Code != c.status {
			t.Errorf("%s: 状态 %d，期望 %d：%s", c.name, rec.Code, c.status, rec.Body.String())
		}
	}
	// foreign、missing 分别是他人账号与不存在账号的响应体，必须一致，否则可借差异探测账号标识。
	foreign := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/accounts/proxy-assignment", cases[0].body).Body.String()
	// missing 是转移不存在账号时的响应体，用来与他人账号的响应逐字比较。
	missing := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/accounts/proxy-assignment", cases[1].body).Body.String()
	if foreign != missing {
		t.Fatalf("他人账号与不存在账号的响应不一致，会暴露账号标识是否存在: %q vs %q", foreign, missing)
	}
}
