package ydcli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"xianyu-go/internal/agentevent"
)

// testToken 是仅用于本地测试的虚构访问令牌。
const testToken = "ydk_live_testtesttesttest" //nolint:gosec // 虚构测试令牌。

// captured 记录本地测试服务收到的最后一次请求。
type captured struct {
	// count 是请求次数。
	count int
	// method、uri、authorization、contentType、body 是请求要素。
	method, uri, authorization, contentType, body string
}

// newServer 启动返回固定状态与响应体的本地服务。
func newServer(t *testing.T, status int, response string) (*httptest.Server, *captured) {
	t.Helper()
	// seen 保存收到的请求。
	seen := &captured{}
	// server 是本地测试服务。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// body 是请求体。
		body, _ := io.ReadAll(r.Body)
		seen.count++
		seen.method, seen.uri, seen.body = r.Method, r.URL.RequestURI(), string(body)
		seen.authorization, seen.contentType = r.Header.Get("Authorization"), r.Header.Get("Content-Type")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(server.Close)
	return server, seen
}

// result 是一次命令执行结果。
type result struct {
	// code 是退出码。
	code int
	// stdout、stderr 是两路输出。
	stdout, stderr string
}

// run 以给定环境变量和标准输入执行命令。
func run(t *testing.T, env map[string]string, stdin string, args ...string) result {
	t.Helper()
	// out、errOut 收集输出。
	var out, errOut bytes.Buffer
	// code 是退出码。
	code := Run(context.Background(), args, Environment{
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errOut,
		// Getenv 从测试映射读取环境变量。
		Getenv: func(key string) string { return env[key] },
	})
	if strings.Contains(out.String(), testToken) || strings.Contains(errOut.String(), testToken) {
		t.Fatal("访问令牌泄漏到输出")
	}
	return result{code, out.String(), errOut.String()}
}

// envFor 返回指向测试服务的环境变量。
func envFor(server *httptest.Server) map[string]string {
	return map[string]string{EnvURL: server.URL, EnvToken: testToken}
}

// TestRequests 覆盖路径参数、查询参数和三种请求体的编码，每条命令只发一次请求。
func TestRequests(t *testing.T) {
	// directory 是测试文件目录。
	directory := t.TempDir()
	// payload 是 JSON 请求体文件。
	payload := filepath.Join(directory, "rule.json")
	// err 是本步骤期望检查的错误。
	if err := os.WriteFile(payload, []byte(`{"name":"a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// cases 列出命令与期望请求。
	cases := []struct {
		// args 是命令参数。
		args []string
		// method、uri、body 是期望请求；body 用子串匹配。
		method, uri, body string
	}{
		{[]string{"orders", "list", "--status", "pending_ship", "--page=2"}, "GET", "/api/v1/orders?page=2&status=pending_ship", ""},
		{[]string{"orders", "get", "a/b"}, "GET", "/api/v1/orders/a%2Fb", ""},
		{[]string{"chat", "send", "--account_id", "a", "--chat_id", "c", "--peer_user_id", "p", "--text", "hi", "--yes"}, "POST", "/api/v1/chat/messages", `"text":"hi"`},
		{[]string{"chat", "takeover", "a", "--minutes", "5", "--scope", "ai"}, "PUT", "/api/v1/chat/manual-takeover/a", `"manual_takeover_minutes":5`},
		{[]string{"chat", "handoff", "--account_id", "a", "--chat_id", "same", "--mode", "human", "--version", "0"}, "PUT", "/api/v1/chat/sessions/handoff", `"mode":"human"`},
		{[]string{"automation", "rules", "create", "--file", payload}, "POST", "/api/v1/automation-rules", `{"name":"a"}`},
		{[]string{"automation", "resolve", "run", "7", "--yes"}, "POST", "/api/v1/automation-runs/7/resolve", `{}`},
		{[]string{"items", "publish", "--field", "title=t", "--attach", "images=" + payload, "--yes"}, "POST", "/api/v1/items/publish", `filename="rule.json"`},
		{[]string{"cards", "create", "--file", payload}, "POST", "/api/v1/cards", `{"name":"a"}`},
		{[]string{"cards", "delete", "7", "--yes"}, "DELETE", "/api/v1/cards/7", ""},
		{[]string{"library", "images", "upload", "--attach", "files=" + payload}, "POST", "/api/v1/library/images", `name="files"; filename="rule.json"`},
		{[]string{"library", "templates", "create", "--file", payload}, "POST", "/api/v1/library/product-templates", `{"name":"a"}`},
		{[]string{"library", "templates", "update", "7", "--file", payload}, "PUT", "/api/v1/library/product-templates/7", `{"name":"a"}`},
		{[]string{"library", "publish-preview", "--file", payload}, "POST", "/api/v1/library/product-templates/publish-preview", `{"name":"a"}`},
		{[]string{"accounts", "auto-confirm", "set", "a", "--auto_confirm", "false", "--yes"}, "PUT", "/api/v1/accounts/a/auto-confirm", `{"auto_confirm":false}`},
		{[]string{"accounts", "pause", "set", "a", "--pause_duration", "0", "--yes"}, "PUT", "/api/v1/accounts/a/pause-duration", `{"pause_duration":0}`},
		{[]string{"accounts", "remark", "a", "--remark", ""}, "PUT", "/api/v1/accounts/a/remark", `{"remark":""}`},
		{[]string{"accounts", "set-enabled", "a", "--enabled", "true", "--yes"}, "PUT", "/api/v1/accounts/a/status", `{"enabled":true}`},
		{[]string{"chat", "notes", "set", "b", "--account_id", "a", "--content="}, "PUT", "/api/v1/chat/buyer-notes/b", `"content":""`},
		{[]string{"chat", "quick-replies", "delete", "3", "--account_id", "a", "--yes"}, "DELETE", "/api/v1/chat/quick-replies/3?account_id=a", ""},
		{[]string{"items", "sync", "--cookie_id", "a", "--max_pages", "2", "--yes"}, "POST", "/api/v1/items/get-all-from-account", `{"cookie_id":"a","max_pages":2}`},
		{[]string{"items", "stock", "get", "a", "i"}, "GET", "/api/v1/items/a/i/stock", ""},
		{[]string{"items", "multi-spec", "set", "a", "i", "--enabled", "true", "--yes"}, "PUT", "/api/v1/items/a/i/multi-spec", `{"is_multi_spec":true}`},
		{[]string{"items", "multi-quantity", "set", "a", "i", "--enabled", "false", "--yes"}, "PUT", "/api/v1/items/a/i/multi-quantity-delivery", `{"multi_quantity_delivery":false}`},
		{[]string{"items", "batch", "result", "b1"}, "GET", "/api/v1/items/publish-batches/b1/result.csv", ""},
		{[]string{"replies", "agent", "test", "a", "--file", payload}, "POST", "/api/v1/agent-replies/a/test", `{"name":"a"}`},
		{[]string{"cards", "sales", "7", "--status", "sold", "--page", "2"}, "GET", "/api/v1/cards/7/sale-records?page=2&status=sold", ""},
		{[]string{"orders", "delivered-cards", "o1"}, "GET", "/api/v1/orders/o1/delivered-cards", ""},
		{[]string{"analytics", "sales", "--start_date", "2026-01-01"}, "GET", "/api/v1/analytics/sales?start_date=2026-01-01", ""},
		{[]string{"notifications", "list"}, "GET", "/api/v1/notifications/messages", ""},
		{[]string{"api", "get", "/api/v1/items?cookie_id=a"}, "GET", "/api/v1/items?cookie_id=a", ""},
		{[]string{"api", "POST", "/api/v1/automation-rules", "--file", "-", "--yes"}, "POST", "/api/v1/automation-rules", `{"x":1}`},
	}
	// item 是当前用例。
	for _, item := range cases {
		// server、seen 是本用例的测试服务与记录。
		server, seen := newServer(t, http.StatusOK, `{"success":true}`)
		// got 是执行结果。
		got := run(t, envFor(server), `{"x":1}`, item.args...)
		if got.code != ExitOK || seen.count != 1 || seen.method != item.method || seen.uri != item.uri ||
			!strings.Contains(seen.body, item.body) || seen.authorization != "Bearer "+testToken {
			t.Errorf("%v: code=%d %+v stderr=%s", item.args, got.code, seen, got.stderr)
		}
	}
}

// TestDangerousRequiresYes 覆盖所有危险命令在缺少 --yes 时零请求。
func TestDangerousRequiresYes(t *testing.T) {
	// server、seen 是测试服务与记录。
	server, seen := newServer(t, http.StatusOK, `{}`)
	// item 是当前命令定义。
	for _, item := range commands {
		if !item.dangerous {
			if item.method == http.MethodDelete {
				t.Errorf("删除命令 %s 必须标记 dangerous", item.name)
			}
			continue
		}
		// args 是按定义补齐占位参数后的命令行。
		args := strings.Fields(item.name)
		for range strings.Count(item.path, "{") {
			args = append(args, "1")
		}
		// field 是必填字段。
		for _, field := range item.fields {
			// value 是满足字段编码要求的占位值。
			value := "1"
			if field.boolean {
				value = "true"
			}
			args = append(args, "--"+field.flag, value)
		}
		switch item.body {
		case bodyFile:
			args = append(args, "--file", "-")
		case bodyMultipart:
			args = append(args, "--field", "a=b")
		case bodyNone, bodyOptionalFile, bodyFields:
		}
		// got 是执行结果。
		got := run(t, envFor(server), `{}`, args...)
		if got.code != ExitConfirm || !strings.Contains(got.stdout, `"dry_run":true`) {
			t.Errorf("%s: code=%d stderr=%s", item.name, got.code, got.stderr)
		}
	}
	// got 是本次调用的实际结果。
	if got := run(t, envFor(server), "", "api", "DELETE", "/api/v1/automation-rules/1"); got.code != ExitConfirm {
		t.Errorf("api delete code=%d", got.code)
	}
	if seen.count != 0 {
		t.Fatalf("预演不应发请求: %d", seen.count)
	}
}

// TestFailures 覆盖错误信封、旧式失败、风控停止码和重定向。
func TestFailures(t *testing.T) {
	// cases 列出响应与期望退出码。
	cases := []struct {
		// status 是响应状态。
		status int
		// response 是响应体。
		response string
		// code 是期望退出码。
		code int
		// contains 是期望的错误片段。
		contains string
	}{
		{403, `{"code":"insufficient_scope","message":"无权限"}`, ExitFailure, "insufficient_scope"},
		{429, `{"code":"too_many_requests","message":"超出预算"}`, ExitFailure, "too_many_requests"},
		{502, `{"code":"platform_risk_verification","message":"x"}`, ExitStop, "立即停止"},
		{502, `{"code":"platform_session_expired","message":"x"}`, ExitStop, "立即停止"},
		{502, `{"code":"bad_gateway","message":"FAIL_SYS RGV587"}`, ExitStop, "立即停止"},
		{200, `{"success":false,"message":"没成"}`, ExitFailure, "没成"},
		{500, `not json`, ExitFailure, "internal_error"},
		{302, ``, ExitFailure, "302"},
	}
	// item 是当前用例。
	for _, item := range cases {
		// server 是返回固定失败的服务。
		server, _ := newServer(t, item.status, item.response)
		// got 是执行结果。
		got := run(t, envFor(server), "", "accounts", "list")
		if got.code != item.code || !strings.Contains(got.stderr, item.contains) {
			t.Errorf("%d: code=%d stderr=%s", item.status, got.code, got.stderr)
		}
	}
	// got 是本次调用的实际结果。
	if got := run(t, map[string]string{EnvURL: "http://127.0.0.1:1", EnvToken: testToken}, "", "accounts", "list"); got.code != ExitFailure {
		t.Errorf("transport code=%d", got.code)
	}
}

// TestUsageErrors 覆盖参数错误一律不发请求。
func TestUsageErrors(t *testing.T) {
	// server、seen 是测试服务与记录。
	server, seen := newServer(t, http.StatusOK, `{}`)
	// directory 是测试文件目录。
	directory := t.TempDir()
	// invalid 是非 JSON 文件。
	invalid := filepath.Join(directory, "bad.json")
	// err 是本步骤期望检查的错误。
	if err := os.WriteFile(invalid, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	// args 是一组错误命令。
	for _, args := range [][]string{
		{"nope"}, {"orders", "get"}, {"orders", "get", ".."}, {"orders", "list", "extra"}, {"orders", "list", "--typo", "1"},
		{"orders", "list", "--page"}, {"chat", "send", "--yes"}, {"chat", "takeover", "a"}, {"chat", "takeover", "a", "--minutes", "x"},
		{"automation", "rules", "create"}, {"automation", "rules", "create", "--file", invalid},
		{"automation", "rules", "create", "--file", filepath.Join(directory, "missing")},
		{"items", "publish"}, {"items", "publish", "--field", "x"}, {"items", "publish", "--attach", "x"},
		{"items", "publish", "--attach", "images=" + filepath.Join(directory, "missing")},
		{"accounts", "set-enabled", "a", "--enabled", "yes", "--yes"}, {"accounts", "auto-confirm", "set", "a", "--auto_consign", "true", "--yes"},
		{"accounts", "pause", "set", "a", "--pause_duration", ""}, {"chat", "notes", "set", "b", "--account_id", "a"},
		{"api", "GET"}, {"api", "TRACE", "/health"}, {"api", "GET", "https://example.com/api/v1/items"},
		{"api", "GET", "/api/v1/../login"}, {"api", "GET", "/login"}, {"api", "POST", "/api/v1/x", "--file", invalid},
	} {
		// got 是本次调用的实际结果。
		if got := run(t, envFor(server), "", args...); got.code != ExitUsage {
			t.Errorf("%v: code=%d stderr=%s", args, got.code, got.stderr)
		}
	}
	// got 是本次调用的实际结果。
	if got := run(t, map[string]string{EnvURL: server.URL, EnvConfig: filepath.Join(directory, "none")}, "", "accounts", "list"); got.code != ExitUsage {
		t.Errorf("missing token code=%d", got.code)
	}
	// got 是本次调用的实际结果。
	if got := run(t, map[string]string{EnvURL: "ftp://x", EnvToken: testToken}, "", "accounts", "list"); got.code != ExitFailure {
		t.Errorf("bad url code=%d", got.code)
	}
	if seen.count != 0 {
		t.Fatalf("用法错误不应发请求: %d", seen.count)
	}
}

// TestLoginAndConfig 覆盖令牌保存、权限校验和改地址时不外带已存令牌。
func TestLoginAndConfig(t *testing.T) {
	// server、seen 是测试服务与记录。
	server, seen := newServer(t, http.StatusOK, `{}`)
	// path 是配置文件路径。
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	// env 只指定配置文件位置。
	env := map[string]string{EnvConfig: path}
	// got 是本次调用的实际结果。
	if got := run(t, env, "bad", "auth", "login"); got.code != ExitUsage {
		t.Fatalf("bad token code=%d", got.code)
	}
	// got 是本次调用的实际结果。
	if got := run(t, env, testToken, "auth", "login", "--url", "nope"); got.code != ExitUsage {
		t.Fatalf("bad url code=%d", got.code)
	}
	// got 是本次调用的实际结果。
	if got := run(t, env, testToken+"\n", "auth", "login", "--url", server.URL); got.code != ExitOK {
		t.Fatalf("login: %+v", got)
	}
	// got 是本次调用的实际结果。
	if got := run(t, env, "", "auth", "status"); got.code != ExitOK || seen.uri != "/api/v1/token-info" {
		t.Fatalf("status: %+v %s", got, seen.uri)
	}
	// other 是另一个地址，已存令牌不得发往它。
	other, otherSeen := newServer(t, http.StatusOK, `{}`)
	// got 是本次调用的实际结果。
	if got := run(t, env, "", "accounts", "list", "--url", other.URL); got.code != ExitUsage || otherSeen.count != 0 {
		t.Fatalf("--url leak: %+v", got)
	}
	// got 是本次调用的实际结果。
	if got := run(t, map[string]string{EnvConfig: path, EnvURL: other.URL}, "", "accounts", "list"); got.code != ExitUsage || otherSeen.count != 0 {
		t.Fatalf("env url leak: %+v", got)
	}
	if runtime.GOOS != "windows" {
		// err 是本步骤期望检查的错误。
		if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // 故意放宽以验证拒绝读取。
			t.Fatal(err)
		}
		// got 是本次调用的实际结果。
		if got := run(t, env, "", "accounts", "list"); got.code != ExitFailure || !strings.Contains(got.stderr, "chmod 600") {
			t.Fatalf("wide permission: %+v", got)
		}
	}
	// err 是本步骤期望检查的错误。
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	// err 是本步骤期望检查的错误。
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	// got 是本次调用的实际结果。
	if got := run(t, env, "", "accounts", "list"); got.code != ExitFailure {
		t.Fatalf("broken config: %+v", got)
	}
}

// TestDefaultConfigPath 覆盖 XDG 与主目录两种默认位置。
func TestDefaultConfigPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 使用用户配置目录")
	}
	// path、err 是 XDG 位置。
	path, err := configPath(func(key string) string { return map[string]string{"XDG_CONFIG_HOME": "/x"}[key] })
	if err != nil || path != "/x/ydxianyu-cli/config.json" {
		t.Fatalf("%s %v", path, err)
	}
	t.Setenv("HOME", "/h")
	path, err = configPath(func(string) string { return "" })
	if err != nil || path != "/h/.config/ydxianyu-cli/config.json" {
		t.Fatalf("%s %v", path, err)
	}
}

// TestVerifyEventHelpAndTable 覆盖验签命令、帮助和表格输出。
func TestVerifyEventHelpAndTable(t *testing.T) {
	// secret、body 是测试密钥与报文。
	secret, body := "0123456789abcdef", `{"version":1}`
	// stamp、timestamp 是当前签名时间。
	stamp := time.Now().Unix()
	// timestamp 是签名时刻的文本形式。
	timestamp := strconv.FormatInt(stamp, 10)
	// signature 是合法签名。
	signature := agentevent.Sign(secret, stamp, []byte(body))
	// file 是密钥文件。
	file := filepath.Join(t.TempDir(), "secret")
	// err 是本步骤期望检查的错误。
	if err := os.WriteFile(file, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// got 是本次调用的实际结果。
	if got := run(t, nil, body, "events", "verify", "--secret-file", file, "--timestamp", timestamp, "--signature", signature); got.code != ExitOK || !strings.Contains(got.stdout, body) {
		t.Fatalf("verify: %+v", got)
	}
	// got 是本次调用的实际结果。
	if got := run(t, map[string]string{EnvEventSecret: secret}, body+" ", "events", "verify", "--timestamp", timestamp, "--signature", signature); got.code != ExitFailure {
		t.Fatalf("tampered: %+v", got)
	}
	// got 是本次调用的实际结果。
	if got := run(t, nil, body, "events", "verify"); got.code != ExitUsage {
		t.Fatalf("no secret: %+v", got)
	}
	// got 是本次调用的实际结果。
	if got := run(t, nil, body, "events", "verify", "--secret-file", file+".missing"); got.code != ExitUsage {
		t.Fatalf("missing secret file: %+v", got)
	}
	// args 是触发帮助的写法。
	for _, args := range [][]string{nil, {"help"}, {"orders", "--help"}} {
		// got 是本次调用的实际结果。
		if got := run(t, nil, "", args...); got.code != ExitOK || !strings.Contains(got.stdout, "orders list") {
			t.Fatalf("help %v: %+v", args, got)
		}
	}
	// response 是不同包装形态的列表响应。
	for _, response := range []string{`[{"id":1,"n":{"x":1}}]`, `{"data":[{"id":1}]}`} {
		// server 是返回列表的服务。
		server, _ := newServer(t, http.StatusOK, response)
		// got 是本次调用的实际结果。
		if got := run(t, envFor(server), "", "accounts", "list", "--format", "table"); !strings.HasPrefix(got.stdout, "id\n1") {
			t.Fatalf("table: %q", got.stdout)
		}
	}
	// server 返回无法制表的响应。
	server, _ := newServer(t, http.StatusOK, `{"a":1}`)
	// got 是本次调用的实际结果。
	if got := run(t, envFor(server), "", "accounts", "list", "--format", "table"); got.stdout != "{\"a\":1}\n" {
		t.Fatalf("fallback: %q", got.stdout)
	}
}

// TestCommandsMatchOpenAPI 保证每条命令的方法、路径和查询参数都存在于唯一契约源。
func TestCommandsMatchOpenAPI(t *testing.T) {
	// document、err 是解析后的 OpenAPI 文档。
	document, err := openapi3.NewLoader().LoadFromFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// names 记录命令名防重复。
	names := map[string]bool{}
	// item 是当前命令定义。
	for _, item := range commands {
		if names[item.name] {
			t.Errorf("命令重复: %s", item.name)
		}
		names[item.name] = true
		// pathItem 是契约中的路径定义。
		pathItem := document.Paths.Value(item.path)
		if pathItem == nil || pathItem.GetOperation(item.method) == nil {
			t.Errorf("契约缺少 %s %s", item.method, item.path)
			continue
		}
		// declared 是契约声明的查询参数。
		declared := map[string]bool{}
		// parameter 是路径级与操作级参数。
		for _, parameter := range append(append(openapi3.Parameters{}, pathItem.Parameters...), pathItem.GetOperation(item.method).Parameters...) {
			if parameter.Value.In == openapi3.ParameterInQuery {
				declared[parameter.Value.Name] = true
			}
		}
		// name 是命令透传的查询参数。
		for _, name := range item.query {
			if !declared[name] {
				t.Errorf("%s: 契约未声明查询参数 %s", item.name, name)
			}
		}
	}
}

// TestSkillCommandListMatchesHelp 验证运营 Skill 的命令清单与实际帮助输出一致。
func TestSkillCommandListMatchesHelp(t *testing.T) {
	// document、err 是 Skill 命令参考。
	document, err := os.ReadFile("../../skills/ydxianyu-operator/references/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	// _、rest、found 定位首个文本代码块。
	_, rest, found := strings.Cut(string(document), "```text\n")
	// listed 是代码块内容。
	listed, _, closed := strings.Cut(rest, "\n```")
	if !found || !closed {
		t.Fatal("命令参考缺少文本代码块")
	}
	// output 捕获帮助输出。
	var output bytes.Buffer
	Run(context.Background(), []string{"help"}, Environment{Stdin: strings.NewReader(""), Stdout: &output, Stderr: &output, Getenv: func(string) string { return "" }})
	if strings.TrimSpace(listed) != strings.TrimSpace(output.String()) {
		t.Fatalf("命令参考与 help 输出不一致:\n%s", output.String())
	}
}

// TestVersionCommandIsLocal 验证版本命令只输出构建版本，不需要任何连接配置。
func TestVersionCommandIsLocal(t *testing.T) {
	// 每个用例给出注入版本与期望输出。
	for injected, want := range map[string]string{"1.2.3": "1.2.3", "": "dev"} {
		// stdout 收集命令输出。
		var stdout bytes.Buffer
		// code 是版本命令退出码。
		code := Run(context.Background(), []string{"version"}, Environment{
			Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: io.Discard,
			Getenv: func(string) string { return "" }, Version: injected,
		})
		if code != ExitOK || !strings.Contains(stdout.String(), `"`+want+`"`) {
			t.Fatalf("version 输出异常: code=%d out=%s", code, stdout.String())
		}
	}
}
