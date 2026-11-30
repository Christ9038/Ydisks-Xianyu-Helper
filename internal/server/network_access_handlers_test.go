package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xianyu-go/internal/adapter"
	settingsapp "xianyu-go/internal/application/settings"
)

// failingNetworkAccess 是读写都失败的局域网访问 Port。
type failingNetworkAccess struct{}

// Get 返回固定读取错误。
func (failingNetworkAccess) Get(context.Context) (settingsapp.NetworkAccess, error) {
	return settingsapp.NetworkAccess{}, errors.New("db detail")
}

// Set 返回固定写入错误。
func (failingNetworkAccess) Set(context.Context, bool) (settingsapp.NetworkAccess, error) {
	return settingsapp.NetworkAccess{}, errors.New("db detail")
}

// TestNetworkAccessHandlers 验证专用接口的契约、不可配置拒绝、通用接口保留键和内部错误脱敏。
func TestNetworkAccessHandlers(t *testing.T) {
	// srv、store、cleanup 是默认不可配置的完整测试服务。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树。
	handler := srv.Router()
	// session 是管理员会话。
	session := loginHelper(t, handler)
	// do 发送一次带管理员会话的请求。
	do := func(method, path, body string) (*http.Request, *httptest.ResponseRecorder) {
		// request 是本次请求。
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.AddCookie(session)
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return request, recorder
	}
	// expect 校验状态码。
	expect := func(method, path, body string, status int) *httptest.ResponseRecorder {
		// recorder 是本次响应。
		_, recorder := do(method, path, body)
		if recorder.Code != status {
			t.Fatalf("%s %s %s: status=%d body=%s", method, path, body, recorder.Code, recorder.Body.String())
		}
		return recorder
	}
	// route 是被测接口路径。
	const route = "/api/v1/settings/network-access"

	// request、recorder 是不可配置部署的读取契约。
	request, recorder := do(http.MethodGet, route, "")
	assertOpenAPISuccessResponse(t, request, recorder)
	if !strings.Contains(recorder.Body.String(), `"configurable":false`) {
		t.Fatalf("body=%s", recorder.Body.String())
	}
	expect(http.MethodPut, route, `{"allow_lan_access":true}`, http.StatusConflict)
	expect(http.MethodPut, route, `{}`, http.StatusBadRequest)
	expect(http.MethodPut, "/api/v1/settings/system/allow_lan_access", `{"value":"true"}`, http.StatusBadRequest)
	expect(http.MethodPut, "/api/v1/settings/system", `{"values":{"allow_lan_access":"true"}}`, http.StatusBadRequest)
	expect(http.MethodPut, "/api/v1/settings/system", `{"allow_lan_access":"true"}`, http.StatusBadRequest)

	// anonymous 是未登录读取的响应。
	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, route, nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous status=%d", anonymous.Code)
	}

	// desktop、err 是绑定仅本机监听的可配置用例及构造错误。
	desktop, err := settingsapp.NewNetworkAccessService(adapter.NewSettingsRepository(store), settingsapp.NetworkAccessRuntime{Configurable: true, ListenAddress: "127.0.0.1:59188"})
	if err != nil {
		t.Fatal(err)
	}
	srv.applications.networkAccess = desktop
	request, recorder = do(http.MethodPut, route, `{"allow_lan_access":true}`)
	assertOpenAPISuccessResponse(t, request, recorder)
	if !strings.Contains(recorder.Body.String(), `"restart_required":true`) {
		t.Fatalf("body=%s", recorder.Body.String())
	}
	// system 是通用系统设置读取结果，不得带出专用键。
	system := expect(http.MethodGet, "/api/v1/settings/system", "", http.StatusOK)
	if strings.Contains(system.Body.String(), settingsapp.AllowLANAccessKey) {
		t.Fatalf("通用设置泄露专用键: %s", system.Body.String())
	}

	srv.applications.networkAccess = failingNetworkAccess{}
	// method 是当前验证的请求方法。
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		// failed 是内部错误响应，不得带出底层细节。
		failed := expect(method, route, `{"allow_lan_access":true}`, http.StatusInternalServerError)
		if strings.Contains(failed.Body.String(), "db detail") {
			t.Fatalf("错误细节泄露: %s", failed.Body.String())
		}
	}
}
