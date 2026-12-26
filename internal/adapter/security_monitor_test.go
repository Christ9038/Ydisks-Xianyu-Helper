package adapter

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	securityapp "xianyu-go/internal/application/security"
	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/egress"
	"xianyu-go/internal/xianyu/mtop"
)

// fakeSecurityClient 同时满足 mtop.Client 与 mtop.SecurityCenterFetcher，供安全中心轮询测试注入。
type fakeSecurityClient struct {
	// page 是 FetchViolationListPage 返回的违规页。
	page *mtop.ViolationPage
	// pageErr 是 FetchViolationListPage 返回的错误。
	pageErr error
	// score 是 FetchSecurityScore 返回的闲气值。
	score *mtop.SecurityScore
	// scoreErr 是 FetchSecurityScore 返回的错误。
	scoreErr error
	// onFetch 在返回违规页前执行，用于模拟请求期间的 Cookie 轮换或并发登录。
	onFetch func(context.Context)
	// calls 记录 FetchViolationListPage 的调用次数。
	calls int
}

// FetchUserProfile 是 mtop.Client 的空实现，安全中心轮询测试不调用。
func (f *fakeSecurityClient) FetchUserProfile(context.Context, string) (*mtop.UserProfileResult, error) {
	return nil, nil
}

// ConsignContext 是 mtop.Client 的空实现，安全中心轮询测试不调用。
func (f *fakeSecurityClient) ConsignContext(context.Context, string, string) (bool, []string, string, error) {
	return false, nil, "", nil
}

// AdjustOrderPriceContext 是 mtop.Client 的空实现，安全中心轮询测试不调用。
func (f *fakeSecurityClient) AdjustOrderPriceContext(context.Context, string, string, int64) (bool, []string, string, error) {
	return false, nil, "", nil
}

// FetchItemsPage 是 mtop.Client 的空实现，安全中心轮询测试不调用。
func (f *fakeSecurityClient) FetchItemsPage(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return nil, nil
}

// FetchAllItems 是 mtop.Client 的空实现，安全中心轮询测试不调用。
func (f *fakeSecurityClient) FetchAllItems(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return nil, nil
}

// PublishItem 是 mtop.Client 的空实现，安全中心轮询测试不调用。
func (f *fakeSecurityClient) PublishItem(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
	return nil, nil
}

// RefreshTokenWithDeviceIDContext 是 mtop.Client 的空实现，安全中心轮询测试不调用。
func (f *fakeSecurityClient) RefreshTokenWithDeviceIDContext(context.Context, string, string) (*mtop.RefreshResult, error) {
	return nil, nil
}

// FetchViolationListPage 返回注入的违规页并累计调用次数。
func (f *fakeSecurityClient) FetchViolationListPage(ctx context.Context, _ string, _, _ int, _ string) (*mtop.ViolationPage, error) {
	f.calls++
	if f.onFetch != nil {
		f.onFetch(ctx)
	}
	return f.page, f.pageErr
}

// FetchSecurityScore 返回注入的闲气值。
func (f *fakeSecurityClient) FetchSecurityScore(context.Context, string) (*mtop.SecurityScore, error) {
	return f.score, f.scoreErr
}

// fakeNotifyRepository 满足 notify.Repository，记录入队并允许注入失败。
type fakeNotifyRepository struct {
	// enqueueErr 是 EnqueueOutbox 返回的错误。
	enqueueErr error
	// eventTypes 是渠道的事件订阅配置，空串表示订阅全部事件。
	eventTypes string
	// enqueued 累计成功入队次数。
	enqueued int
}

// AccountChannels 返回一个订阅全部事件的渠道，覆盖 violation_detected。
func (r *fakeNotifyRepository) AccountChannels(context.Context, string) ([]db.NotificationChannel, error) {
	return []db.NotificationChannel{{ID: 1, Type: "webhook", EventTypes: r.eventTypes}}, nil
}

// EnqueueOutbox 记录成功入队次数或返回注入的失败。
func (r *fakeNotifyRepository) EnqueueOutbox(context.Context, []db.NotificationOutboxInput) error {
	if r.enqueueErr != nil {
		return r.enqueueErr
	}
	r.enqueued++
	return nil
}

// DueOutboxChannels 是 notify.Repository 的空实现，安全中心轮询测试不调用。
func (r *fakeNotifyRepository) DueOutboxChannels(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}

// ClaimOutbox 是 notify.Repository 的空实现，安全中心轮询测试不调用。
func (r *fakeNotifyRepository) ClaimOutbox(context.Context, string, time.Time, int, ...int64) ([]db.NotificationOutboxMessage, error) {
	return nil, nil
}

// GetChannel 是 notify.Repository 的空实现，安全中心轮询测试不调用。
func (r *fakeNotifyRepository) GetChannel(context.Context, int64) (*db.NotificationChannel, error) {
	return nil, nil
}

// CompleteOutbox 是 notify.Repository 的空实现，安全中心轮询测试不调用。
func (r *fakeNotifyRepository) CompleteOutbox(context.Context, int64, string) (bool, error) {
	return false, nil
}

// MarkOutboxUncertain 是 notify.Repository 的空实现，安全中心轮询测试不调用。
func (r *fakeNotifyRepository) MarkOutboxUncertain(context.Context, int64, string, string) (bool, error) {
	return false, nil
}

// RetryOutbox 是 notify.Repository 的空实现，安全中心轮询测试不调用。
func (r *fakeNotifyRepository) RetryOutbox(context.Context, int64, string, string, int64, bool) (bool, error) {
	return false, nil
}

// GetSetting 是 notify.Repository 的空实现，安全中心轮询测试不调用。
func (r *fakeNotifyRepository) GetSetting(context.Context, string) (string, error) {
	return "", nil
}

// newTestMonitor 构造一个使用假平台客户端与假通知仓储的轮询 worker。
func newTestMonitor(t *testing.T, client *fakeSecurityClient, repo *fakeNotifyRepository, now time.Time) (*SecurityMonitor, *db.Store, func()) {
	t.Helper()
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	// notifier 是使用假仓储构造的通知器。
	notifier := notify.NewWithRepository("", repo, slog.New(slog.NewTextHandler(nilWriter{}, nil)))
	// monitor 是待测的安全中心轮询 worker。
	monitor := NewSecurityMonitor(store, func() mtop.Client { return client }, notifier, slog.Default(), nil, nil, time.Minute)
	monitor.now = func() time.Time { return now }
	return monitor, store, cleanup
}

// nilWriter 丢弃日志，避免测试输出噪声。
type nilWriter struct{}

// Write 丢弃所有输入并返回其长度。
func (nilWriter) Write(p []byte) (int, error) { return len(p), nil }

// violation 构造一条违规记录。
func violation(punishID string, punishTime int64, status int) mtop.Violation {
	return mtop.Violation{
		PunishID:   punishID,
		Title:      "发布违禁商品信息",
		PunishTime: punishTime,
		Status:     status,
		StatusText: "处罚中",
	}
}

// TestSecurityMonitorBaselineAndNewViolation 验证空列表建基线后，首条违规会通知，历史违规不通知，
// 且违规时间（而非编号）决定新旧：编号更小但时间更新的违规也会通知。
func TestSecurityMonitorBaselineAndNewViolation(t *testing.T) {
	// now 是基线时点对应的时间。
	now := time.Unix(1_800_000_000, 0)
	// baselineMs 是基线时点（毫秒）。
	baselineMs := now.UnixMilli()
	// client 是返回空违规列表的假平台客户端。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{}}}
	// repo 是记录入队的假通知仓储。
	repo := &fakeNotifyRepository{}
	// monitor、cleanup 是待测 worker 及释放函数。
	monitor, _, cleanup := newTestMonitor(t, client, repo, now)
	defer cleanup()

	// ctx 是测试上下文。
	ctx := context.Background()
	// 首次读取：空列表建基线，不通知。
	monitor.scanAccount(ctx, "cid")
	if repo.enqueued != 0 {
		t.Fatalf("空列表建基线不应通知，实际入队 %d 次", repo.enqueued)
	}
	// 首条违规：时间晚于基线（编号虽小，仍按时间判定为新）。
	client.page = &mtop.ViolationPage{Items: []mtop.Violation{violation("10", baselineMs+1000, 0)}}
	monitor.scanAccount(ctx, "cid")
	if repo.enqueued != 1 {
		t.Fatalf("首条违规应通知一次，实际 %d 次", repo.enqueued)
	}
	// 历史违规：远早于基线的未见编号（后移进第 1 页），不通知。
	client.page = &mtop.ViolationPage{Items: []mtop.Violation{violation("20", baselineMs-baselineGrace.Milliseconds()-1, 0)}}
	monitor.scanAccount(ctx, "cid")
	if repo.enqueued != 1 {
		t.Fatalf("历史违规不应通知，实际 %d 次", repo.enqueued)
	}
	// 已通知过的编号不再重复通知。
	client.page = &mtop.ViolationPage{Items: []mtop.Violation{violation("10", baselineMs+1000, 0)}}
	monitor.scanAccount(ctx, "cid")
	if repo.enqueued != 1 {
		t.Fatalf("已通知编号不应重复通知，实际 %d 次", repo.enqueued)
	}
}

// TestSecurityMonitorEnqueueFailureRetries 验证通知入队失败时不标记已通知，下一轮重试。
func TestSecurityMonitorEnqueueFailureRetries(t *testing.T) {
	// now 是基线时点对应的时间。
	now := time.Unix(1_800_000_000, 0)
	// baselineMs 是基线时点（毫秒）。
	baselineMs := now.UnixMilli()
	// client 是返回空违规列表的假平台客户端。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{}}}
	// repo 是注入入队失败的假通知仓储。
	repo := &fakeNotifyRepository{enqueueErr: errors.New("outbox 写失败")}
	// monitor、cleanup 是待测 worker 及释放函数。
	monitor, _, cleanup := newTestMonitor(t, client, repo, now)
	defer cleanup()

	// ctx 是测试上下文。
	ctx := context.Background()
	monitor.scanAccount(ctx, "cid") // 建基线
	client.page = &mtop.ViolationPage{Items: []mtop.Violation{violation("30", baselineMs+1000, 0)}}
	monitor.scanAccount(ctx, "cid")
	if repo.enqueued != 0 {
		t.Fatalf("入队失败不应计入成功，实际 %d 次", repo.enqueued)
	}
	// 恢复入队后，同一条违规应重试成功。
	repo.enqueueErr = nil
	monitor.scanAccount(ctx, "cid")
	if repo.enqueued != 1 {
		t.Fatalf("入队恢复后应重试成功，实际 %d 次", repo.enqueued)
	}
}

// TestSecurityHoldBlocksAfterRisk 验证风控错误会登记账号阻断，普通网络错误不阻断。
func TestSecurityHoldBlocksAfterRisk(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// hold 是待测的安全中心轮询阻断记录。
	hold := NewSecurityHold(store)
	// ctx 是测试上下文。
	ctx := context.Background()
	// 普通网络错误不阻断。
	if hold.Note(db.CookiePlatformRuntimeData{ID: "cid"}, errors.New("connection reset")) || hold.Paused(ctx, "cid") {
		t.Fatal("普通网络错误不应阻断账号")
	}
	// risk 是平台风控错误。
	risk := errors.New("mtop 错误: RGV587_ERROR::SM")
	if !hold.Note(db.CookiePlatformRuntimeData{ID: "cid"}, risk) || !hold.Paused(ctx, "cid") {
		t.Fatal("风控应阻断账号")
	}
	if hold.Paused(ctx, "other") {
		t.Fatal("风控只应阻断当前账号")
	}
}

// rotateSecurityCookie 模拟平台响应轮换签名令牌 Cookie。
func rotateSecurityCookie(ctx context.Context) {
	mtop.CookieSessionFromContext(ctx).ReplaceSnapshot([]cookierefresh.BrowserCookie{
		{Name: "unb", Value: "1", Domain: ".goofish.com", Path: "/"},
		{Name: "_m_h5_tk", Value: "rotated", Domain: ".goofish.com", Path: "/"},
	})
}

// securityCookieValue 读取测试账号当前保存的扁平 Cookie。
func securityCookieValue(t *testing.T, store *db.Store) string {
	t.Helper()
	// detail、err 是账号凭证视图及读取错误。
	detail, err := store.Cookies.GetCookiePlatformRuntimeData(context.Background(), "cid")
	if err != nil {
		t.Fatal(err)
	}
	return detail.Value
}

// saveSecurityCookie 模拟登录流程保存新的账号凭证。
func saveSecurityCookie(t *testing.T, store *db.Store, value string) {
	t.Helper()
	// ctx 是夹具写入上下文。
	ctx := context.Background()
	// admin、err 是账号所属用户及读取错误。
	admin, err := store.Users.GetByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	// saveErr 是凭证写入错误。
	if saveErr := store.Cookies.Save(ctx, "cid", value, admin.ID); saveErr != nil {
		t.Fatal(saveErr)
	}
}

// TestSecurityMonitorPersistsRotatedCookie 验证请求成功和失败时都写回轮换的 Cookie，并在释放账号锁后同步运行时。
func TestSecurityMonitorPersistsRotatedCookie(t *testing.T) {
	// pageErr 是当前用例注入的列表请求错误，nil 表示请求成功。
	for _, pageErr := range []error{nil, errors.New("connection reset")} {
		// client 在请求期间轮换 Cookie。
		client := &fakeSecurityClient{page: &mtop.ViolationPage{}, pageErr: pageErr, onFetch: rotateSecurityCookie}
		// monitor、store、cleanup 是待测 worker、数据库及释放函数。
		monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Unix(1_800_000_000, 0))
		// notified 保存同步给运行时的 Cookie。
		var notified []string
		monitor.updateRunningCookie = func(_ context.Context, id, value string) {
			// 能再次取得账号锁，证明通知发生在释放锁之后。
			store.LockAccountCredentials(id)()
			notified = append(notified, value)
		}
		monitor.scanAccount(context.Background(), "cid")
		// saved 是写回后的扁平 Cookie。
		saved := securityCookieValue(t, store)
		if !strings.Contains(saved, "_m_h5_tk=rotated") || len(notified) != 1 || notified[0] != saved {
			t.Errorf("pageErr=%v：Cookie 未写回或未同步运行时，同步次数=%d", pageErr, len(notified))
		}
		cleanup()
	}
}

// TestSecurityMonitorKeepsConcurrentLogin 验证请求期间重新登录时不覆盖新凭证，且新凭证满最短时长后即可恢复轮询。
func TestSecurityMonitorKeepsConcurrentLogin(t *testing.T) {
	// now 是可推进的测试时间。
	now := time.Unix(1_800_000_000, 0)
	// client 返回风控错误，同时轮换旧会话的 Cookie。
	client := &fakeSecurityClient{pageErr: errors.New("mtop 错误: RGV587_ERROR::SM")}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, now)
	defer cleanup()
	monitor.hold.now = func() time.Time { return now }
	monitor.updateRunningCookie = func(context.Context, string, string) { t.Error("凭证已变化时不应同步旧会话") }
	client.onFetch = func(ctx context.Context) {
		rotateSecurityCookie(ctx)
		saveSecurityCookie(t, store, "unb=1; cookie2=relogin; _m_h5_tk=fresh")
	}
	monitor.scanAccount(context.Background(), "cid")
	if !strings.Contains(securityCookieValue(t, store), "cookie2=relogin") {
		t.Fatal("轮询覆盖了请求期间更新的登录凭证")
	}
	if !monitor.hold.Paused(context.Background(), "cid") {
		t.Fatal("写回被放弃时仍应登记风控阻断")
	}
	now = now.Add(securityHoldMinimum)
	if monitor.hold.Paused(context.Background(), "cid") {
		t.Fatal("请求期间已重新登录，满最短时长后应解除")
	}
}

// TestSecurityMonitorStopsAfterRisk 验证风控后停止请求，凭证变化且满 30 分钟才恢复。
func TestSecurityMonitorStopsAfterRisk(t *testing.T) {
	// ctx、now 是测试上下文与可推进的时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// client 在风控响应中同时轮换 Cookie，该轮换不得解除阻断。
	client := &fakeSecurityClient{pageErr: errors.New("mtop 错误: RGV587_ERROR::SM"), onFetch: rotateSecurityCookie}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, now)
	defer cleanup()
	monitor.hold.now = func() time.Time { return now }
	monitor.scan(ctx)
	now = now.Add(time.Hour)
	monitor.scan(ctx)
	if client.calls != 1 {
		t.Fatalf("凭证未变化时不得继续请求，calls=%d", client.calls)
	}
	saveSecurityCookie(t, store, "unb=1; cookie2=new; _m_h5_tk=new")
	monitor.scan(ctx)
	if client.calls != 2 {
		t.Fatalf("凭证变化且满最短时长后应恢复，calls=%d", client.calls)
	}
	saveSecurityCookie(t, store, "unb=1; cookie2=newer; _m_h5_tk=newer")
	now = now.Add(securityHoldMinimum - time.Second)
	monitor.scan(ctx)
	if client.calls != 2 {
		t.Fatalf("未满 30 分钟不得恢复，calls=%d", client.calls)
	}
}

// TestSecurityMonitorSkipsIneligibleAccounts 验证已暂停账号和没有违规订阅渠道的账号不发起平台请求。
func TestSecurityMonitorSkipsIneligibleAccounts(t *testing.T) {
	// ctx 是测试上下文；client 记录平台请求次数。
	ctx, client := context.Background(), &fakeSecurityClient{page: &mtop.ViolationPage{}}
	// repo 只订阅掉线事件。
	repo := &fakeNotifyRepository{eventTypes: `["` + notify.EventAccountOffline + `"]`}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, repo, time.Now())
	defer cleanup()
	monitor.scan(ctx)
	if client.calls != 0 {
		t.Fatal("没有违规订阅渠道时不应请求平台")
	}
	repo.eventTypes = ""
	// err 是暂停账号的写入错误。
	if _, err := store.Cookies.SetPause(ctx, "cid", 10); err != nil {
		t.Fatal(err)
	}
	monitor.scan(ctx)
	if client.calls != 0 {
		t.Fatal("已暂停账号不应请求平台")
	}
}

// TestSecurityMonitorDeclaresAccountScope 验证轮询请求声明账号作用域，存在代理绑定时才能按账号出站。
func TestSecurityMonitorDeclaresAccountScope(t *testing.T) {
	// scope 保存平台请求上下文中的出站账号。
	scope := ""
	// client 在请求时读取出站账号。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{}, onFetch: func(ctx context.Context) { scope = egress.AccountFrom(ctx) }}
	// monitor、cleanup 是待测 worker 及释放函数。
	monitor, _, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	monitor.scan(context.Background())
	if scope != "cid" {
		t.Fatalf("账号作用域=%q，期望 cid", scope)
	}
}

// TestSecurityMonitorNotifiesLatePublishedViolation 验证基线页的历史违规不通知；基线后才上榜但违规时间略早于基线，
// 或没有违规时间的记录仍会通知。
func TestSecurityMonitorNotifiesLatePublishedViolation(t *testing.T) {
	// ctx、now 是测试上下文与基线时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// history 是建立基线时已存在、违规时间接近基线的历史违规。
	history := violation("old", now.UnixMilli()-1000, 0)
	// client 首轮只返回历史违规。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{history}}}
	// repo 记录通知入队次数。
	repo := &fakeNotifyRepository{}
	// monitor、cleanup 是待测 worker 及释放函数。
	monitor, _, cleanup := newTestMonitor(t, client, repo, now)
	defer cleanup()
	monitor.scan(ctx)
	monitor.scan(ctx)
	if repo.enqueued != 0 {
		t.Fatalf("基线页的历史违规不应通知，实际 %d 次", repo.enqueued)
	}
	client.page.Items = []mtop.Violation{violation("late", now.UnixMilli()-120_000, 0), violation("no-time", 0, 10), history}
	monitor.scan(ctx)
	if repo.enqueued != 2 {
		t.Fatalf("延迟上榜和缺少时间的新违规都应通知，实际 %d 次", repo.enqueued)
	}
}

// TestSecurityMonitorScansTokenRiskBlockedAccount 验证已批准的例外：消息 Token 风控停止重连的账号仍按间隔扫描违规。
func TestSecurityMonitorScansTokenRiskBlockedAccount(t *testing.T) {
	// ctx 是测试上下文；client 记录平台请求次数。
	ctx, client := context.Background(), &fakeSecurityClient{page: &mtop.ViolationPage{}}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	// err 是写入消息 Token 风控阻断的错误。
	if err := store.TokenRisks.Save(ctx, db.AccountTokenRisk{CookieID: "cid", Fails: 2, HardBlocked: true}); err != nil {
		t.Fatal(err)
	}
	monitor.scan(ctx)
	if client.calls != 1 {
		t.Fatalf("消息 Token 风控不应停止违规扫描，calls=%d", client.calls)
	}
}

// securityTestQuery 返回测试账号的违规查询参数。
func securityTestQuery(t *testing.T, store *db.Store) securityapp.Query {
	t.Helper()
	// admin、err 是账号所属用户及读取错误。
	admin, err := store.Users.GetByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return securityapp.Query{UserID: admin.ID, CookieID: "cid", PageNumber: 1, PageSize: 20}
}

// TestSecurityHoldSharedBetweenQueryAndMonitor 验证页面查询与后台轮询共用阻断：任一方遇到风控，双方都不再请求平台。
func TestSecurityHoldSharedBetweenQueryAndMonitor(t *testing.T) {
	// ctx 是测试上下文；risk 是平台风控错误。
	ctx, risk := context.Background(), errors.New("mtop 错误: RGV587_ERROR::SM")
	// client 依次用于列表风控和闲气值风控两种来源。
	for _, client := range []*fakeSecurityClient{{pageErr: risk}, {page: &mtop.ViolationPage{}, scoreErr: risk}} {
		// monitor、store、cleanup 是待测 worker、数据库及释放函数。
		monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
		// repository 与轮询共用阻断记录。
		repository := NewSecurityRepository(store, monitor.client, nil, nil, nil, monitor.hold)
		// query 是页面查询参数。
		query := securityTestQuery(t, store)
		_, _ = repository.FetchViolations(ctx, query)
		monitor.scan(ctx)
		// err 是阻断期间再次查询的错误，必须保留原风控原因。
		_, err := repository.FetchViolations(ctx, query)
		if client.calls != 1 || !errors.Is(err, securityapp.ErrPlatform) || !errors.Is(err, risk) {
			t.Errorf("阻断未共享或原因丢失：calls=%d err=%v", client.calls, err)
		}
		cleanup()
	}
}

// TestSecurityQueryPersistsCookieAfterCancel 验证页面取消请求后，平台已换发的 Cookie 仍会写回。
func TestSecurityQueryPersistsCookieAfterCancel(t *testing.T) {
	// ctx、cancel 模拟浏览器随时可能取消的请求。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// client 在列表响应换发 Cookie 后立即取消请求。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{}, scoreErr: context.Canceled, onFetch: func(requestCtx context.Context) {
		rotateSecurityCookie(requestCtx)
		cancel()
	}}
	// monitor、store、cleanup 提供共用夹具。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	_, _ = NewSecurityRepository(store, monitor.client, nil, nil, nil, nil).FetchViolations(ctx, securityTestQuery(t, store))
	if !strings.Contains(securityCookieValue(t, store), "_m_h5_tk=rotated") {
		t.Fatal("请求取消后丢失了平台换发的 Cookie")
	}
}
