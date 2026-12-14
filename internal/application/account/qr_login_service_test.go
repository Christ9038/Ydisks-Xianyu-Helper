package account

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// fakeQRLoginRepository 是扫码登录应用服务测试使用的凭证端口替身。
type fakeQRLoginRepository struct {
	// account 保存待返回的非敏感账号归属。
	account QRLoginAccount
	// findErr 保存账号存在性查询错误。
	findErr error
	// createErr 保存新账号凭证创建错误。
	createErr error
	// flatErr 保存扁平 Cookie 更新错误。
	flatErr error
	// snapshotErr 保存 Cookie 快照更新错误。
	snapshotErr error
	// clearErr 保存旧 Token 清理错误。
	clearErr error
	// createdCookies 保存新账号端口收到的 Cookie，用于验证敏感值只在端口边界出现。
	createdCookies string
	// updatedCookies 保存已有账号端口收到的 Cookie，用于验证更新路径。
	updatedCookies string
	// updatedSnapshot 保存端口收到的完整 Cookie 快照。
	updatedSnapshot []CookieSnapshot
	// lockCount 记录凭证锁获取次数。
	lockCount int
	// clearCount 记录旧 Token 清理次数。
	clearCount int
}

// LockCredentials 记录测试服务获取凭证锁，并返回无副作用的解锁函数。
func (r *fakeQRLoginRepository) LockCredentials(string) func() {
	r.lockCount++
	return func() {}
}

// FindAccount 返回预置账号归属或存在性错误。
func (r *fakeQRLoginRepository) FindAccount(context.Context, string) (QRLoginAccount, error) {
	return r.account, r.findErr
}

// CreateCookieOwned 记录新账号 Cookie 写入请求。
func (r *fakeQRLoginRepository) CreateCookieOwned(_ context.Context, _ string, cookies string, _ int64) error {
	r.createdCookies = cookies
	return r.createErr
}

// UpdateFlatCookieOwned 记录已有账号的扁平 Cookie 更新。
func (r *fakeQRLoginRepository) UpdateFlatCookieOwned(_ context.Context, _ string, cookies string) error {
	r.updatedCookies = cookies
	return r.flatErr
}

// UpdateCookieSnapshotOwned 记录带完整快照的 Cookie 更新。
func (r *fakeQRLoginRepository) UpdateCookieSnapshotOwned(_ context.Context, _ string, cookies string, snapshot []CookieSnapshot) error {
	r.updatedCookies = cookies
	r.updatedSnapshot = snapshot
	return r.snapshotErr
}

// ClearTokens 记录旧连接 Token 清理请求。
func (r *fakeQRLoginRepository) ClearTokens(context.Context, string) error {
	r.clearCount++
	return r.clearErr
}

// fakeQRLoginLifecycle 是扫码登录后续动作测试用的生命周期端口替身。
type fakeQRLoginLifecycle struct {
	// calls 记录生命周期端口调用次数。
	calls int
	// userID 保存生命周期端口收到的用户标识。
	userID int64
	// accountID 保存生命周期端口收到的账号标识。
	accountID string
	// cleanupErr 保存生命周期端口收到的旧 Token 清理失败。
	cleanupErr error
}

// AfterSuccessfulQRLogin 记录扫码成功后的生命周期调用参数。
func (l *fakeQRLoginLifecycle) AfterSuccessfulQRLogin(_ context.Context, userID int64, accountID string) {
	l.calls++
	l.userID = userID
	l.accountID = accountID
}

// ReportQRLoginCleanupFailure 记录旧 Token 清理失败，验证该错误不阻断登录成功结果。
func (l *fakeQRLoginLifecycle) ReportQRLoginCleanupFailure(_ context.Context, _ string, err error) {
	l.cleanupErr = err
}

// TestNewQRLoginServiceRequiresPorts 验证扫码登录应用服务拒绝缺失依赖。
func TestNewQRLoginServiceRequiresPorts(t *testing.T) {
	// repository 是满足凭证端口的测试替身。
	repository := &fakeQRLoginRepository{}
	// lifecycle 是满足登录后续动作端口的测试替身。
	lifecycle := &fakeQRLoginLifecycle{}
	// cases 保存构造阶段必须拒绝的依赖缺失场景。
	cases := []struct {
		// name 是当前构造失败场景名称。
		name string
		// repository 是当前场景的凭证端口。
		repository QRLoginRepository
		// lifecycle 是当前场景的生命周期端口。
		lifecycle QRLoginLifecycle
	}{
		{name: "缺少凭证端口", lifecycle: lifecycle},
		{name: "缺少生命周期端口", repository: repository},
	}
	// testCase 表示当前遍历的构造失败场景。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// err 保存当前场景的构造结果错误。
			_, err := NewQRLoginService(testCase.repository, testCase.lifecycle)
			if err == nil {
				t.Fatal("缺少必需端口时应构造失败")
			}
		})
	}
}

// TestQRLoginPersistSuccessCreatesAccountAndHidesCookie 验证新账号成功写入及敏感值不进入结果。
func TestQRLoginPersistSuccessCreatesAccountAndHidesCookie(t *testing.T) {
	// repository 返回账号不存在，模拟首次扫码登录。
	repository := &fakeQRLoginRepository{findErr: ErrNotFound}
	// lifecycle 记录成功后的审计与运行时同步调用。
	lifecycle := &fakeQRLoginLifecycle{}
	// service 是待验证的扫码登录应用服务。
	service, err := NewQRLoginService(repository, lifecycle)
	if err != nil {
		t.Fatalf("构造扫码登录服务失败: %v", err)
	}
	// input 携带平台扫码成功结果；Cookie 只允许进入凭证端口。
	input := QRLoginInput{
		UserID: 7, ScannedAccountID: "unb-7", Cookies: "unb=unb-7; token=secret-cookie",
		Snapshot: []CookieSnapshot{{Name: "unb", Value: "unb-7", Domain: ".example.com", Path: "/"}},
	}
	// result 保存应用服务返回的非敏感成功结果。
	result, err := service.PersistSuccess(context.Background(), input)
	if err != nil {
		t.Fatalf("扫码登录持久化失败: %v", err)
	}
	if result.AccountID != "unb-7" || !result.IsNew || lifecycle.calls != 1 {
		t.Fatalf("成功结果异常: result=%+v lifecycle=%+v", result, lifecycle)
	}
	if repository.createdCookies != input.Cookies || len(repository.updatedSnapshot) != 1 || repository.clearCount != 1 {
		t.Fatalf("凭证端口调用异常: %+v", repository)
	}
	// encodedResult 是 HTTP 层可能序列化的应用结果，用于确认不会泄露 Cookie 明文。
	encodedResult, marshalErr := json.Marshal(result)
	if marshalErr != nil {
		t.Fatalf("序列化结果失败: %v", marshalErr)
	}
	if strings.Contains(string(encodedResult), "secret-cookie") {
		t.Fatalf("应用结果泄露 Cookie: %s", encodedResult)
	}
}

// TestQRLoginPersistSuccessUpdatesOwnedAccount 验证已有账号归属通过后更新扁平 Cookie。
func TestQRLoginPersistSuccessUpdatesOwnedAccount(t *testing.T) {
	// repository 返回当前用户拥有的账号，且没有完整快照。
	repository := &fakeQRLoginRepository{account: QRLoginAccount{ID: "unb-7", UserID: 7}}
	// lifecycle 记录成功后的后续动作。
	lifecycle := &fakeQRLoginLifecycle{}
	// service 是待验证的扫码登录应用服务。
	service, err := NewQRLoginService(repository, lifecycle)
	if err != nil {
		t.Fatalf("构造扫码登录服务失败: %v", err)
	}
	// result 保存已有账号更新后的非敏感结果。
	result, err := service.PersistSuccess(context.Background(), QRLoginInput{
		UserID: 7, ScannedAccountID: "unb-7", Cookies: "unb=unb-7; token=rotated",
	})
	if err != nil || result.AccountID != "unb-7" || result.IsNew {
		t.Fatalf("已有账号更新异常: result=%+v err=%v", result, err)
	}
	if repository.updatedCookies == "" || lifecycle.accountID != "unb-7" {
		t.Fatalf("已有账号更新端口未调用: %+v %+v", repository, lifecycle)
	}
}

// TestQRLoginPersistRejectsOwnershipAndMismatch 验证跨用户、目标不一致和不完整结果均不会写入凭证。
func TestQRLoginPersistRejectsOwnershipAndMismatch(t *testing.T) {
	// ownershipRepository 返回其他用户拥有的账号。
	ownershipRepository := &fakeQRLoginRepository{account: QRLoginAccount{ID: "unb-7", UserID: 8}}
	// lifecycle 是不应被失败流程调用的生命周期替身。
	lifecycle := &fakeQRLoginLifecycle{}
	// ownershipService 是待验证跨用户拒绝服务。
	ownershipService, err := NewQRLoginService(ownershipRepository, lifecycle)
	if err != nil {
		t.Fatalf("构造归属服务失败: %v", err)
	}
	// _, ownershipErr 保存跨用户写入结果。
	_, ownershipErr := ownershipService.PersistSuccess(context.Background(), QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "secret"})
	if !errors.Is(ownershipErr, ErrForbidden) || lifecycle.calls != 0 {
		t.Fatalf("跨用户账号未被拒绝: err=%v lifecycle=%d", ownershipErr, lifecycle.calls)
	}

	// mismatchService 是待验证扫码账号与目标账号不一致的服务。
	mismatchService, err := NewQRLoginService(&fakeQRLoginRepository{}, lifecycle)
	if err != nil {
		t.Fatalf("构造不一致服务失败: %v", err)
	}
	// _, mismatchErr 保存账号不一致结果。
	_, mismatchErr := mismatchService.PersistSuccess(context.Background(), QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", TargetAccountID: "unb-8", Cookies: "secret"})
	if !errors.Is(mismatchErr, ErrQRLoginAccountMismatch) {
		t.Fatalf("账号不一致未被拒绝: %v", mismatchErr)
	}

	// incompleteService 是待验证缺少 Cookie 的服务。
	incompleteService, err := NewQRLoginService(&fakeQRLoginRepository{}, lifecycle)
	if err != nil {
		t.Fatalf("构造不完整结果服务失败: %v", err)
	}
	// _, incompleteErr 保存不完整结果错误。
	_, incompleteErr := incompleteService.PersistSuccess(context.Background(), QRLoginInput{UserID: 7, ScannedAccountID: "unb-7"})
	if !errors.Is(incompleteErr, ErrQRLoginIncomplete) {
		t.Fatalf("不完整扫码结果未被拒绝: %v", incompleteErr)
	}
}

// TestQRLoginPersistPropagatesWriteFailure 验证凭证写入失败时不触发生命周期动作。
func TestQRLoginPersistPropagatesWriteFailure(t *testing.T) {
	// writeErr 是测试凭证端口返回的持久化错误。
	writeErr := errors.New("凭证存储不可用")
	// repository 模拟新账号写入失败。
	repository := &fakeQRLoginRepository{findErr: ErrNotFound, createErr: writeErr}
	// lifecycle 记录不应发生的成功后续动作。
	lifecycle := &fakeQRLoginLifecycle{}
	// service 是待验证的扫码登录服务。
	service, err := NewQRLoginService(repository, lifecycle)
	if err != nil {
		t.Fatalf("构造写入失败服务失败: %v", err)
	}
	// _, persistErr 保存凭证端口错误。
	_, persistErr := service.PersistSuccess(context.Background(), QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "secret"})
	if !errors.Is(persistErr, writeErr) || lifecycle.calls != 0 {
		t.Fatalf("凭证写入错误未正确传播: err=%v lifecycle=%d", persistErr, lifecycle.calls)
	}
}

// TestQRLoginPersistIgnoresTokenCleanupFailure 验证凭证已保存时旧 Token 清理失败不会伪装成登录失败。
func TestQRLoginPersistIgnoresTokenCleanupFailure(t *testing.T) {
	// repository 模拟已有账号更新成功但旧 Token 清理失败。
	repository := &fakeQRLoginRepository{
		account:  QRLoginAccount{ID: "unb-7", UserID: 7},
		clearErr: errors.New("旧 Token 清理失败"),
	}
	// lifecycle 记录凭证保存成功后的后续动作。
	lifecycle := &fakeQRLoginLifecycle{}
	// service 是待验证的扫码登录服务。
	service, err := NewQRLoginService(repository, lifecycle)
	if err != nil {
		t.Fatalf("构造 Token 清理失败服务失败: %v", err)
	}
	// result、persistErr 保存凭证成功与否以及应用错误。
	result, persistErr := service.PersistSuccess(context.Background(), QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "secret"})
	if persistErr != nil || result.AccountID != "unb-7" || lifecycle.calls != 1 {
		t.Fatalf("Token 清理失败不应阻断登录: result=%+v err=%v lifecycle=%d", result, persistErr, lifecycle.calls)
	}
}

// recordingProxyBinder 记录绑定调用，并检查它发生在生命周期（运行时启动）之前。
type recordingProxyBinder struct {
	// lifecycle 是被检查调用次数的生命周期替身。
	lifecycle *fakeQRLoginLifecycle
	// bound 记录收到的绑定参数。
	bound []string
	// lifecycleCallsAtBind 是绑定发生时生命周期已被调用的次数，必须为 0。
	lifecycleCallsAtBind int
	// err 是预置的绑定错误。
	err error
	// blocked 记录 BlockAccount 收到的账号，用来断言隔离发生在绑定之前。
	blocked []string
	// existing 是账号当前已有的代理绑定；nil 表示直连。
	existing *int64
	// released 记录 ReleaseAccount 收到的账号，用来断言写入失败时隔离被解除。
	released []string
}

// ProxyIDForAccount 返回预置的现有绑定（existing），用于测试“直连标签页重新扫码保持绑定”。
func (b *recordingProxyBinder) ProxyIDForAccount(context.Context, int64, string) (*int64, error) {
	return b.existing, nil
}

// ReleaseAccount 记录解除隔离的账号。
func (b *recordingProxyBinder) ReleaseAccount(accountID string) {
	b.released = append(b.released, accountID)
}

// BlockAccount 记录被隔离的账号。
func (b *recordingProxyBinder) BlockAccount(accountID string) {
	b.blocked = append(b.blocked, accountID)
}

// Bind 记录绑定参数与调用时序。
func (b *recordingProxyBinder) Bind(_ context.Context, userID int64, accountID string, proxyID *int64) error {
	b.lifecycleCallsAtBind = b.lifecycle.calls
	// target 把绑定目标折算为 direct 或 proxy 文本，便于断言绑定方向。
	target := "direct"
	if proxyID != nil {
		target = "proxy"
	}
	b.bound = append(b.bound, accountID+":"+target)
	return b.err
}

// TestQRLoginBindsProxyBeforeRuntimeStarts 验证携带代理选择的扫码登录在运行时启动之前完成绑定，直连选择同样会触发绑定。
func TestQRLoginBindsProxyBeforeRuntimeStarts(t *testing.T) {
	// repository 是构造出的 fakeQRLoginRepository 值，供后续调用与断言使用。
	repository := &fakeQRLoginRepository{findErr: ErrNotFound}
	// lifecycle 是构造出的 fakeQRLoginLifecycle 值，供后续调用与断言使用。
	lifecycle := &fakeQRLoginLifecycle{}
	// base 保存 NewQRLoginService 的返回值；err 保存其失败原因，非空表示 NewQRLoginService 调用失败。
	base, err := NewQRLoginService(repository, lifecycle)
	if err != nil {
		t.Fatal(err)
	}
	// binder 是构造出的 recordingProxyBinder 值，供后续调用与断言使用。
	binder := &recordingProxyBinder{lifecycle: lifecycle}
	// service 保存 base.WithProxyBinder 的返回值。
	service := base.WithProxyBinder(binder)
	// proxyID 保存 int64 的返回值。
	proxyID := int64(5)
	// input 是构造出的 QRLoginInput 值，供后续调用与断言使用。
	input := QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "unb=unb-7", ApplyProxy: true, ProxyID: &proxyID}
	// err 保存其失败原因，非空表示 service.PersistSuccess 调用失败。
	if _, err := service.PersistSuccess(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if len(binder.bound) != 1 || binder.bound[0] != "unb-7:proxy" || binder.lifecycleCallsAtBind != 0 || lifecycle.calls != 1 {
		t.Fatalf("应先绑定再启动: %+v lifecycle=%d", binder, lifecycle.calls)
	}
	// 直连选择（ApplyProxy 为 true、ProxyID 为 nil）也要绑定，以便把账号从代理转回直连。
	direct := QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "unb=unb-7", ApplyProxy: true}
	repository.findErr = nil
	repository.account = QRLoginAccount{ID: "unb-7", UserID: 7}
	// err 保存其失败原因，非空表示 service.PersistSuccess 调用失败。
	if _, err := service.PersistSuccess(context.Background(), direct); err != nil || len(binder.bound) != 2 || binder.bound[1] != "unb-7:direct" {
		t.Fatalf("直连选择应触发绑定: %+v %v", binder.bound, err)
	}
	// 未携带代理选择时不触碰绑定。
	plain := QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "unb=unb-7"}
	// err 保存其失败原因，非空表示 service.PersistSuccess 调用失败。
	if _, err := service.PersistSuccess(context.Background(), plain); err != nil || len(binder.bound) != 2 {
		t.Fatalf("旧客户端不应触发绑定: %+v %v", binder.bound, err)
	}
}

// TestQRLoginProxyFailureStopsRuntimeStart 验证绑定失败或缺少绑定端口时不启动运行时（避免以本机 IP 连接）。
func TestQRLoginProxyFailureStopsRuntimeStart(t *testing.T) {
	// repository 是构造出的 fakeQRLoginRepository 值，供后续调用与断言使用。
	repository := &fakeQRLoginRepository{findErr: ErrNotFound}
	// lifecycle 是构造出的 fakeQRLoginLifecycle 值，供后续调用与断言使用。
	lifecycle := &fakeQRLoginLifecycle{}
	// base 保存 NewQRLoginService 的返回值。
	base, _ := NewQRLoginService(repository, lifecycle)
	// proxyID 保存 int64 的返回值。
	proxyID := int64(5)
	// input 是构造出的 QRLoginInput 值，供后续调用与断言使用。
	input := QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "unb=unb-7", ApplyProxy: true, ProxyID: &proxyID}
	// err 保存其失败原因，非空表示 base.PersistSuccess 调用失败。
	if _, err := base.PersistSuccess(context.Background(), input); err == nil || lifecycle.calls != 0 || repository.createdCookies != "" {
		t.Fatalf("缺少绑定端口应在写入凭证前失败: err=%v calls=%d", err, lifecycle.calls)
	}
	// binder 是会让绑定失败的端口；新账号绑定失败时必须已被隔离且不启动运行时。
	binder := &recordingProxyBinder{lifecycle: lifecycle, err: ErrForbidden}
	// failing 保存 base.WithProxyBinder 的返回值。
	failing := base.WithProxyBinder(binder)
	// err 保存其失败原因，非空表示 failing.PersistSuccess 调用失败。
	if _, err := failing.PersistSuccess(context.Background(), input); err == nil || lifecycle.calls != 0 {
		t.Fatalf("绑定失败应返回错误且不启动: err=%v calls=%d", err, lifecycle.calls)
	}
	if len(binder.blocked) != 1 || binder.blocked[0] != "unb-7" {
		t.Fatalf("凭证写入前必须先隔离账号: %v", binder.blocked)
	}
	// 他人账号：归属校验失败时不得隔离该账号（避免他人扫码误伤其出站）。
	repository.findErr = nil
	repository.account = QRLoginAccount{ID: "unb-7", UserID: 99}
	// blockedBefore 是本次调用前已记录的隔离次数，用于断言没有新增隔离。
	blockedBefore := len(binder.blocked)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, err := failing.PersistSuccess(context.Background(), input); !errors.Is(err, ErrForbidden) || len(binder.blocked) != blockedBefore {
		t.Fatalf("归属校验失败不得隔离账号: err=%v blocked=%v", err, binder.blocked)
	}
	repository.account = QRLoginAccount{ID: "unb-7", UserID: 7}
	// 已有账号绑定失败：凭证已更新，运行时用新凭证重启（出站因隔离失败即停），仍返回错误。
	repository.findErr = nil
	repository.account = QRLoginAccount{ID: "unb-7", UserID: 7}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, err := failing.PersistSuccess(context.Background(), input); err == nil || lifecycle.calls != 1 {
		t.Fatalf("已有账号绑定失败应重启运行时并报错: err=%v calls=%d", err, lifecycle.calls)
	}
	if base.WithProxyBinder(nil) != base {
		t.Fatal("传入空 binder 应返回原服务")
	}
	// nilService 是 *QRLoginService 类型的待填充变量，由后续流程写入。
	var nilService *QRLoginService
	if nilService.WithProxyBinder(&recordingProxyBinder{}) != nil {
		t.Fatal("空服务应保持为空")
	}
}

// TestQRLoginWriteFailureReleasesProxyHold 验证凭证写入失败而提前返回时，已施加的出站隔离被解除，不会让账号一直断网。
func TestQRLoginWriteFailureReleasesProxyHold(t *testing.T) {
	// repository 让新账号创建失败；binder 记录隔离与解除。
	repository := &fakeQRLoginRepository{findErr: ErrNotFound, createErr: errors.New("db locked")}
	// lifecycle 是生命周期替身，记录运行时启动次数。
	lifecycle := &fakeQRLoginLifecycle{}
	// base 是未装配代理绑定端口的扫码服务。
	base, _ := NewQRLoginService(repository, lifecycle)
	// binder 是记录隔离、解除与绑定的代理绑定替身。
	binder := &recordingProxyBinder{lifecycle: lifecycle}
	// service 是装配了绑定端口的扫码服务。
	service := base.WithProxyBinder(binder)
	// proxyID 是扫码选择的代理主键。
	proxyID := int64(5)
	// input 是携带代理选择的扫码持久化输入。
	input := QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "unb=unb-7", ApplyProxy: true, ProxyID: &proxyID}
	// err 是凭证写入失败时返回的错误。
	if _, err := service.PersistSuccess(context.Background(), input); err == nil {
		t.Fatal("写入失败应返回错误")
	}
	if len(binder.blocked) != 1 || len(binder.released) != 1 || len(binder.bound) != 0 {
		t.Fatalf("写入失败必须解除隔离且不绑定: blocked=%v released=%v bound=%v", binder.blocked, binder.released, binder.bound)
	}
}

// TestQRLoginDirectTabKeepsExistingProxyBinding 验证已绑代理的账号在直连标签页重新扫码时保持原绑定，不被静默改成直连。
func TestQRLoginDirectTabKeepsExistingProxyBinding(t *testing.T) {
	// repository 返回归属于当前用户的已有账号。
	repository := &fakeQRLoginRepository{account: QRLoginAccount{ID: "unb-7", UserID: 7}}
	// lifecycle 是生命周期替身。
	lifecycle := &fakeQRLoginLifecycle{}
	// base 是未装配代理绑定端口的扫码服务。
	base, _ := NewQRLoginService(repository, lifecycle)
	// bound 是账号现有的代理主键。
	bound := int64(9)
	// binder 预置账号已绑定代理 9。
	binder := &recordingProxyBinder{lifecycle: lifecycle, existing: &bound}
	// service 是装配了绑定端口的扫码服务。
	service := base.WithProxyBinder(binder)
	// input 来自直连标签页：ApplyProxy 为真且 ProxyID 为空。
	input := QRLoginInput{UserID: 7, ScannedAccountID: "unb-7", Cookies: "unb=unb-7", ApplyProxy: true}
	// err 是持久化结果。
	if _, err := service.PersistSuccess(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if len(binder.bound) != 0 || len(binder.blocked) != 0 {
		t.Fatalf("已有绑定时不得解绑或隔离: bound=%v blocked=%v", binder.bound, binder.blocked)
	}
}
