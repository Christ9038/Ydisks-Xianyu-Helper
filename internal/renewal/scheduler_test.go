package renewal

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
	apirenew "xianyu-go/internal/xianyu/renew"
)

// schedulerRoundTripperFunc 用于本次流程后续判断的schedulerRoundTripperFunc
type schedulerRoundTripperFunc func(*http.Request) (*http.Response, error)

// RoundTrip 封装RoundTrip业务协调。
func (f schedulerRoundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// newSchedulerTestStore 封装newSchedulerTestStore业务协调。
func newSchedulerTestStore(t *testing.T) (*db.Store, func()) {
	t.Helper()
	// d、err 用于本次流程后续判断的d、err
	d, _, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "renewal.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return db.NewStore(d, db.DialectSQLite), func() { d.Close() }
}

// schedulerFakeStarter 用于本次流程后续判断的schedulerFakeStarter
type schedulerFakeStarter struct {
	starts   atomic.Int32
	restarts atomic.Int32
}

// Start 启动当前值。
func (f *schedulerFakeStarter) Start(context.Context, string, string) error {
	f.starts.Add(1)
	return nil
}

// Restart 封装Restart业务协调。
func (f *schedulerFakeStarter) Restart(context.Context, string) error {
	f.restarts.Add(1)
	return nil
}

// schedulerContextStarter 用于本次流程后续判断的scheduler上下文Starter
type schedulerContextStarter struct {
	restarts atomic.Int32
	ctxAlive atomic.Bool
	err      error
}

// Start 启动当前值。
func (f *schedulerContextStarter) Start(context.Context, string, string) error { return nil }

// Restart 封装Restart业务协调。
func (f *schedulerContextStarter) Restart(ctx context.Context, _ string) error {
	f.restarts.Add(1)
	f.ctxAlive.Store(ctx.Err() == nil)
	if f.err != nil {
		return f.err
	}
	return ctx.Err()
}

// schedulerFakePasswordRefresher 用于本次流程后续判断的schedulerFake密码Refresher
type schedulerFakePasswordRefresher struct {
	calls atomic.Int32
}

// schedulerFakeNotifier 用于本次流程后续判断的schedulerFakeNotifier
type schedulerFakeNotifier struct {
	calls   atomic.Int32
	title   string
	message string
}

// NotifyAccountEvent 封装Notify账号Event业务协调。
func (f *schedulerFakeNotifier) NotifyAccountEvent(_ string, _ string, _ string, title, body string) {
	f.calls.Add(1)
	f.title = title
	f.message = body
}

// OnPasswordLoginRefresh 封装On密码登录Refresh业务协调。
func (f *schedulerFakePasswordRefresher) OnPasswordLoginRefresh(_ context.Context, _ string) bool {
	f.calls.Add(1)
	return true
}

// apiRenewLogSnapshot 用于本次流程后续判断的apiRenewLogSnapshot
type apiRenewLogSnapshot struct {
	status             string
	message            string
	errorMessage       string
	updatedCookieNames string
	responseContent    string
	stepDetails        string
	renewMethod        string
	durationMS         int64
	requestCount       int
}

// createSchedulerAccount 封装createScheduler账号业务协调。
func createSchedulerAccount(t *testing.T, store *db.Store, cookieID, cookieValue string) db.RenewalRuntimeAccount {
	t.Helper()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// username 用于本次流程后续判断的username
	username := "user_" + strings.ReplaceAll(cookieID, "-", "_")
	if // ok、err 用于本次流程后续判断的ok、err
	ok, err := store.Users.Create(ctx, username, username+"@example.com", "pw"); err != nil || !ok {
		t.Fatalf("Create user: ok=%v err=%v", ok, err)
	}
	// user、err 用于本次流程后续判断的user、err
	user, err := store.Users.GetByUsername(ctx, username)
	if err != nil {
		t.Fatalf("GetByUsername: %v", err)
	}
	if // err 用于本次流程后续判断的err
	err := store.Cookies.Save(ctx, cookieID, cookieValue, user.ID); err != nil {
		t.Fatalf("Save cookie: %v", err)
	}
	return db.RenewalRuntimeAccount{ID: cookieID, Value: cookieValue, Enabled: true}
}

// lastAPIRenewLog 封装lastAPIRenewLog业务协调。
func lastAPIRenewLog(t *testing.T, store *db.Store, cookieID string) apiRenewLogSnapshot {
	t.Helper()
	// log 用于本次流程后续判断的log
	var log apiRenewLogSnapshot
	// err 用于本次流程后续判断的err
	err := store.DB.QueryRowContext(context.Background(),
		`SELECT status, COALESCE(message,''), COALESCE(error_message,''), COALESCE(updated_cookie_names,''),
		        COALESCE(response_content,''), COALESCE(step_details,''), COALESCE(renew_method,''),
		        COALESCE(duration_ms,0), COALESCE(request_count,0)
		 FROM scheduled_api_cookie_renew_log
		 WHERE cookie_id=?
		 ORDER BY id DESC LIMIT 1`, cookieID).
		Scan(&log.status, &log.message, &log.errorMessage, &log.updatedCookieNames, &log.responseContent,
			&log.stepDetails, &log.renewMethod, &log.durationMS, &log.requestCount)
	if err != nil {
		t.Fatalf("query api renew log: %v", err)
	}
	return log
}

// schedulerRenewServiceFromServer 封装schedulerRenewServiceFromServer业务协调。
func schedulerRenewServiceFromServer(srv *httptest.Server) apirenew.Service {
	return apirenew.Service{
		HTTPClient:          srv.Client(),
		HasLoginURL:         srv.URL + "/hasLogin.do",
		SilentHasLoginURL:   srv.URL + "/silentHasLogin.do",
		SetLoginSettingsURL: srv.URL + "/setLoginSettings.do",
		RetryDelay:          -1,
	}
}

// TestSchedulerIntervalsAligned 封装TestSchedulerIntervalsAligned业务协调。
func TestSchedulerIntervalsAligned(t *testing.T) {
	if loginRenewInterval != 10*time.Minute {
		t.Fatalf("loginRenewInterval=%s want 10m", loginRenewInterval)
	}
	if cookiesRefreshInterval != 10*time.Minute {
		t.Fatalf("cookiesRefreshInterval=%s want 10m", cookiesRefreshInterval)
	}
	if apiCookieRenewInterval != 4*time.Hour {
		t.Fatalf("apiCookieRenewInterval=%s want 4h", apiCookieRenewInterval)
	}
}

// TestPendingAPIRenewPreservesFailureAndLateCookie 验证迟到响应只保存 Cookie，终态仍超时失败且不重启账号。
func TestPendingAPIRenewPreservesFailureAndLateCookie(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-pending", "unb=1; havana_lgc_exp="+strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10))
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(60 * time.Millisecond)
		http.SetCookie(w, &http.Cookie{Name: "sdkSilent", Value: strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10), Path: "/"})
		_, _ = w.Write([]byte(`{"content":{"data":{"processFinished":true,"resultCode":100}}}`))
	}))
	defer srv.Close()
	// starter 用于本次流程后续判断的starter
	starter := &schedulerFakeStarter{}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, starter, nil, nil)
	s.api = apirenew.Service{
		HTTPClient: srv.Client(), SilentHasLoginURL: srv.URL, RetryDelay: -1, PromiseTimeout: 10 * time.Millisecond,
	}
	s.apiCookieRenewOne(context.Background(), "batch-pending", account)
	if // got 用于本次流程后续判断的got
	got := lastAPIRenewLog(t, store, account.ID).status; got != "pending" {
		t.Fatalf("Promise 未完成时 status=%q want pending", got)
	}
	// 等待本次 watcher 完成再检查 Cookie、重启次数和日志，避免以重启作为完成信号。
	s.watchers.Wait()
	if // got 用于本次流程后续判断的got
	got := starter.restarts.Load(); got != 0 {
		t.Fatalf("迟到 Cookie 保存后不得重启，restarts=%d", got)
	}
	// detail、err 用于本次流程后续判断的detail、err
	detail, err := store.Cookies.GetDetails(context.Background(), account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail.Value, "sdkSilent=") {
		t.Fatalf("迟到 Cookie 未保存: %q", detail.Value)
	}
	// data、dataErr 是迟到响应写回后的凭证视图及读取错误；超时终态不算续期成功，不得据此解除登录失效阻断。
	data, dataErr := store.Cookies.GetCookieRuntimeData(context.Background(), account.ID)
	if dataErr != nil || data.SessionRenewedAt != 0 {
		t.Fatalf("迟到响应不应记录续期成功: 时间=%d err=%v", data.SessionRenewedAt, dataErr)
	}
	// log 保存完成后的日志；业务响应成功不能覆盖 Promise 的超时终态。
	if log := lastAPIRenewLog(t, store, account.ID); log.status != "failed" || !strings.Contains(log.errorMessage, "超时") {
		t.Fatalf("迟到响应最终状态异常: %+v", log)
	}
}

// TestAPICookieRenewSuccessWithoutCredentialChangeKeepsRuntime 使用 t 验证无 Cookie 变化时沿用 v1.0.10，不额外重启触发启动续期。
func TestAPICookieRenewSuccessWithoutCredentialChangeKeepsRuntime(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// expire 用于本次流程后续判断的expire
	expire := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-no-change", "unb=1; havana_lgc_exp="+expire)
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"content":{"data":{"processFinished":true,"resultCode":100}}}`))
	}))
	defer srv.Close()
	// starter 用于本次流程后续判断的starter
	starter := &schedulerFakeStarter{}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, starter, nil, nil)
	s.api = apirenew.Service{HTTPClient: srv.Client(), SilentHasLoginURL: srv.URL, RetryDelay: -1}
	// seedErr 是写入已有刷新时间的错误；0 表示从未刷新，会被填为当前时间，不能用于验证版本号保持。
	if seedErr := store.Cookies.UpdateRenewalCookie(context.Background(), account.ID, account.Value, account.MetadataJSON, 1000); seedErr != nil {
		t.Fatal(seedErr)
	}
	// before、beforeErr 是续期前的凭证及读取错误。
	before, beforeErr := store.Cookies.GetCookieRuntimeData(context.Background(), account.ID)
	if beforeErr != nil {
		t.Fatal(beforeErr)
	}
	s.apiCookieRenewOne(context.Background(), "batch-no-change", account)
	// after、afterErr 是续期后的凭证及读取错误；必须记录续期成功，但不得改动凭证内容与手动保存所用的版本号。
	after, afterErr := store.Cookies.GetCookieRuntimeData(context.Background(), account.ID)
	if afterErr != nil || after.SessionRenewedAt == 0 || after.Value != before.Value || after.MetadataJSON != before.MetadataJSON || after.LastRefreshAt != before.LastRefreshAt {
		t.Fatalf("续期成功记录异常: 已记录=%v 刷新时间=%d->%d err=%v", after.SessionRenewedAt != 0, before.LastRefreshAt, after.LastRefreshAt, afterErr)
	}
	if // got 用于本次流程后续判断的got
	got := starter.restarts.Load(); got != 0 {
		t.Fatalf("凭证未变化不得重启账号，restarts=%d", got)
	}
	if // got 用于本次流程后续判断的got
	got := lastAPIRenewLog(t, store, account.ID).status; got != "success" {
		t.Fatalf("无变化成功状态=%q want success", got)
	}
}

// TestPendingAPIRenewUsesFreshContextForPersistence 验证请求窗口关闭后仍可保存迟到 Cookie，但不启动重启回调。
func TestPendingAPIRenewUsesFreshContextForPersistence(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// expire 用于本次流程后续判断的expire
	expire := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-fresh-context", "unb=1; havana_lgc_exp="+expire)
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(40 * time.Millisecond)
		http.SetCookie(w, &http.Cookie{Name: "sdkSilent", Value: futureSchedulerMillis(), Path: "/"})
		_, _ = w.Write([]byte(`{"content":{"data":{"processFinished":true,"resultCode":100}}}`))
	}))
	defer srv.Close()
	// starter 用于本次流程后续判断的starter
	starter := &schedulerContextStarter{}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, starter, nil, nil)
	s.api = apirenew.Service{HTTPClient: srv.Client(), SilentHasLoginURL: srv.URL, RetryDelay: -1, PromiseTimeout: 5 * time.Millisecond}
	s.apiCookieRenewOne(context.Background(), "batch-context", account)
	s.watchers.Wait()
	if starter.restarts.Load() != 0 || starter.ctxAlive.Load() {
		t.Fatal("迟到响应不应调用重启接口")
	}
	// saved、readErr 只读取人工测试凭证以确认独立持久化上下文仍有效，不打印值。
	saved, readErr := store.Cookies.GetValue(context.Background(), account.ID)
	if readErr != nil || !strings.Contains(saved, "sdkSilent=") {
		t.Fatalf("迟到 Cookie 未使用有效上下文持久化，err=%v", readErr)
	}
}

// TestPendingAPIRenewStopsWithSchedulerContext 封装TestPendingAPIRenewStopsWithScheduler上下文业务协调。
func TestPendingAPIRenewStopsWithSchedulerContext(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-canceled-pending", "unb=1; havana_lgc_exp="+futureSchedulerMillis())
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(80 * time.Millisecond)
		http.SetCookie(w, &http.Cookie{Name: "sdkSilent", Value: futureSchedulerMillis(), Path: "/"})
		_, _ = w.Write([]byte(`{"content":{"data":{"processFinished":true,"resultCode":100}}}`))
	}))
	defer srv.Close()
	// starter 用于本次流程后续判断的starter
	starter := &schedulerFakeStarter{}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, starter, nil, nil)
	s.api = apirenew.Service{HTTPClient: srv.Client(), SilentHasLoginURL: srv.URL, RetryDelay: -1, PromiseTimeout: 5 * time.Millisecond}
	// ctx、cancel 用于本次流程后续判断的ctx、cancel
	ctx, cancel := context.WithCancel(context.Background())
	s.apiCookieRenewOne(ctx, "batch-canceled-pending", account)
	cancel()
	s.watchers.Wait()
	if // got 用于本次流程后续判断的got
	got := starter.restarts.Load(); got != 0 {
		t.Fatalf("调度器关闭后迟到响应不得重启账号，restarts=%d", got)
	}
	// detail、err 用于本次流程后续判断的detail、err
	detail, err := store.Cookies.GetDetails(context.Background(), account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(detail.Value, "sdkSilent=") {
		t.Fatalf("调度器关闭后不应再写入迟到 Cookie: %q", detail.Value)
	}
}

// TestAPICookieRenewRejectsStaleResponseAfterConcurrentCookieUpdate 验证定时续期期间的并发凭证写入不会被旧响应覆盖。
func TestAPICookieRenewRejectsStaleResponseAfterConcurrentCookieUpdate(t *testing.T) {
	// store、cleanup 保存隔离数据库及其关闭函数。
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 保存测试上下文。
	ctx := context.Background()
	// expire 保存测试凭证的未来有效期毫秒值。
	expire := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	// initialValue 保存外部续期请求实际使用的初始凭证。
	initialValue := "unb=1; _m_h5_tk=old; havana_lgc_exp=" + expire
	// account 保存测试账号及其初始凭证快照。
	account := createSchedulerAccount(t, store, "cid-scheduled-conflict", initialValue)
	// started 控制慢速静默续期请求的开始同步点。
	started := make(chan struct{})
	// release 控制慢速静默续期请求继续返回响应。
	release := make(chan struct{})
	// srv 保存可注入旧 Set-Cookie 的慢速测试服务。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		http.SetCookie(w, &http.Cookie{Name: "_m_h5_tk", Value: "stale", Path: "/"})
		_, _ = w.Write([]byte(`{"content":{"data":{"processFinished":true,"resultCode":100}}}`))
	}))
	defer srv.Close()
	// scheduler 保存使用测试 HTTP 服务的定时续期调度器。
	scheduler := NewScheduler(store, &schedulerFakeStarter{}, nil, nil)
	scheduler.api = schedulerRenewServiceFromServer(srv)
	// done 表示慢速定时续期调用已经收束。
	done := make(chan struct{})
	go func() {
		scheduler.apiCookieRenewOne(ctx, "batch-scheduled-conflict", account)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("定时续期请求未开始")
	}
	// newerValue 表示外部请求期间另一条流程已经提交的最新凭证。
	newerValue := "unb=1; _m_h5_tk=newer; havana_lgc_exp=" + expire
	// updateErr 保存并发新凭证写入错误。
	updateErr := store.Cookies.UpdateRenewalCookie(ctx, account.ID, newerValue, "", time.Now().Unix())
	if updateErr != nil {
		t.Fatalf("保存并发新凭证失败: %v", updateErr)
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("定时续期未收束")
	}
	// saved、readErr 保存最终凭证快照及其读取错误；旧响应中的同名 Cookie 不得覆盖并发写入的新值。
	saved, readErr := store.Cookies.GetValue(ctx, account.ID)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(saved, "_m_h5_tk=newer") || strings.Contains(saved, "_m_h5_tk=stale") {
		t.Fatalf("定时续期旧响应覆盖并发凭证: %q", saved)
	}
}

// TestRenewalSchedulerWaitContextHonorsDeadline 验证续期调度器等待受关闭上下文限制。
func TestRenewalSchedulerWaitContextHonorsDeadline(t *testing.T) {
	// scheduler 保存尚未完成的调度器，以验证等待超时不会永久阻塞。
	scheduler := &Scheduler{done: make(chan struct{})}
	// ctx、cancel 保存短时关闭上下文及其释放函数。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	// err 表示尚未完成调度器在超时上下文下的等待结果。
	if err := scheduler.WaitContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitContext error=%v, want deadline exceeded", err)
	}
	close(scheduler.done)
	// err 表示已完成调度器的等待结果。
	if err := scheduler.WaitContext(context.Background()); err != nil {
		t.Fatalf("completed WaitContext error=%v", err)
	}
}

// TestRenewalSchedulerStopContextCancelsRun 验证主动停止会取消调度器私有上下文并等待 worker 退出。
func TestRenewalSchedulerStopContextCancelsRun(t *testing.T) {
	// store、cleanup 保存调度器所需的本地测试数据库及其清理函数。
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// scheduler 保存待验证主动停止语义的续期调度器。
	scheduler := NewScheduler(store, nil, nil, nil)
	scheduler.Run(context.Background())
	// stopCtx、cancel 限制停止等待时间，防止回归测试在 worker 异常时永久阻塞。
	stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// err 表示首次主动停止调度器时的收束结果。
	if err := scheduler.StopContext(stopCtx); err != nil {
		t.Fatalf("StopContext error=%v", err)
	}
	// repeatCtx、repeatCancel 验证重复停止保持幂等且不会重新启动 worker。
	repeatCtx, repeatCancel := context.WithTimeout(context.Background(), time.Second)
	defer repeatCancel()
	// err 表示重复主动停止调度器时的幂等收束结果。
	if err := scheduler.StopContext(repeatCtx); err != nil {
		t.Fatalf("重复 StopContext error=%v", err)
	}
}

// TestRenewalSchedulerStopBeforeRunIsIdempotent 验证尚未启动的调度器停止不会永久等待，且后续 Run 不会逃逸启动。
func TestRenewalSchedulerStopBeforeRunIsIdempotent(t *testing.T) {
	// store、cleanup 保存调度器所需的本地测试数据库及其清理函数。
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// scheduler 保存尚未启动、用于验证先停止后启动语义的续期调度器。
	scheduler := NewScheduler(store, nil, nil, nil)
	// stopCtx、cancel 限制停止等待时间，防止回归测试在错误实现下永久阻塞。
	stopCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// err 表示尚未启动调度器首次停止的结果。
	if err := scheduler.StopContext(stopCtx); err != nil {
		t.Fatalf("先停止尚未启动调度器失败: %v", err)
	}
	// repeatCtx、repeatCancel 验证重复停止保持幂等。
	repeatCtx, repeatCancel := context.WithTimeout(context.Background(), time.Second)
	defer repeatCancel()
	// err 表示尚未启动调度器重复停止的结果。
	if err := scheduler.StopContext(repeatCtx); err != nil {
		t.Fatalf("重复停止尚未启动调度器失败: %v", err)
	}
	// scheduler.Run 不应在显式停止后创建运行 worker。
	scheduler.Run(context.Background())
	// waitCtx、waitCancel 验证停止信号已经完成登记且可立即等待。
	waitCtx, waitCancel := context.WithTimeout(context.Background(), time.Second)
	defer waitCancel()
	// err 表示先停止后的调度器等待结果。
	if err := scheduler.WaitContext(waitCtx); err != nil {
		t.Fatalf("先停止后的 WaitContext 失败: %v", err)
	}
}

// TestRenewalSchedulerStopZeroValueIsNoop 验证零值调度器停止不会因缺少完成通道而 panic。
func TestRenewalSchedulerStopZeroValueIsNoop(t *testing.T) {
	// scheduler 保存未通过构造函数初始化、用于验证零值兼容性的调度器。
	scheduler := &Scheduler{}
	// ctx、cancel 限制停止等待时间，防止回归测试在错误实现下永久阻塞。
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// err 表示零值调度器的停止结果。
	if err := scheduler.StopContext(ctx); err != nil {
		t.Fatalf("零值调度器停止失败: %v", err)
	}
}

// TestPendingAPIRenewDoesNotInvokeFailingRestarter 验证迟到响应不能触发潜在失败的重启回调或覆盖超时原因。
func TestPendingAPIRenewDoesNotInvokeFailingRestarter(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-restart-failure", "unb=1; havana_lgc_exp="+futureSchedulerMillis())
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(30 * time.Millisecond)
		http.SetCookie(w, &http.Cookie{Name: "sdkSilent", Value: futureSchedulerMillis(), Path: "/"})
		_, _ = w.Write([]byte(`{"content":{"data":{"processFinished":true,"resultCode":100}}}`))
	}))
	defer srv.Close()
	// starter 用于本次流程后续判断的starter
	starter := &schedulerContextStarter{err: errors.New("restart failed")}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, starter, nil, nil)
	s.api = apirenew.Service{HTTPClient: srv.Client(), SilentHasLoginURL: srv.URL, RetryDelay: -1, PromiseTimeout: 5 * time.Millisecond}
	s.apiCookieRenewOne(context.Background(), "batch-restart-failure", account)
	// deadline 用于本次流程后续判断的deadline
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		// log 用于本次流程后续判断的log
		log := lastAPIRenewLog(t, store, account.ID)
		if log.status != "pending" {
			if log.status != "failed" || !strings.Contains(log.errorMessage, "超时") || starter.restarts.Load() != 0 {
				t.Fatalf("Promise 超时终态异常: %+v", log)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("迟到续期没有写入 Promise 超时终态")
}

// futureSchedulerMillis 封装futureSchedulerMillis业务协调。
func futureSchedulerMillis() string {
	return strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
}

// TestAPIRenewCompatibilitySettingsUseSingleRunner 封装TestAPIRenewCompatibility设置UseSingleRunner业务协调。
func TestAPIRenewCompatibilitySettingsUseSingleRunner(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx、cancel 用于本次流程后续判断的ctx、cancel
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// expire 用于本次流程后续判断的expire
	expire := futureSchedulerMillis()
	createSchedulerAccount(t, store, "cid-single-runner", "unb=1; havana_lgc_exp="+expire)
	// key 表示当前遍历过程中的key
	for _, key := range []string{apiCookieRenewEnabledSetting, cookiesRefreshEnabledSetting} {
		if // err 用于本次流程后续判断的err
		err := store.Settings.Set(ctx, key, "true"); err != nil {
			t.Fatal(err)
		}
	}
	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, apiCookieRenewIntervalSetting, "10s"); err != nil {
		t.Fatal(err)
	}
	// requests 用于本次流程后续判断的请求列表
	var requests atomic.Int32
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"content":{"data":{"processFinished":true,"resultCode":100}}}`))
	}))
	defer srv.Close()
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil)
	s.api = apirenew.Service{HTTPClient: srv.Client(), SilentHasLoginURL: srv.URL, RetryDelay: -1}
	s.Run(ctx)
	// deadline 用于本次流程后续判断的deadline
	deadline := time.Now().Add(time.Second)
	for requests.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	if // got 用于本次流程后续判断的got
	got := requests.Load(); got != 1 {
		t.Fatalf("新旧配置同时开启只能启动一个续期任务，请求数=%d", got)
	}
}

// TestSchedulerDefaultsMatchUpstreamConfig 封装TestSchedulerDefaultsMatchUpstream配置业务协调。
func TestSchedulerDefaultsMatchUpstreamConfig(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil)

	if s.settingEnabled(ctx, loginRenewEnabledSetting, false) {
		t.Fatal("login_renew 未配置时应默认关闭")
	}
	if s.settingEnabled(ctx, cookiesRefreshEnabledSetting, false) {
		t.Fatal("cookies_refresh 未配置时应默认关闭")
	}
	if !s.settingEnabled(ctx, apiCookieRenewEnabledSetting, true) {
		t.Fatal("api_cookie_renew 未配置时应默认开启")
	}
}

// TestAPICookieRenewFailureNotifiesOnlyAtThirdConsecutiveFailure 封装TestAPI登录凭证RenewFailureNotifiesOnlyAtThirdConsecutiveFailure业务协调。
func TestAPICookieRenewFailureNotifiesOnlyAtThirdConsecutiveFailure(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// notifier 用于本次流程后续判断的notifier
	notifier := &schedulerFakeNotifier{}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil, notifier)
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	for // i 用于本次流程后续判断的i
	i := 0; i < 3; i++ {
		s.addAPILog(ctx, db.RenewalLog{BatchID: "batch", CookieID: "cid-failure", Status: "failed", ErrorMessage: "接口超时"})
	}
	if notifier.calls.Load() != 1 {
		t.Fatalf("连续三次失败应通知 1 次，实际 %d", notifier.calls.Load())
	}
	if notifier.title == "" || !strings.Contains(notifier.message, "连续失败 3 次") {
		t.Fatalf("通知内容异常: title=%q body=%q", notifier.title, notifier.message)
	}
	s.addAPILog(ctx, db.RenewalLog{BatchID: "batch", CookieID: "cid-failure", Status: "failed", ErrorMessage: "接口超时"})
	if notifier.calls.Load() != 1 {
		t.Fatalf("连续第四次失败不应重复通知，实际 %d", notifier.calls.Load())
	}
}

// TestLoginRenewPreservesValidTokenCache 封装Test登录RenewPreserves有效令牌Cache业务协调。
func TestLoginRenewPreservesValidTokenCache(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-login-renew", "unb=1; _m_h5_tk=old_1")
	if // err 用于本次流程后续判断的err
	err := store.Tokens.Save(ctx, account.ID, "did-stable", "cached-token", time.Now().Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "_m_h5_tk", Value: "new_1"})
		_, _ = w.Write([]byte(`{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"],"data":{}}`))
	}))
	defer srv.Close()

	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil)
	s.mtop = &mtop.ClientImpl{HTTPClient: srv.Client(), LoginUserURL: srv.URL}
	s.loginRenewOne(ctx, "batch-login-renew", account)

	// token、err 用于本次流程后续判断的token、err
	token, err := store.Tokens.Get(ctx, account.ID)
	if err != nil || token.AccessToken != "cached-token" {
		t.Fatalf("login_renew 不得删除有效 token 缓存: token=%+v err=%v", token, err)
	}
	// updated、err 用于本次流程后续判断的updated、err
	updated, err := store.Cookies.GetValue(ctx, account.ID)
	if err != nil || !strings.Contains(updated, "_m_h5_tk=new_1") {
		t.Fatalf("login_renew Cookie 未保存: %q err=%v", updated, err)
	}
	// data、dataErr 是检查后的凭证视图及读取错误。
	data, dataErr := store.Cookies.GetCookieRuntimeData(ctx, account.ID)
	if dataErr != nil || data.LoginConfirmedAt == 0 || data.SessionRenewedAt != 0 {
		t.Fatalf("平台确认登录有效时应只记录确认时间: 确认=%d 续期=%d err=%v", data.LoginConfirmedAt, data.SessionRenewedAt, dataErr)
	}
}

// TestLoginRenewSessionExpiredStartsImmediateRecovery 封装Test登录Renew会话ExpiredStartsImmediateRecovery业务协调。
func TestLoginRenewSessionExpiredStartsImmediateRecovery(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-login-session-expired", "unb=1; _m_h5_tk=old_1")
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"],"data":{}}`))
	}))
	defer srv.Close()
	// refresher 用于本次流程后续判断的refresher
	refresher := &schedulerFakePasswordRefresher{}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, refresher, nil)
	s.mtop = &mtop.ClientImpl{HTTPClient: srv.Client(), LoginUserURL: srv.URL}

	s.loginRenewOne(ctx, "batch-login-session-expired", account)

	if // got 用于本次流程后续判断的got
	got := refresher.calls.Load(); got != 1 {
		t.Fatalf("session 过期应在登录态检查返回后立即触发一次续期，calls=%d", got)
	}
	// data、dataErr 是检查后的凭证视图及读取错误。
	data, dataErr := store.Cookies.GetCookieRuntimeData(ctx, account.ID)
	if dataErr != nil || data.LoginConfirmedAt != 0 {
		t.Fatalf("登录失效时不得记录确认时间: 确认=%d err=%v", data.LoginConfirmedAt, dataErr)
	}
}

// TestLoginRenewPersistsAuthoritativeSessionBeforeParseError 封装Test登录RenewPersistsAuthoritative会话BeforeParse错误业务协调。
func TestLoginRenewPersistsAuthoritativeSessionBeforeParseError(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-login-session-error",
		"flat_leak=must-not-send; unb=1; _m_h5_tk=flat_old_1")
	// snapshot 用于本次流程后续判断的snapshot
	snapshot := []cookierefresh.BrowserCookie{
		{Name: "unb", Value: "1", Domain: ".goofish.com", Path: "/", Secure: true},
		{Name: "_m_h5_tk", Value: "snapshot_old_1", Domain: ".goofish.com", Path: "/", Secure: true},
		{Name: "document_only", Value: "doc", Domain: "www.goofish.com", Path: "/im", Secure: true},
		{Name: "api_only", Value: "api", Domain: "h5api.m.goofish.com", Path: "/h5", Secure: true, HTTPOnly: true},
	}
	// metadata 用于本次流程后续判断的metadata
	metadata := cookierefresh.MetadataWithSnapshot(`{"preserved":"yes"}`, snapshot)
	if // err 用于本次流程后续判断的err
	err := store.Cookies.UpdateRenewalCookie(ctx, account.ID, account.Value, metadata, 1); err != nil {
		t.Fatal(err)
	}

	// requestCookie 用于本次流程后续判断的请求登录凭证
	var requestCookie string
	// client 用于本次流程后续判断的client
	client := &http.Client{Transport: schedulerRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		requestCookie = req.Header.Get("Cookie")
		return &http.Response{
			StatusCode: http.StatusOK,
			Header: http.Header{"Set-Cookie": []string{
				"_m_h5_tk=snapshot_new_2; Domain=.goofish.com; Path=/; Secure",
				"api_rotated=new; Path=/h5; Secure; HttpOnly",
			}},
			Body:    io.NopCloser(strings.NewReader(`{"ret":`)),
			Request: req,
		}, nil
	})}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil)
	s.mtop = &mtop.ClientImpl{HTTPClient: client, LoginUserURL: mtop.LoginUserAPI}
	s.loginRenewOne(ctx, "batch-login-session-error", account)

	// want 表示当前遍历过程中的want
	for _, want := range []string{"unb=1", "_m_h5_tk=snapshot_old_1", "api_only=api"} {
		if !strings.Contains(requestCookie, want) {
			t.Fatalf("请求 Cookie %q 未使用加锁后重读的权威 Jar，缺少 %q", requestCookie, want)
		}
	}
	// unwanted 表示当前遍历过程中的unwanted
	for _, unwanted := range []string{"flat_leak=", "document_only="} {
		if strings.Contains(requestCookie, unwanted) {
			t.Fatalf("请求 Cookie %q 泄漏了错误作用域 %q", requestCookie, unwanted)
		}
	}

	// detail、err 用于本次流程后续判断的detail、err
	detail, err := store.Cookies.GetDetails(ctx, account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail.Value, "_m_h5_tk=snapshot_new_2") || strings.Contains(detail.Value, "flat_leak=") {
		t.Fatalf("正文解析失败后未优先持久化响应 Cookie Jar: %q", detail.Value)
	}
	if !strings.Contains(detail.MetadataJSON, `"preserved":"yes"`) {
		t.Fatalf("持久化 Jar 时丢失原 metadata: %s", detail.MetadataJSON)
	}
	// gotSnapshot、ok 用于本次流程后续判断的gotSnapshot、ok
	gotSnapshot, ok := cookierefresh.SnapshotFromMetadataOK(detail.MetadataJSON)
	if !ok {
		t.Fatalf("响应后权威 snapshot 丢失: %s", detail.MetadataJSON)
	}
	// values 用于本次流程后续判断的values
	values := make(map[string]string, len(gotSnapshot))
	// cookie 表示当前遍历过程中的登录凭证
	for _, cookie := range gotSnapshot {
		values[cookie.Name+"|"+cookie.Domain+"|"+cookie.Path] = cookie.Value
	}
	if values["_m_h5_tk|.goofish.com|/"] != "snapshot_new_2" ||
		values["api_rotated|h5api.m.goofish.com|/h5"] != "new" ||
		values["document_only|www.goofish.com|/im"] != "doc" {
		t.Fatalf("响应后 snapshot 作用域不完整: %+v", gotSnapshot)
	}
}

// TestSchedulerSettingEnabledOverrides 封装TestScheduler设置启用状态Overrides业务协调。
func TestSchedulerSettingEnabledOverrides(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil)

	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, loginRenewEnabledSetting, "enabled"); err != nil {
		t.Fatalf("Set enabled: %v", err)
	}
	if !s.settingEnabled(ctx, loginRenewEnabledSetting, false) {
		t.Fatal("enabled 应开启任务")
	}
	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, loginRenewEnabledSetting, "off"); err != nil {
		t.Fatalf("Set off: %v", err)
	}
	if s.settingEnabled(ctx, loginRenewEnabledSetting, true) {
		t.Fatal("off 应关闭任务")
	}
}

// TestSchedulerSettingIntervalOverrides 封装TestScheduler设置IntervalOverrides业务协调。
func TestSchedulerSettingIntervalOverrides(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil)

	if // got 用于本次流程后续判断的got
	got := s.settingInterval(ctx, loginRenewIntervalSetting, loginRenewInterval); got != loginRenewInterval {
		t.Fatalf("未配置间隔应返回默认值: %s", got)
	}
	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, loginRenewIntervalSetting, "30"); err != nil {
		t.Fatalf("Set seconds: %v", err)
	}
	if // got 用于本次流程后续判断的got
	got := s.settingInterval(ctx, loginRenewIntervalSetting, loginRenewInterval); got != 30*time.Second {
		t.Fatalf("秒数间隔=%s want 30s", got)
	}
	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, loginRenewIntervalSetting, "2m"); err != nil {
		t.Fatalf("Set duration: %v", err)
	}
	if // got 用于本次流程后续判断的got
	got := s.settingInterval(ctx, loginRenewIntervalSetting, loginRenewInterval); got != 2*time.Minute {
		t.Fatalf("duration 间隔=%s want 2m", got)
	}
	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, loginRenewIntervalSetting, "-1"); err != nil {
		t.Fatalf("Set invalid: %v", err)
	}
	if // got 用于本次流程后续判断的got
	got := s.settingInterval(ctx, loginRenewIntervalSetting, loginRenewInterval); got != loginRenewInterval {
		t.Fatalf("非法间隔应回退默认值: %s", got)
	}
}

// TestSchedulerSettingIntOverrides 封装TestScheduler设置IntOverrides业务协调。
func TestSchedulerSettingIntOverrides(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil)

	if // got 用于本次流程后续判断的got
	got := s.settingInt(ctx, "missing_int", 10); got != 10 {
		t.Fatalf("missing setting=%d want 10", got)
	}
	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, "renewal_log_retention_days", "20"); err != nil {
		t.Fatalf("Set int: %v", err)
	}
	if // got 用于本次流程后续判断的got
	got := s.settingInt(ctx, "renewal_log_retention_days", 10); got != 20 {
		t.Fatalf("setting int=%d want 20", got)
	}
	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, "renewal_log_retention_days", "-1"); err != nil {
		t.Fatalf("Set invalid: %v", err)
	}
	if // got 用于本次流程后续判断的got
	got := s.settingInt(ctx, "renewal_log_retention_days", 10); got != 10 {
		t.Fatalf("invalid setting int=%d want 10", got)
	}
}

// TestRenewalCleanupLogsUsesRetentionDays 封装TestRenewalCleanupLogsUsesRetentionDays业务协调。
func TestRenewalCleanupLogsUsesRetentionDays(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := createSchedulerAccount(t, store, "cid-cleanup", "unb=1")
	_ = cookie

	// table 表示当前遍历过程中的table
	for _, table := range []string{
		"scheduled_cookies_refresh_log",
		"scheduled_login_renew_log",
		"scheduled_api_cookie_renew_log",
	} {
		if // err 用于本次流程后续判断的err
		_, err := store.DB.ExecContext(ctx,
			`INSERT INTO `+table+` (batch_id, cookie_id, status, created_at) VALUES ('old', 'cid-cleanup', 'failed', datetime('now','-20 days'))`); err != nil {
			t.Fatalf("insert old %s: %v", table, err)
		}
		if // err 用于本次流程后续判断的err
		_, err := store.DB.ExecContext(ctx,
			`INSERT INTO `+table+` (batch_id, cookie_id, status, created_at) VALUES ('new', 'cid-cleanup', 'success', CURRENT_TIMESTAMP)`); err != nil {
			t.Fatalf("insert new %s: %v", table, err)
		}
	}
	if // err 用于本次流程后续判断的err
	err := store.Settings.Set(ctx, "renewal_log_retention_days", "10"); err != nil {
		t.Fatalf("set retention: %v", err)
	}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, nil, nil)
	s.cleanupExpiredLogs(ctx)
	// table 表示当前遍历过程中的table
	for _, table := range []string{
		"scheduled_cookies_refresh_log",
		"scheduled_login_renew_log",
		"scheduled_api_cookie_renew_log",
	} {
		// oldRows、newRows 用于本次流程后续判断的oldRows、newRows
		var oldRows, newRows int
		if // err 用于本次流程后续判断的err
		err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE batch_id='old'`).Scan(&oldRows); err != nil {
			t.Fatalf("count old %s: %v", table, err)
		}
		if // err 用于本次流程后续判断的err
		err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE batch_id='new'`).Scan(&newRows); err != nil {
			t.Fatalf("count new %s: %v", table, err)
		}
		if oldRows != 0 || newRows != 1 {
			t.Fatalf("%s cleanup old=%d new=%d, want old=0 new=1", table, oldRows, newRows)
		}
	}
}

// TestAPICookieRenewOneSkipsExpiredLongLoginWithoutEscalation 封装TestAPI登录凭证RenewOneSkipsExpiredLong登录WithoutEscalation业务协调。
func TestAPICookieRenewOneSkipsExpiredLongLoginWithoutEscalation(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-expired", "unb=1; cookie2=c2")
	// refresher 用于本次流程后续判断的refresher
	refresher := &schedulerFakePasswordRefresher{}
	// s 用于本次流程后续判断的s
	s := NewScheduler(store, nil, refresher, nil)
	s.apiCookieRenewOne(ctx, "batch-expired", account)

	if refresher.calls.Load() != 0 {
		t.Fatalf("proactive renewal escalated to account recovery: %d", refresher.calls.Load())
	}
	// log 用于本次流程后续判断的log
	log := lastAPIRenewLog(t, store, account.ID)
	if log.status != "skipped" || !strings.Contains(log.stepDetails, "long_login_expired") {
		t.Fatalf("expired long login log=%+v", log)
	}
}

// TestAPICookieRenewOneUsesSingleSilentRequestAndSavesCookies 封装TestAPI登录凭证RenewOneUsesSingleSilent请求AndSavesCookies业务协调。
func TestAPICookieRenewOneUsesSingleSilentRequestAndSavesCookies(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// expire 用于本次流程后续判断的expire
	expire := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	// account 用于本次流程后续判断的账号
	account := createSchedulerAccount(t, store, "cid-silent", "unb=1; cookie2=c2; havana_lgc_exp="+expire)
	// refresher 用于本次流程后续判断的refresher
	refresher := &schedulerFakePasswordRefresher{}
	// starter 用于本次流程后续判断的starter
	starter := &schedulerFakeStarter{}
	// requests 用于本次流程后续判断的请求列表
	var requests atomic.Int32
	// srv 用于本次流程后续判断的srv
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.SetCookie(w, &http.Cookie{Name: "sdkSilent", Value: strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)})
		_, _ = w.Write([]byte(`{"content":{"data":{"processFinished":true,"resultCode":100}},"marker":"single-silent"}`))
	}))
	defer srv.Close()

	// s 用于本次流程后续判断的s
	s := NewScheduler(store, starter, refresher, nil)
	s.api = schedulerRenewServiceFromServer(srv)
	s.apiCookieRenewOne(ctx, "batch-silent", account)

	if requests.Load() != 1 || refresher.calls.Load() != 0 {
		t.Fatalf("requests=%d recovery=%d", requests.Load(), refresher.calls.Load())
	}
	if starter.restarts.Load() != 1 || starter.starts.Load() != 0 {
		t.Fatalf("官网静默续期成功应模拟 reload 重建运行时: starts=%d restarts=%d", starter.starts.Load(), starter.restarts.Load())
	}
	// got、err 用于本次流程后续判断的got、err
	got, err := store.Cookies.GetValue(ctx, account.ID)
	if err != nil || !strings.Contains(got, "sdkSilent=") {
		t.Fatalf("silent Cookie not saved: value=%q err=%v", got, err)
	}
	// log 用于本次流程后续判断的log
	log := lastAPIRenewLog(t, store, account.ID)
	if log.status != "cookie_updated" || log.requestCount != 1 || !strings.Contains(log.responseContent, "single-silent") {
		t.Fatalf("silent renewal log=%+v", log)
	}
}
