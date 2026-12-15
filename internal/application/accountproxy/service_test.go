package accountproxy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// fakeRepo 是内存仓储，记录调用顺序到共享事件日志。
type fakeRepo struct {
	// events 是跨组件共享的事件日志，用于断言“写库 → 刷新 → 驱逐 → 重启”的顺序。
	events *[]string
	// keepEndpoint 为 true 时 Update 不改变连接参数，模拟只改名称。
	keepEndpoint bool
	// assignChanged 是 AssignAccounts 返回的变化账号。
	assignChanged []string
	// proxyAccounts 是 AccountIDsForProxy 返回的账号。
	proxyAccounts []string
	// idsErr 非空时 AccountIDsForProxy 返回该错误，模拟更新后无法确定受影响账号。
	idsErr error
	// err 非空时所有写操作返回该错误。
	err error
	// endpoint 是 Endpoint 返回的连接参数。
	endpoint Endpoint
}

// record 追加事件。
func (f *fakeRepo) record(name string) { *f.events = append(*f.events, name) }

// List 返回固定的单个代理。
func (f *fakeRepo) List(context.Context, int64) ([]Proxy, error) { return []Proxy{{ID: 1}}, nil }

// Create 记录创建调用并回显输入参数构成的代理。
func (f *fakeRepo) Create(_ context.Context, in Input, _ []string) (Proxy, error) {
	f.record("repo.create")
	return Proxy{ID: 7, Name: in.Name}, f.err
}

// Update 记录更新调用并回显输入参数构成的代理。
func (f *fakeRepo) Update(_ context.Context, id int64, in Input) (Proxy, error) {
	f.record("repo.update")
	if !f.keepEndpoint {
		f.endpoint.Host += "x" // 模拟连接参数发生变化
	}
	return Proxy{ID: id, Name: in.Name}, f.err
}

// Delete 记录删除调用并返回预置错误。
func (f *fakeRepo) Delete(context.Context, int64, int64) error { f.record("repo.delete"); return f.err }

// AssignAccounts 记录转移调用并返回预置的“实际变化账号”。
func (f *fakeRepo) AssignAccounts(context.Context, int64, []string, *int64) ([]string, error) {
	f.record("repo.assign")
	return f.assignChanged, f.err
}

// AccountIDsForProxy 返回预置的绑定账号列表。
func (f *fakeRepo) AccountIDsForProxy(context.Context, int64, int64) ([]string, error) {
	return f.proxyAccounts, f.idsErr
}

// ProxyIDForAccount 固定返回代理 7，并带出预置错误。
func (f *fakeRepo) ProxyIDForAccount(context.Context, int64, string) (*int64, error) {
	// id 保存 int64 的返回值。
	id := int64(7)
	return &id, f.err
}

// Endpoint 返回预置的连接参数与错误。
func (f *fakeRepo) Endpoint(context.Context, int64, int64) (Endpoint, error) {
	return f.endpoint, f.err
}

// RecordCheck 记录检测结果写回并返回带该结果的代理。
func (f *fakeRepo) RecordCheck(_ context.Context, _, id int64, c CheckResult) (Proxy, error) {
	f.record("repo.check")
	return Proxy{ID: id, LastCheck: c}, nil
}

// fakeRoutes 记录刷新、隔离并可注入失败。
type fakeRoutes struct {
	events *[]string
	err    error
	// blocked 记录被隔离的账号。
	blocked []string
}

// Hold 记录窗口隔离的账号（计入 blocked 便于断言）。
func (f *fakeRoutes) Hold(ids []string, _ time.Duration) {
	*f.events = append(*f.events, "hold")
	f.blocked = append(f.blocked, ids...)
}

// Release 记录解除窗口隔离。
func (f *fakeRoutes) Release([]string) { *f.events = append(*f.events, "release") }

// Block 记录被隔离的账号。
func (f *fakeRoutes) Block(ids []string, _ string) {
	*f.events = append(*f.events, "block")
	f.blocked = append(f.blocked, ids...)
}

// Reload 记录路由刷新并返回预置错误。
func (f *fakeRoutes) Reload(context.Context) error {
	*f.events = append(*f.events, "reload")
	return f.err
}

// fakeBrowsers 记录被驱逐账号。
type fakeBrowsers struct {
	events *[]string
	ids    []string
}

// EvictAccounts 记录被驱逐的账号。
func (f *fakeBrowsers) EvictAccounts(ids []string) {
	*f.events = append(*f.events, "evict")
	f.ids = ids
}

// fakeRestarter 记录重启并可让指定账号失败。
type fakeRestarter struct {
	events *[]string
	fail   map[string]bool
	// hook 在每次重启开始时调用，用于测试重启期间的锁状态；可为空。
	hook func()
	// err 非空时所有重启都返回该错误，用于测试连续失败的熔断。
	err error
}

// RestartEnabled 记录被重启的账号并返回该账号预置的失败。
func (f *fakeRestarter) RestartEnabled(_ context.Context, _ int64, id string) error {
	*f.events = append(*f.events, "restart:"+id)
	if f.err != nil {
		return f.err
	}
	if f.hook != nil {
		f.hook()
	}
	if f.fail[id] {
		return errors.New("重启失败")
	}
	return nil
}

// fakeChecker 返回固定探测结果。
type fakeChecker struct{ got Endpoint }

// Check 记录被检测的端点并返回预置结果，不发起网络请求。
func (f *fakeChecker) Check(_ context.Context, e Endpoint) CheckResult {
	f.got = e
	return CheckResult{OK: true, IP: "1.2.3.4", LatencyMS: 12}
}

// newTestService 组装带事件日志的服务。
func newTestService(t *testing.T) (*Service, *fakeRepo, *fakeRoutes, *fakeBrowsers, *fakeRestarter, *fakeChecker, *[]string) {
	t.Helper()
	// events 是构造出的 []string 值，供后续调用与断言使用。
	events := &[]string{}
	// repo 是构造出的 fakeRepo 值，供后续调用与断言使用。
	repo := &fakeRepo{events: events}
	// routes 是构造出的 fakeRoutes 值，供后续调用与断言使用。
	routes := &fakeRoutes{events: events}
	// browsers 是构造出的 fakeBrowsers 值，供后续调用与断言使用。
	browsers := &fakeBrowsers{events: events}
	// restarter 是构造出的 fakeRestarter 值，供后续调用与断言使用。
	restarter := &fakeRestarter{events: events, fail: map[string]bool{}}
	// checker 是构造出的 fakeChecker 值，供后续调用与断言使用。
	checker := &fakeChecker{}
	// svc 保存 NewService 的返回值；err 保存其失败原因，非空表示 NewService 调用失败。
	svc, err := NewService(repo, routes, browsers, restarter, checker)
	if err != nil {
		t.Fatal(err)
	}
	return svc, repo, routes, browsers, restarter, checker, events
}

// validInput 返回合法的代理输入。
func validInput() Input {
	return Input{UserID: 1, Name: "日本", Scheme: "socks5", Host: "10.0.0.1", Port: 1080}
}

// TestNewServiceRequiresDependencies 验证必需依赖缺失时构造失败。
func TestNewServiceRequiresDependencies(t *testing.T) {
	// err 保存其失败原因，非空表示 NewService 调用失败。
	if _, err := NewService(nil, &fakeRoutes{}, nil, nil, &fakeChecker{}); err == nil {
		t.Fatal("缺少仓储应失败")
	}
	// err 保存其失败原因，非空表示 NewService 调用失败。
	if _, err := NewService(&fakeRepo{}, nil, nil, nil, &fakeChecker{}); err == nil {
		t.Fatal("缺少路由刷新器应失败")
	}
	// err 保存其失败原因，非空表示 NewService 调用失败。
	if _, err := NewService(&fakeRepo{}, &fakeRoutes{}, nil, nil, nil); err == nil {
		t.Fatal("缺少探测器应失败")
	}
}

// TestAssignOrdersReloadEvictRestart 验证转移的执行顺序，并且只重启实际变化的账号。
func TestAssignOrdersReloadEvictRestart(t *testing.T) {
	// browsers、events、repo、svc 保存 newTestService 的返回值。
	svc, repo, _, browsers, _, _, events := newTestService(t)
	repo.assignChanged = []string{"a2", "a3"}
	// proxyID 保存 int64 的返回值。
	proxyID := int64(7)
	// result 保存 svc.Assign 的返回值；err 保存其失败原因，非空表示 svc.Assign 调用失败。
	result, err := svc.Assign(context.Background(), 1, []string{"a1", "a2", "a3"}, &proxyID)
	if err != nil {
		t.Fatal(err)
	}
	// got 保存 strings.Join 的返回值。
	if got := strings.Join(*events, ","); got != "repo.assign,reload,evict,restart:a2,restart:a3" {
		t.Fatalf("执行顺序不符: %s", got)
	}
	if len(result.Affected) != 2 || len(browsers.ids) != 2 || len(result.RestartFailures) != 0 {
		t.Fatalf("结果不符: %+v %v", result, browsers.ids)
	}
}

// TestAssignReportsRestartFailuresAndContinues 验证单个账号重启失败不会阻止其余账号，并在结果中逐个报告。
func TestAssignReportsRestartFailuresAndContinues(t *testing.T) {
	// events、repo、restarter、svc 保存 newTestService 的返回值。
	svc, repo, _, _, restarter, _, events := newTestService(t)
	repo.assignChanged = []string{"a1", "a2"}
	restarter.fail["a1"] = true
	// result 保存 svc.Assign 的返回值；err 保存其失败原因，非空表示 svc.Assign 调用失败。
	result, err := svc.Assign(context.Background(), 1, []string{"a1", "a2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.RestartFailures) != 1 || result.RestartFailures[0].AccountID != "a1" {
		t.Fatalf("应只报告 a1 失败: %+v", result.RestartFailures)
	}
	if !strings.Contains(strings.Join(*events, ","), "restart:a2") {
		t.Fatal("a1 失败后仍应重启 a2")
	}
}

// TestRouteReloadFailureBlocksAndReportsPending 验证路由刷新失败时受影响账号被隔离、结果带 RoutesPending 且不返回错误（变更已提交）。
func TestRouteReloadFailureBlocksAndReportsPending(t *testing.T) {
	// events、repo、routes、svc 保存 newTestService 的返回值。
	svc, repo, routes, _, _, _, events := newTestService(t)
	repo.assignChanged = []string{"a1"}
	routes.err = errors.New("db down")
	// result、err 是转移结果与错误；已提交的变更不应报错。
	result, err := svc.Assign(context.Background(), 1, []string{"a1"}, nil)
	if err != nil || !result.RoutesPending {
		t.Fatalf("刷新失败应返回 RoutesPending 而非错误: %+v %v", result, err)
	}
	if len(routes.blocked) != 1 || routes.blocked[0] != "a1" {
		t.Fatalf("受影响账号必须被隔离: %v", routes.blocked)
	}
	// 隔离发生在重启之前，重启后的连接不会使用过期路由直连。
	if got := strings.Join(*events, ","); got != "repo.assign,reload,block,evict,restart:a1" {
		t.Fatalf("顺序不符: %s", got)
	}
}

// TestBindFailureKeepsAccountBlocked 验证扫码绑定的路由刷新失败时账号保持隔离并返回错误；BlockAccount 立即隔离。
func TestBindFailureKeepsAccountBlocked(t *testing.T) {
	// repo 是仓储替身，记录调用并返回预置结果。 routes 是路由刷新替身，记录刷新与隔离调用并可注入失败。 svc 是被测的账号代理应用服务，依赖均为测试替身。
	svc, repo, routes, _, _, _, _ := newTestService(t)
	svc.BlockAccount("acc")
	if len(routes.blocked) != 1 || routes.blocked[0] != "acc" {
		t.Fatalf("BlockAccount 应隔离账号: %v", routes.blocked)
	}
	repo.assignChanged = []string{"acc"}
	routes.err = errors.New("db down")
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := svc.Bind(context.Background(), 1, "acc", nil); err == nil {
		t.Fatal("路由刷新失败应返回错误")
	}
	if len(routes.blocked) != 2 {
		t.Fatalf("绑定失败后账号必须保持隔离: %v", routes.blocked)
	}
}

// TestRestartRunsOutsideLock 验证账号重启在锁外进行：重启期间其他变更可以获得锁。
func TestRestartRunsOutsideLock(t *testing.T) {
	// repo 是仓储替身，记录调用并返回预置结果。 restarter 是账号重启替身，可注入失败与阻塞钩子。 svc 是被测的账号代理应用服务，依赖均为测试替身。
	svc, repo, _, _, restarter, _, _ := newTestService(t)
	repo.assignChanged = []string{"a1"}
	// entered 在重启开始时关闭；release 放行重启；locked 记录重启期间能否拿到锁。
	entered, release := make(chan struct{}), make(chan struct{})
	restarter.hook = func() {
		close(entered)
		<-release
	}
	// done 在后台 goroutine 结束时关闭，用于等待其退出。
	done := make(chan struct{})
	go func() {
		_, _ = svc.Assign(context.Background(), 1, []string{"a1"}, nil)
		close(done)
	}()
	<-entered
	// 重启尚未结束时，另一个会改变路由的操作应不被阻塞。
	acquired := make(chan struct{})
	go func() {
		// 轮询 TryLock：重启期间锁必须是空闲的，能拿到即证明重启没有持锁。
		for !svc.mu.TryLock() {
			time.Sleep(time.Millisecond)
		}
		svc.mu.Unlock()
		close(acquired)
	}()
	select {
	case <-acquired:
	case <-time.After(2 * time.Second):
		t.Fatal("重启期间不应持有 Service.mu")
	}
	close(release)
	<-done
}

// errRepoWrite 是测试用的任意仓储写入错误，用于验证仓储错误被原样透传。
var errRepoWrite = errors.New("仓储写入失败")

// TestAssignValidationAndRepositoryErrors 验证空列表、超量与仓储错误透传。
func TestAssignValidationAndRepositoryErrors(t *testing.T) {
	// events、repo、svc 保存 newTestService 的返回值。
	svc, repo, _, _, _, _, events := newTestService(t)
	// err 保存其失败原因，非空表示 svc.Assign 调用失败。
	if _, err := svc.Assign(context.Background(), 1, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("空列表应无效: %v", err)
	}
	// many 保存 make 的返回值。
	many := make([]string, maxBatchAccounts+1)
	// err 保存其失败原因，非空表示 svc.Assign 调用失败。
	if _, err := svc.Assign(context.Background(), 1, many, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("超量应无效: %v", err)
	}
	repo.err = errRepoWrite
	// err 保存其失败原因，非空表示 svc.Assign 调用失败。
	if _, err := svc.Assign(context.Background(), 1, []string{"x"}, nil); !errors.Is(err, errRepoWrite) {
		t.Fatalf("仓储错误应透传: %v", err)
	}
	if strings.Contains(strings.Join(*events, ","), "reload") {
		t.Fatal("写库失败不应刷新路由")
	}
}

// TestCreateUpdateDelete 覆盖创建（转入账号）、更新（重启绑定账号）、删除（仅刷新路由）。
func TestCreateUpdateDelete(t *testing.T) {
	// events、repo、svc 保存 newTestService 的返回值。
	svc, repo, _, _, _, _, events := newTestService(t)
	// ctx 保存 context.Background 的返回值。
	ctx := context.Background()
	// proxy、result 保存 svc.Create 的返回值；err 保存其失败原因，非空表示 svc.Create 调用失败。
	proxy, result, err := svc.Create(ctx, validInput(), []string{"a1"})
	if err != nil || proxy.ID != 7 || len(result.Affected) != 1 {
		t.Fatalf("创建结果不符: %+v %+v %v", proxy, result, err)
	}
	// got 保存 strings.Join 的返回值。
	if got := strings.Join(*events, ","); got != "repo.create,reload,evict,restart:a1" {
		t.Fatalf("创建顺序不符: %s", got)
	}
	*events = nil
	repo.proxyAccounts = []string{"a1", "a2"}
	if _, result, err = svc.Update(ctx, 7, validInput()); err != nil || len(result.Affected) != 2 {
		t.Fatalf("更新应重启全部绑定账号: %+v %v", result, err)
	}
	*events = nil
	// 只改名称（连接参数不变）时不重启任何账号。
	repo.keepEndpoint = true
	if _, result, err = svc.Update(ctx, 7, validInput()); err != nil || len(result.Affected) != 0 {
		t.Fatalf("连接参数未变不应重启账号: %+v %v", result, err)
	}
	repo.keepEndpoint = false
	*events = nil
	// err 保存其失败原因，非空表示 svc.Delete 调用失败。
	if err := svc.Delete(ctx, 1, 7); err != nil {
		t.Fatal(err)
	}
	// got 保存 strings.Join 的返回值。
	if got := strings.Join(*events, ","); got != "repo.delete,reload" {
		t.Fatalf("删除只应刷新路由: %s", got)
	}
	repo.err = ErrInUse
	// err 保存其失败原因，非空表示 svc.Delete 调用失败。
	if err := svc.Delete(ctx, 1, 7); !errors.Is(err, ErrInUse) {
		t.Fatalf("有账号时删除应返回 ErrInUse: %v", err)
	}
	repo.err = ErrNameTaken
	// err 保存其失败原因，非空表示 svc.Create 调用失败。
	if _, _, err := svc.Create(ctx, validInput(), nil); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("重名应透传: %v", err)
	}
	// err 保存其失败原因，非空表示 svc.Update 调用失败。
	if _, _, err := svc.Update(ctx, 7, validInput()); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("更新重名应透传: %v", err)
	}
	// err 保存其失败原因，非空表示 svc.Create 调用失败。
	if _, _, err := svc.Create(ctx, validInput(), make([]string, maxBatchAccounts+1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("超量转入应无效: %v", err)
	}
}

// TestOptionalCollaboratorsMayBeNil 验证未装配浏览器与运行时时仍能完成变更。
func TestOptionalCollaboratorsMayBeNil(t *testing.T) {
	// events 是构造出的 []string 值，供后续调用与断言使用。
	events := &[]string{}
	// repo 是构造出的 fakeRepo 值，供后续调用与断言使用。
	repo := &fakeRepo{events: events, assignChanged: []string{"a1"}}
	// svc 保存 NewService 的返回值；err 保存其失败原因，非空表示 NewService 调用失败。
	svc, err := NewService(repo, &fakeRoutes{events: events}, nil, nil, &fakeChecker{})
	if err != nil {
		t.Fatal(err)
	}
	// result 保存 svc.Assign 的返回值；err 保存其失败原因，非空表示 svc.Assign 调用失败。
	if result, err := svc.Assign(context.Background(), 1, []string{"a1"}, nil); err != nil || len(result.Affected) != 1 {
		t.Fatalf("可选依赖缺失时应成功: %+v %v", result, err)
	}
}

// TestTestStoresResult 验证连通性测试把结果写回，并把含密码的端点只交给探测器。
func TestTestStoresResult(t *testing.T) {
	// checker、events、repo、svc 保存 newTestService 的返回值。
	svc, repo, _, _, _, checker, events := newTestService(t)
	repo.endpoint = Endpoint{Scheme: "http", Host: "h", Port: 1, Username: "u", Password: "pw"}
	// proxy 保存 svc.Test 的返回值；err 保存其失败原因，非空表示 svc.Test 调用失败。
	proxy, err := svc.Test(context.Background(), 1, 7)
	if err != nil || !proxy.LastCheck.OK || proxy.LastCheck.IP != "1.2.3.4" {
		t.Fatalf("结果不符: %+v %v", proxy, err)
	}
	if checker.got.Password != "pw" || strings.Join(*events, ",") != "repo.check" {
		t.Fatalf("探测参数或事件不符: %+v %v", checker.got, *events)
	}
	repo.err = ErrNotFound
	// err 保存其失败原因，非空表示 svc.Test 调用失败。
	if _, err := svc.Test(context.Background(), 1, 7); !errors.Is(err, ErrNotFound) {
		t.Fatalf("代理不存在应透传: %v", err)
	}
	// list 保存 svc.List 的返回值；err 保存其失败原因，非空表示 svc.List 调用失败。
	if list, err := svc.List(context.Background(), 1); err != nil || len(list) != 1 {
		t.Fatalf("列表不符: %v %v", list, err)
	}
}

// TestValidateInput 覆盖输入校验的各分支。
func TestValidateInput(t *testing.T) {
	// pw 是用于断言“不泄露密码”的明文口令样本。
	pw := "x"
	// long 保存 strings.Repeat 的返回值。
	long := strings.Repeat("a", 256)
	// cases 保存 func 的返回值。
	cases := map[string]func(*Input){
		"空名称":     func(i *Input) { i.Name = "  " },
		"名称过长":    func(i *Input) { i.Name = strings.Repeat("名", 65) },
		"协议":      func(i *Input) { i.Scheme = "ftp" },
		"空主机":     func(i *Input) { i.Host = "" },
		"非法主机":    func(i *Input) { i.Host = "a/b" },
		"主机含端口":   func(i *Input) { i.Host = "a.com:80" },
		"端口小":     func(i *Input) { i.Port = 0 },
		"端口大":     func(i *Input) { i.Port = 65536 },
		"用户名过长":   func(i *Input) { i.Username = long },
		"密码过长":    func(i *Input) { i.Password = &long },
		"同时设置并清空": func(i *Input) { i.Password = &pw; i.ClearPassword = true; i.Username = "u" },
		"密码无用户":   func(i *Input) { i.Password = &pw },
		"云元数据地址":  func(i *Input) { i.Host = "169.254.169.254" },
		"链路本地 v6": func(i *Input) { i.Host = "fe80::1" },
		"未指定地址":   func(i *Input) { i.Host = "0.0.0.0" },
		"组播地址":    func(i *Input) { i.Host = "224.0.0.1" },
	}
	// mutate、name 是遍历 cases 时的当前元素，只在本次循环体内使用。
	for name, mutate := range cases {
		// input 保存 validInput 的返回值。
		input := validInput()
		mutate(&input)
		// err 保存其失败原因，非空表示 validateInput 调用失败。
		if err := validateInput(input, true); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: 期望 ErrInvalid, 得到 %v", name, err)
		}
	}
	// ok 保存 validInput 的返回值。
	ok := validInput()
	ok.Host = "2001:db8::1"
	// err 保存其失败原因，非空表示 validateInput 调用失败。
	if err := validateInput(ok, true); err != nil {
		t.Errorf("IPv6 字面量应合法: %v", err)
	}
	// 回环与局域网字面量在保存时仍合法（本机 Clash 等常见用法），是否允许由拨号时的“仅公网”开关决定。
	for _, host := range []string{"127.0.0.1", "192.168.1.10", "10.0.0.2"} {
		// lan 是主机替换为回环或局域网字面量的合法输入。
		lan := validInput()
		lan.Host = host
		// err 是校验该局域网主机输入的结果，应为空。
		if err := validateInput(lan, true); err != nil {
			t.Errorf("%s 应合法: %v", host, err)
		}
	}
	// 更新时允许“只改密码、不带用户名”的组合由仓储层按已有用户名判断。
	update := validInput()
	update.Password = &pw
	// err 保存其失败原因，非空表示 validateInput 调用失败。
	if err := validateInput(update, false); err != nil {
		t.Errorf("更新不应强制用户名: %v", err)
	}
}

// TestBindDoesNotRestart 验证 Bind 只写库、刷新路由并驱逐浏览器，不重启账号；路由失败时返回错误。
func TestBindDoesNotRestart(t *testing.T) {
	// events、repo、routes、svc 保存 newTestService 的返回值。
	svc, repo, routes, _, _, _, events := newTestService(t)
	repo.assignChanged = []string{"a1"}
	// proxyID 保存 int64 的返回值。
	proxyID := int64(7)
	// err 保存其失败原因，非空表示 svc.Bind 调用失败。
	if err := svc.Bind(context.Background(), 1, "a1", &proxyID); err != nil {
		t.Fatal(err)
	}
	// got 保存 strings.Join 的返回值。
	if got := strings.Join(*events, ","); got != "repo.assign,release,reload,evict" {
		t.Fatalf("Bind 不应重启账号: %s", got)
	}
	*events = nil
	repo.assignChanged = nil
	// err 保存其失败原因，非空表示 svc.Bind 调用失败。
	if err := svc.Bind(context.Background(), 1, "a1", &proxyID); err != nil || strings.Contains(strings.Join(*events, ","), "evict") {
		t.Fatalf("没有变化时不应驱逐: %v %v", err, *events)
	}
	routes.err = errors.New("db down")
	// err 保存其失败原因，非空表示 svc.Bind 调用失败。
	if err := svc.Bind(context.Background(), 1, "a1", nil); err == nil {
		t.Fatal("路由刷新失败应返回错误")
	}
	repo.err = errRepoWrite
	// err 保存其失败原因，非空表示 svc.Bind 调用失败。
	if err := svc.Bind(context.Background(), 1, "a1", nil); !errors.Is(err, errRepoWrite) {
		t.Fatalf("仓储错误应透传: %v", err)
	}
}

// TestEndpointAndProxyIDPassThrough 验证端点与账号绑定查询直接透传仓储结果。
func TestEndpointAndProxyIDPassThrough(t *testing.T) {
	// repo、svc 保存 newTestService 的返回值。
	svc, repo, _, _, _, _, _ := newTestService(t)
	repo.endpoint = Endpoint{Host: "h"}
	// got 保存 svc.Endpoint 的返回值；err 保存其失败原因，非空表示 svc.Endpoint 调用失败。
	if got, err := svc.Endpoint(context.Background(), 1, 7); err != nil || got.Host != "h" {
		t.Fatalf("Endpoint 不符: %+v %v", got, err)
	}
	// id 保存 svc.ProxyIDForAccount 的返回值；err 保存其失败原因，非空表示 svc.ProxyIDForAccount 调用失败。
	if id, err := svc.ProxyIDForAccount(context.Background(), 1, "a1"); err != nil || id == nil || *id != 7 {
		t.Fatalf("ProxyIDForAccount 不符: %v %v", id, err)
	}
}

// TestApplyChangeRestartCapAndAbort 验证批量重启有数量上限、连续失败即停止，超出部分被报告为未重启。
func TestApplyChangeRestartCapAndAbort(t *testing.T) {
	// old 保存原间隔，测试结束恢复；这里去掉间隔以加快用例。
	old := restartInterval
	restartInterval = 0
	defer func() { restartInterval = old }()
	// ids 是 25 个受影响账号，超过单次上限 20。
	ids := make([]string, 25)
	// i 是账号序号，用来生成 a0…a24 的测试账号 ID。
	for i := range ids {
		ids[i] = fmt.Sprintf("a%d", i)
	}
	// events 是共享事件日志。
	events := &[]string{}
	// restarter 记录实际被重启的账号。
	restarter := &fakeRestarter{events: events}
	// err 是构造服务的错误，依赖齐全时应为空。 svc 是被测代理服务，重启替身可注入失败。
	svc, err := NewService(&fakeRepo{events: events}, &fakeRoutes{events: events}, nil, restarter, &fakeChecker{})
	if err != nil {
		t.Fatal(err)
	}
	// result 是 applyChange 的结果。
	result := svc.applyChange(context.Background(), 1, ids)
	// got 是事件日志中出现“restart:”的次数，即实际被重启的账号数。
	if got := strings.Count(strings.Join(*events, ","), "restart:"); got != maxRestartsPerChange {
		t.Fatalf("应只重启 %d 个账号，实际 %d", maxRestartsPerChange, got)
	}
	if len(result.RestartFailures) != 5 {
		t.Fatalf("超出上限的 5 个账号应报告未重启: %+v", result.RestartFailures)
	}
	// 连续失败：全部重启失败时，第 4 个账号起不再请求。
	*events = nil
	restarter.err = errors.New("boom")
	result = svc.applyChange(context.Background(), 1, ids[:10])
	// got 是连续失败场景下实际发起重启的次数，应等于熔断阈值。
	if got := strings.Count(strings.Join(*events, ","), "restart:"); got != maxConsecutiveRestartFailures {
		t.Fatalf("连续失败应在 %d 次后停止，实际 %d", maxConsecutiveRestartFailures, got)
	}
	if len(result.RestartFailures) != 10 {
		t.Fatalf("10 个账号都应出现在失败列表: %d", len(result.RestartFailures))
	}
}

// TestMain 把批量重启间隔缩短为 0，避免多账号用例按生产间隔等待。
func TestMain(m *testing.M) {
	restartInterval = 0
	os.Exit(m.Run())
}

// TestWriteFailuresDoNotReloadOrRestart 验证仓储写入失败时原样返回错误，且不刷新路由、不重启账号。
func TestWriteFailuresDoNotReloadOrRestart(t *testing.T) {
	// boom 是仓储写入错误。
	boom := errors.New("db down")
	// events 是共享事件日志。
	events := &[]string{}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 svc 是被测的账号代理应用服务，依赖均为测试替身。
	svc, err := NewService(&fakeRepo{events: events, err: boom}, &fakeRoutes{events: events}, nil, &fakeRestarter{events: events}, &fakeChecker{})
	if err != nil {
		t.Fatal(err)
	}
	// ctx 是本用例使用的请求上下文。
	ctx := context.Background()
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, _, err := svc.Create(ctx, validInput(), nil); !errors.Is(err, boom) {
		t.Fatalf("Create 应透传仓储错误: %v", err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, _, err := svc.Update(ctx, 7, validInput()); !errors.Is(err, boom) {
		t.Fatalf("Update 应透传仓储错误: %v", err)
	}
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := strings.Join(*events, ","); strings.Contains(got, "reload") || strings.Contains(got, "restart") {
		t.Fatalf("写入失败后不得刷新或重启: %s", got)
	}
}

// TestUpdateWithoutAffectedAccountsLookupReportsPending 验证参数已保存但查不到受影响账号时仍刷新路由并提示路由待确认，不报错。
func TestUpdateWithoutAffectedAccountsLookupReportsPending(t *testing.T) {
	// events 是跨替身共享的事件日志，用来断言调用顺序。
	events := &[]string{}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 svc 是被测的账号代理应用服务，依赖均为测试替身。
	svc, err := NewService(&fakeRepo{events: events, idsErr: errors.New("lookup failed")}, &fakeRoutes{events: events}, nil, &fakeRestarter{events: events}, &fakeChecker{})
	if err != nil {
		t.Fatal(err)
	}
	// result 是更新结果。
	_, result, err := svc.Update(context.Background(), 7, validInput())
	if err != nil || !result.RoutesPending {
		t.Fatalf("应提示路由待确认且不报错: %+v %v", result, err)
	}
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := strings.Join(*events, ","); !strings.Contains(got, "reload") || strings.Contains(got, "restart") {
		t.Fatalf("应刷新路由但不重启账号: %s", got)
	}
}

// TestReleaseAccount 验证解除扫码窗口隔离后刷新路由；刷新失败时转为后台重试的普通隔离。
func TestReleaseAccount(t *testing.T) {
	// events 是跨替身共享的事件日志，用来断言调用顺序。
	events := &[]string{}
	// routes 是路由刷新替身，记录刷新与隔离调用。
	routes := &fakeRoutes{events: events}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 svc 是被测的账号代理应用服务，依赖均为测试替身。
	svc, err := NewService(&fakeRepo{events: events}, routes, nil, nil, &fakeChecker{})
	if err != nil {
		t.Fatal(err)
	}
	svc.BlockAccount("a1")
	svc.ReleaseAccount("a1")
	// got 是被测函数的实际输出，用来与期望值比较。
	if got := strings.Join(*events, ","); got != "hold,release,reload" {
		t.Fatalf("顺序应为 hold,release,reload: %s", got)
	}
	routes.err = errors.New("reload failed")
	*events = nil
	routes.blocked = nil
	svc.ReleaseAccount("a1")
	if len(routes.blocked) != 1 || routes.blocked[0] != "a1" {
		t.Fatalf("刷新失败时账号必须保持隔离: %v", routes.blocked)
	}
}

// TestValidateInputRejectsLongHost 验证超过 255 字节的主机名被拒绝（避免 MySQL 上变成 500）。
func TestValidateInputRejectsLongHost(t *testing.T) {
	// input 是主机名过长的输入。
	input := validInput()
	input.Host = strings.Repeat("a", 256)
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := validateInput(input, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("过长主机名应被拒绝: %v", err)
	}
}

// TestBlankAccountIDsRejected 回归：空白账号标识不能被静默跳过，否则调用方会看到“转移成功”而账号实际没有变化；
// 创建与转移都必须返回 ErrInvalid，且不触达仓储、不刷新路由。
func TestBlankAccountIDsRejected(t *testing.T) {
	// svc 是被测服务；events 记录路由刷新等副作用的发生顺序。
	svc, _, _, _, _, _, events := newTestService(t)
	// cases 是含空白标识的账号列表。
	cases := [][]string{{""}, {"a1", "  "}, {"\t"}}
	// ids 是遍历用例时的当前账号列表。
	for _, ids := range cases {
		// assignErr 是转移含空白标识列表时返回的错误。
		if _, assignErr := svc.Assign(context.Background(), 1, ids, nil); !errors.Is(assignErr, ErrInvalid) {
			t.Errorf("转移 %q 应为 ErrInvalid: %v", ids, assignErr)
		}
		// createErr 是创建时附带含空白标识列表返回的错误。
		if _, _, createErr := svc.Create(context.Background(), validInput(), ids); !errors.Is(createErr, ErrInvalid) {
			t.Errorf("创建附带 %q 应为 ErrInvalid: %v", ids, createErr)
		}
	}
	// bindErr 是绑定空白账号标识时返回的错误：同样必须拒绝，且不能解除隔离或刷新路由。
	if bindErr := svc.Bind(context.Background(), 1, " ", nil); !errors.Is(bindErr, ErrInvalid) {
		t.Errorf("Bind 空白标识应为 ErrInvalid: %v", bindErr)
	}
	if len(*events) != 0 {
		t.Fatalf("被拒绝的请求不应触达仓储或刷新路由: events=%v", *events)
	}
}
