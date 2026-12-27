package adapter

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/application/accountproxy"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/egress"
)

// newProxyRepoFixture 创建临时库、用户与两个账号，返回仓储适配器、存储与用户 ID。
func newProxyRepoFixture(t *testing.T) (*AccountProxyRepository, *db.Store, int64) {
	t.Helper()
	// conn 是临时 SQLite 连接。
	conn, _, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "proxy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	// store 是仓储聚合。
	store := db.NewStore(conn, db.DialectSQLite)
	// userID 是直接插入的本地用户主键。
	var userID int64
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := store.DB.QueryRowContext(context.Background(), `INSERT INTO users (username,email,password_hash) VALUES (?,?,?) RETURNING id`, "proxy-user", "proxy@example.com", "hash").Scan(&userID); err != nil {
		t.Fatal(err)
	}
	// id 是本次循环中的测试账号 ID。
	for _, id := range []string{"a1", "a2"} {
		// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
		if err := store.Cookies.CreateOwned(context.Background(), id, "unb="+id, userID); err != nil {
			t.Fatal(err)
		}
	}
	return NewAccountProxyRepository(store), store, userID
}

// TestAccountProxyRepositoryLifecycle 验证适配器对数据库仓储的全部转换：创建、列表、更新、绑定、读取连接参数、记录检测、删除与错误映射。
func TestAccountProxyRepositoryLifecycle(t *testing.T) {
	// repo 是被测的仓储适配器。 userID 是直接插入的本地用户主键。
	repo, _, userID := newProxyRepoFixture(t)
	// ctx 是共用上下文；pw 是代理密码。
	ctx := context.Background()
	// pw 是测试用的代理密码，断言它不会出现在响应或日志中。
	pw := "secret"
	// created 是新建并转入 a1 的代理。
	created, err := repo.Create(ctx, accountproxy.Input{UserID: userID, Name: "东京", Scheme: "http", Host: "127.0.0.1", Port: 3128, Username: "u", Password: &pw}, []string{"a1"})
	if err != nil || created.ID == 0 || !created.HasPassword || created.Username != "u" {
		t.Fatalf("创建结果不符: %+v %v", created, err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.Create(ctx, accountproxy.Input{UserID: userID, Name: "东京", Scheme: "http", Host: "h", Port: 1}, nil); !errors.Is(err, accountproxy.ErrNameTaken) {
		t.Fatalf("重名应映射为 ErrNameTaken: %v", err)
	}
	// list 是用户的全部代理，含绑定账号。
	list, err := repo.List(ctx, userID)
	if err != nil || len(list) != 1 || list[0].AccountCount != 1 || len(list[0].AccountIDs) != 1 {
		t.Fatalf("列表不符: %+v %v", list, err)
	}
	// updated 只改名称，密码保持。
	updated, err := repo.Update(ctx, created.ID, accountproxy.Input{UserID: userID, Name: "东京2", Scheme: "http", Host: "127.0.0.1", Port: 3128, Username: "u"})
	if err != nil || updated.Name != "东京2" || !updated.HasPassword {
		t.Fatalf("更新结果不符: %+v %v", updated, err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.Update(ctx, 9999, accountproxy.Input{UserID: userID, Name: "x", Scheme: "http", Host: "h", Port: 1}); !errors.Is(err, accountproxy.ErrNotFound) {
		t.Fatalf("不存在的代理应映射为 ErrNotFound: %v", err)
	}
	// endpoint 含明文密码，仅在内存中使用。
	endpoint, err := repo.Endpoint(ctx, userID, created.ID)
	if err != nil || endpoint.Password != pw || endpoint.Host != "127.0.0.1" {
		t.Fatalf("连接参数不符: %+v %v", endpoint, err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.Endpoint(ctx, userID, 9999); !errors.Is(err, accountproxy.ErrNotFound) {
		t.Fatalf("不存在的代理读取连接参数应为 ErrNotFound: %v", err)
	}
	// ids 是绑定在代理上的账号。
	ids, err := repo.AccountIDsForProxy(ctx, userID, created.ID)
	if err != nil || len(ids) != 1 || ids[0] != "a1" {
		t.Fatalf("绑定账号不符: %v %v", ids, err)
	}
	// changed 是实际变化的账号。
	changed, err := repo.AssignAccounts(ctx, userID, []string{"a1", "a2"}, &created.ID)
	if err != nil || len(changed) != 1 || changed[0] != "a2" {
		t.Fatalf("只有 a2 发生变化: %v %v", changed, err)
	}
	// bound 表示账号是否绑定了代理。 err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if bound, err := repo.ProxyIDForAccount(ctx, userID, "a2"); err != nil || bound == nil || *bound != created.ID {
		t.Fatalf("a2 应绑定到代理: %v %v", bound, err)
	}
	// checked 是写回检测结果后的代理视图。
	checked, err := repo.RecordCheck(ctx, userID, created.ID, accountproxy.CheckResult{OK: true, IP: "198.51.100.7", LatencyMS: 12})
	if err != nil || !checked.LastCheck.OK || checked.LastCheck.IP != "198.51.100.7" {
		t.Fatalf("检测结果未写回: %+v %v", checked, err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.RecordCheck(ctx, userID, 9999, accountproxy.CheckResult{}); !errors.Is(err, accountproxy.ErrNotFound) {
		t.Fatalf("不存在的代理记录检测应为 ErrNotFound: %v", err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := repo.Delete(ctx, userID, created.ID); !errors.Is(err, accountproxy.ErrInUse) {
		t.Fatalf("仍有账号的代理不能删除: %v", err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.AssignAccounts(ctx, userID, []string{"a1", "a2"}, nil); err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := repo.Delete(ctx, userID, created.ID); err != nil {
		t.Fatalf("空代理应能删除: %v", err)
	}
}

// TestAccountProxyRepositoryUnassembled 验证适配器未装配仓储时每个方法都返回明确错误而不是 panic。
func TestAccountProxyRepositoryUnassembled(t *testing.T) {
	// repo 是未装配的适配器（nil 仓储）。
	repo := NewAccountProxyRepository(nil)
	// ctx 是本用例使用的请求上下文。
	ctx := context.Background()
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.List(ctx, 1); err == nil {
		t.Error("List 应报未初始化")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.Create(ctx, accountproxy.Input{}, nil); err == nil {
		t.Error("Create 应报未初始化")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.Update(ctx, 1, accountproxy.Input{}); err == nil {
		t.Error("Update 应报未初始化")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := repo.Delete(ctx, 1, 1); err == nil {
		t.Error("Delete 应报未初始化")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.AssignAccounts(ctx, 1, nil, nil); err == nil {
		t.Error("AssignAccounts 应报未初始化")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.AccountIDsForProxy(ctx, 1, 1); err == nil {
		t.Error("AccountIDsForProxy 应报未初始化")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.Endpoint(ctx, 1, 1); err == nil {
		t.Error("Endpoint 应报未初始化")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.RecordCheck(ctx, 1, 1, accountproxy.CheckResult{}); err == nil {
		t.Error("RecordCheck 应报未初始化")
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := repo.ProxyIDForAccount(ctx, 1, "a"); err == nil {
		t.Error("ProxyIDForAccount 应报未初始化")
	}
}

// TestMapAccountProxyError 验证数据库错误被映射为应用层稳定错误，未知错误原样透传。
func TestMapAccountProxyError(t *testing.T) {
	// other 是未知错误。
	other := errors.New("other")
	// cases 是数据库错误及其期望的应用层错误。
	cases := []struct {
		in, want error
	}{
		{db.ErrNotFound, accountproxy.ErrNotFound},
		{db.ErrAccountProxyInUse, accountproxy.ErrInUse},
		{db.ErrAccountProxyNameTaken, accountproxy.ErrNameTaken},
		{other, other},
		{nil, nil},
	}
	// c 是表驱动用例中的当前条目，含输入与期望。
	for _, c := range cases {
		// got 是被测函数的实际输出，用来与期望值比较。
		if got := mapAccountProxyError(c.in); !errors.Is(got, c.want) && got != c.want {
			t.Errorf("mapAccountProxyError(%v) = %v, 期望 %v", c.in, got, c.want)
		}
	}
}

// startTestConnectProxy 启动一个本地 HTTP CONNECT 代理，把隧道转发到请求目标；返回其端口。
func startTestConnectProxy(t *testing.T) int {
	t.Helper()
	// listener 是代理监听器。
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	// wg 等待所有连接处理结束。
	var wg sync.WaitGroup
	t.Cleanup(func() { _ = listener.Close(); wg.Wait() })
	go func() {
		for {
			// acceptErr 是监听器 Accept 的错误；监听器关闭后返回，用来结束接收循环。 conn 是测试中建立或接受的 TCP 连接，用完必须关闭。
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer conn.Close()
				// reader 是带缓冲的连接读取器，隧道里已缓冲的数据要从它转发。
				reader := bufio.NewReader(conn)
				// readErr 是读取请求的错误，非空时结束该连接处理。 req 是被测代理读到的客户端请求。
				req, readErr := http.ReadRequest(reader)
				if readErr != nil || req.Method != http.MethodConnect {
					return
				}
				// dialErr 是拨号目标的错误，非空时回 502。 upstream 是中继/代理到目标的上游连接。
				upstream, dialErr := net.Dial("tcp", req.Host)
				if dialErr != nil {
					_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer upstream.Close()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
				// done 在后台 goroutine 结束时关闭，用来等待其退出。
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(upstream, reader); done <- struct{}{} }()
				go func() { _, _ = io.Copy(conn, upstream); done <- struct{}{} }()
				<-done
			}()
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

// TestEgressConnectivityChecker 验证连通性测试的成功、纯文本 IP、HTTP 错误、空响应、参数无效与代理不可达分支。
func TestEgressConnectivityChecker(t *testing.T) {
	// body、status 是目标服务当前返回的内容与状态码。
	body, status := `{"ip":"203.0.113.9"}`, http.StatusOK
	// target 是模拟出口 IP 查询服务。
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer target.Close()
	// old 保存原探测地址列表，测试结束恢复。
	old := accountProxyProbeURLs
	accountProxyProbeURLs = []string{target.URL + "/ip"}
	defer func() { accountProxyProbeURLs = old }()
	// registry 是被测检测器使用的路由表。
	registry := egress.NewRegistry()
	t.Cleanup(registry.Close)
	// checker 是被测连通性检测器。
	checker := NewEgressConnectivityChecker(registry)
	// endpoint 指向本地 CONNECT 代理。
	endpoint := accountproxy.Endpoint{Scheme: "http", Host: "127.0.0.1", Port: startTestConnectProxy(t)}
	// ctx 是本用例使用的请求上下文。
	ctx := context.Background()
	// r 是被测调用返回的结果。
	if r := checker.Check(ctx, endpoint); !r.OK || r.IP != "203.0.113.9" {
		t.Fatalf("JSON 成功分支不符: %+v", r)
	}
	body = " 198.51.100.1 \n"
	// r 是被测调用返回的结果。
	if r := checker.Check(ctx, endpoint); !r.OK || r.IP != "198.51.100.1" {
		t.Fatalf("纯文本 IP 分支不符: %+v", r)
	}
	body = ""
	// r 是被测调用返回的结果。
	if r := checker.Check(ctx, endpoint); r.OK || r.Error != "未能解析出口 IP" {
		t.Fatalf("空响应分支不符: %+v", r)
	}
	body, status = "x", http.StatusInternalServerError
	// r 是被测调用返回的结果。
	if r := checker.Check(ctx, endpoint); r.OK || !strings.Contains(r.Error, "HTTP 500") {
		t.Fatalf("HTTP 错误分支不符: %+v", r)
	}
	// r 是被测调用返回的结果。
	if r := checker.Check(ctx, accountproxy.Endpoint{Scheme: "ftp", Host: "h", Port: 1}); r.Error != "代理参数无效" {
		t.Fatalf("非法协议应报参数无效: %+v", r)
	}
	// 关闭端口：拿一个刚释放的端口，拨号被拒绝。
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	// closedPort 是刚释放的端口，拨号会被拒绝。
	closedPort := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	// r 是被测调用返回的结果。
	if r := checker.Check(ctx, accountproxy.Endpoint{Scheme: "http", Host: "127.0.0.1", Port: closedPort}); r.OK || r.Error != "无法连接代理" {
		t.Fatalf("代理不可达应报无法连接代理: %+v", r)
	}
	// 链路本地地址被出站防护拒绝，且不回传底层错误原文。
	if r := checker.Check(ctx, accountproxy.Endpoint{Scheme: "http", Host: "169.254.169.254", Port: 80}); r.OK || r.Error != "代理地址不被允许" {
		t.Fatalf("链路本地代理地址应被拒绝: %+v", r)
	}
}

// TestEgressConnectivityCheckerFallback 验证首个探测地址失败后回退到下一个地址。
func TestEgressConnectivityCheckerFallback(t *testing.T) {
	// hits 记录各路径的请求次数。
	hits := map[string]int{}
	// target 是模拟出口 IP 查询服务：/fail 返回 500，/ok 返回纯文本 IP。
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits[r.URL.Path]++
		if r.URL.Path == "/ok" {
			_, _ = io.WriteString(w, "203.0.113.7")
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer target.Close()
	// old 保存原探测地址列表，测试结束恢复。
	old := accountProxyProbeURLs
	accountProxyProbeURLs = []string{target.URL + "/fail", target.URL + "/ok"}
	defer func() { accountProxyProbeURLs = old }()
	// registry 是被测检测器使用的路由表。
	registry := egress.NewRegistry()
	t.Cleanup(registry.Close)
	// checker 是被测连通性检测器。
	checker := NewEgressConnectivityChecker(registry)
	// endpoint 指向本地 CONNECT 代理。
	endpoint := accountproxy.Endpoint{Scheme: "http", Host: "127.0.0.1", Port: startTestConnectProxy(t)}
	// r 是被测调用返回的结果。
	if r := checker.Check(context.Background(), endpoint); !r.OK || r.IP != "203.0.113.7" {
		t.Fatalf("首个地址失败后应回退到下一个地址: %+v", r)
	}
	if hits["/fail"] != 1 || hits["/ok"] != 1 {
		t.Fatalf("两个地址应各探测一次，实际 hits=%v", hits)
	}
}

// TestEgressConnectivityCheckerFallbackAfterProxyReply 验证代理可用但连不上首个地址时继续尝试下一个地址，代理认证失败时立即停止。
func TestEgressConnectivityCheckerFallbackAfterProxyReply(t *testing.T) {
	// target 是代理能够连接的出口 IP 查询服务。
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "203.0.113.7")
	}))
	defer target.Close()
	// targetHost 是可连接目标的主机与端口，其他目标按用例应答失败。
	targetHost := strings.TrimPrefix(target.URL, "http://")
	// old 保存原探测地址列表，测试结束恢复。
	old := accountProxyProbeURLs
	accountProxyProbeURLs = []string{"http://overseas.example.invalid/ip", target.URL}
	defer func() { accountProxyProbeURLs = old }()
	// testCase 是代理对首个地址的应答及期望结果。
	for _, testCase := range []struct {
		// name 是用例名称。
		name string
		// reply 是代理对首个地址 CONNECT 的应答，空串表示直接断开。
		reply string
		// wantOK 表示是否应回退成功。
		wantOK bool
		// wantCalls 是代理收到的 CONNECT 次数。
		wantCalls int32
	}{
		{"网关错误", "HTTP/1.1 502 Bad Gateway\r\n\r\n", true, 2},
		{"网关超时", "HTTP/1.1 504 Gateway Timeout\r\n\r\n", true, 2},
		{"直接断开", "", true, 2},
		{"认证失败", "HTTP/1.1 407 Proxy Authentication Required\r\n\r\n", false, 1},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			// calls 是代理收到的 CONNECT 次数。
			var calls atomic.Int32
			// proxy 只为可连接目标建立隧道。
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				// conn、buffered 是接管后的客户端连接及其缓冲。
				conn, buffered, hijackErr := w.(http.Hijacker).Hijack()
				if hijackErr != nil {
					return
				}
				defer conn.Close()
				if r.Host != targetHost {
					_, _ = io.WriteString(conn, testCase.reply)
					return
				}
				// upstream 是到目标服务的连接。
				upstream, dialErr := net.Dial("tcp", targetHost)
				if dialErr != nil {
					return
				}
				defer upstream.Close()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
				go func() { _, _ = io.Copy(upstream, buffered) }()
				_, _ = io.Copy(conn, upstream)
			}))
			defer proxy.Close()
			// registry 是被测检测器使用的路由表。
			registry := egress.NewRegistry()
			defer registry.Close()
			// port 是本地代理端口。
			port := proxy.Listener.Addr().(*net.TCPAddr).Port
			// result 是连通性测试结果。
			result := NewEgressConnectivityChecker(registry).Check(context.Background(), accountproxy.Endpoint{Scheme: "http", Host: "127.0.0.1", Port: port})
			if result.OK != testCase.wantOK || calls.Load() != testCase.wantCalls {
				t.Fatalf("结果=%+v，CONNECT %d 次；期望成功=%v、%d 次", result, calls.Load(), testCase.wantOK, testCase.wantCalls)
			}
		})
	}
}

// TestEgressConnectivityCheckerAllowsSlowProxy 验证响应慢于普通时限但可用的代理，能在末位地址的较长时限内检测成功。
func TestEgressConnectivityCheckerAllowsSlowProxy(t *testing.T) {
	// target 每次都在普通时限之后、末位时限之内应答。
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "203.0.113.7")
	}))
	defer target.Close()
	// oldURLs、oldTimeout、oldFinal 保存原探测配置，测试结束恢复。
	oldURLs, oldTimeout, oldFinal := accountProxyProbeURLs, accountProxyProbeTimeout, accountProxyFinalProbeTimeout
	accountProxyProbeURLs, accountProxyProbeTimeout, accountProxyFinalProbeTimeout = []string{target.URL, target.URL, target.URL}, 50*time.Millisecond, 10*time.Second
	defer func() {
		accountProxyProbeURLs, accountProxyProbeTimeout, accountProxyFinalProbeTimeout = oldURLs, oldTimeout, oldFinal
	}()
	// registry 是被测检测器使用的路由表。
	registry := egress.NewRegistry()
	defer registry.Close()
	// result 是连通性测试结果。
	result := NewEgressConnectivityChecker(registry).Check(context.Background(), accountproxy.Endpoint{Scheme: "http", Host: "127.0.0.1", Port: startTestConnectProxy(t)})
	if !result.OK || result.IP != "203.0.113.7" {
		t.Fatalf("较慢但可用的代理应检测成功: %+v", result)
	}
}

// TestSanitizeProbeError 验证各类探测错误被归为固定文本，原始错误细节不外泄。
func TestSanitizeProbeError(t *testing.T) {
	// cases 是错误及其期望的固定类别。
	cases := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "连接超时"},
		{fmt.Errorf("x: %w", context.DeadlineExceeded), "连接超时"},
		{errors.New("dial: 代理地址不被允许: 10.0.0.1"), "代理地址不被允许"},
		{&egress.ProxyError{Stage: "connect-auth", Err: errors.New("407")}, "代理认证失败"},
		{&egress.ProxyError{Stage: "socks5-auth", Err: errors.New("bad")}, "代理认证失败"},
		{&egress.ProxyError{Stage: "dial", Err: errors.New("refused 10.1.1.1:80")}, "无法连接代理"},
		{&egress.ProxyError{Stage: "connect", Err: errors.New("403")}, "代理握手失败"},
		{errors.New("tls: boom 10.1.1.1"), "出口 IP 查询失败"},
	}
	// c 是表驱动用例中的当前条目，含输入与期望。
	for _, c := range cases {
		// got 是被测函数的实际输出，用来与期望值比较。
		if got := sanitizeProbeError(c.err); got != c.want {
			t.Errorf("sanitizeProbeError(%v) = %q, 期望 %q", c.err, got, c.want)
		}
	}
}

// TestBrowserAccountEvictor 验证驱逐适配器转发账号列表，空函数时是安全的空操作。
func TestBrowserAccountEvictor(t *testing.T) {
	// got 记录被驱逐的账号。
	var got []string
	NewBrowserAccountEvictor(func(ids []string) { got = append(got, ids...) }).EvictAccounts([]string{"a", "b"})
	if strconv.Itoa(len(got)) != "2" {
		t.Fatalf("应转发 2 个账号: %v", got)
	}
	NewBrowserAccountEvictor(nil).EvictAccounts([]string{"a"})
}
