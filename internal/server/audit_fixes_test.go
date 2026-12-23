package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// TestStaticDirectoryListingDisabled 验证没有首页的静态目录返回 404，文件和含首页目录保持可访问。
func TestStaticDirectoryListingDisabled(t *testing.T) {
	// files 是内存中的前端产物。
	files := fstest.MapFS{"index.html": {Data: []byte("home")}, "assets/app.js": {Data: []byte("js")}}
	// handler 是与生产相同包装的文件服务。
	handler := http.FileServer(noListingFS{base: http.FS(files)})
	// target、want 是请求路径与期望状态码。
	for target, want := range map[string]int{"/": 200, "/assets/": 404, "/assets/app.js": 200, "/missing": 404} {
		// recorder 捕获当前响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != want || strings.Contains(recorder.Body.String(), "app.js\"") {
			t.Fatalf("%s status=%d body=%q", target, recorder.Code, recorder.Body.String())
		}
	}
}

// TestLoginEmailSharesUsernameLimit 验证邮箱与用户名登录共享同一账号的失败上限。
func TestLoginEmailSharesUsernameLimit(t *testing.T) {
	// srv、store、cleanup 是带管理员账号的测试服务。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// admin、lookupErr 是管理员账号及其真实邮箱。
	admin, lookupErr := store.Users.GetByUsername(t.Context(), "admin")
	if lookupErr != nil {
		t.Fatal(lookupErr)
	}
	// attempt 用给定 JSON 登录一次并返回状态码；每次使用不同来源 IP，只触发账号维度限制。
	attempt := func(index int, body string) int {
		// request 是登录请求。
		request := httptest.NewRequest(http.MethodPost, "/api/v1/login", strings.NewReader(body))
		request.RemoteAddr = "192.0.2." + string(rune('1'+index%9)) + ":1000"
		// recorder 捕获登录响应。
		recorder := httptest.NewRecorder()
		srv.login(recorder, request)
		return recorder.Code
	}
	// index 用用户名耗尽账号上限。
	for index := 0; index < loginFailuresPerPrincipal; index++ {
		// code 是错误密码的状态码。
		if code := attempt(index, `{"username":"admin","password":"wrong-password"}`); code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次状态=%d", index, code)
		}
	}
	// correct 是已锁定账号的邮箱加正确密码；必须仍被拒绝，且响应与未知邮箱一致。
	correct, _ := json.Marshal(map[string]string{"email": admin.Email, "password": "pw"})
	if code := attempt(0, string(correct)); code != http.StatusUnauthorized { // code 是锁定期间的状态码。
		t.Fatalf("邮箱登录未共享上限: %d", code)
	}
	// email 依次是真实邮箱与未知邮箱；空密码和耗尽上限的响应必须相同，不能借此判断邮箱归属。
	for _, email := range []string{admin.Email, "unknown@example.com"} {
		if code := attempt(0, `{"email":"`+email+`","password":""}`); code != http.StatusBadRequest { // code 是空密码状态码。
			t.Fatalf("%s 空密码状态=%d", email, code)
		}
		// already 是该邮箱已经计入的失败次数。
		already := 0
		if email == admin.Email {
			already = 1
		}
		// index 耗尽邮箱自身的上限。
		for index := already; index < loginFailuresPerPrincipal; index++ {
			if code := attempt(index, `{"email":"`+email+`","password":"wrong-password"}`); code != http.StatusUnauthorized { // code 是未达上限的状态码。
				t.Fatalf("%s 第 %d 次状态=%d", email, index, code)
			}
		}
		if code := attempt(0, `{"email":"`+email+`","password":"wrong-password"}`); code != http.StatusTooManyRequests { // code 是达到上限的状态码。
			t.Fatalf("%s 达到上限后状态=%d", email, code)
		}
	}
	// code 是未知邮箱的状态码，仍按邮箱独立计数。
	if code := attempt(0, `{"email":"nobody@example.com","password":"wrong-password"}`); code != http.StatusUnauthorized {
		t.Fatalf("未知邮箱状态=%d", code)
	}
}

// TestPasswordChangeAttemptsAreLimited 验证三个改密入口共享当前密码的失败上限，且不影响登录分桶。
func TestPasswordChangeAttemptsAreLimited(t *testing.T) {
	// srv、cleanup 是带管理员账号的测试服务。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是真实路由；cookie 是管理员会话。
	handler := srv.Router()
	// cookie 是管理员登录会话。
	cookie := loginHelper(t, handler)
	// endpoint 是一个校验当前密码的入口。
	type endpoint struct{ method, path, body string }
	// endpoints 是全部改密入口，均提交错误的当前密码。
	endpoints := []endpoint{
		{http.MethodPost, "/api/v1/admin/password", `{"current_password":"wrong","new_password":"new-password-1"}`},
		{http.MethodPost, "/api/v1/session/password", `{"current_password":"wrong","new_password":"new-password-1"}`},
		{http.MethodPut, "/api/v1/session/credentials", `{"current_password":"wrong","new_username":"admin","new_password":"new-password-1"}`},
	}
	// send 发出一次请求并返回响应。
	send := func(target endpoint) *httptest.ResponseRecorder {
		// request 携带管理员会话。
		request := httptest.NewRequest(target.method, target.path, strings.NewReader(target.body))
		request.AddCookie(cookie)
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	// index 轮流使用三个入口耗尽共享上限。
	for index := 0; index < loginFailuresPerPrincipal; index++ {
		// response 是错误密码响应。
		if response := send(endpoints[index%len(endpoints)]); response.Code != http.StatusUnauthorized {
			t.Fatalf("第 %d 次状态=%d body=%s", index, response.Code, response.Body.String())
		}
	}
	// target 是上限后的入口，必须全部拒绝。
	for _, target := range endpoints {
		// response 是受限响应。
		if response := send(target); response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") == "" {
			t.Fatalf("%s 状态=%d", target.path, response.Code)
		}
	}
	// allowed 证明登录账号桶没有被改密失败占满。
	if allowed, _ := srv.loginLimiter.allow("198.51.100.1", "admin", time.Now()); !allowed {
		t.Fatal("改密失败不应锁住登录")
	}
	// index 从登录侧用特制用户名制造失败，不得影响改密限流；登录 IP 桶也不得含改密失败。
	for index := 0; index < loginFailuresPerPrincipal; index++ {
		srv.loginLimiter.failure("198.51.100.2", "password-check:admin", time.Now())
	}
	if len(srv.loginLimiter.buckets) != 3 {
		t.Fatalf("改密失败混入登录限流桶: %d", len(srv.loginLimiter.buckets))
	}
	srv.passwordCheckLimiter.success("", "admin")
	// response 证明清除计数后恢复正常校验。
	if response := send(endpoints[1]); response.Code != http.StatusUnauthorized {
		t.Fatalf("清除后状态=%d", response.Code)
	}
}
