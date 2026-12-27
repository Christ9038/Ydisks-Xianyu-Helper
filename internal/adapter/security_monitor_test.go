package adapter

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	itemapp "xianyu-go/internal/application/items"
	securityapp "xianyu-go/internal/application/security"
	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/egress"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/renew"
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
	// detail 是 FetchViolationDetail 返回的违规详情。
	detail *mtop.ViolationDetail
	// detailErr 是 FetchViolationDetail 返回的错误。
	detailErr error
	// onDetailFetch 在返回违规详情前执行，用于模拟详情请求期间的 Cookie 轮换或凭证更新。
	onDetailFetch func(context.Context)
	// detailCalls 记录 FetchViolationDetail 的调用次数。
	detailCalls int
	// lastPunishID 记录最近一次 FetchViolationDetail 收到的违规编号。
	lastPunishID int64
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

// FetchViolationDetail 返回注入的违规详情并记录违规编号与调用次数。
func (f *fakeSecurityClient) FetchViolationDetail(ctx context.Context, _ string, punishID int64) (*mtop.ViolationDetail, error) {
	f.detailCalls++
	f.lastPunishID = punishID
	if f.onDetailFetch != nil {
		f.onDetailFetch(ctx)
	}
	return f.detail, f.detailErr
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
	monitor := NewSecurityMonitor(store, func() mtop.Client { return client }, notifier, slog.Default(), nil, nil, nil, time.Minute)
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

// loginSecurityCookie 模拟用户重新登录：保存新凭证并记录登录时间。
func loginSecurityCookie(t *testing.T, store *db.Store, value string) {
	t.Helper()
	saveSecurityCookie(t, store, value)
	// markErr 是登录时间写入错误。
	if markErr := store.Cookies.MarkManualUpdated(context.Background(), "cid"); markErr != nil {
		t.Fatal(markErr)
	}
}

// saveSecurityCookie 模拟平台换发后写回账号凭证，不代表用户重新登录。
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
		loginSecurityCookie(t, store, "unb=1; cookie2=relogin; _m_h5_tk=fresh")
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
	loginSecurityCookie(t, store, "unb=1; cookie2=new; _m_h5_tk=new")
	monitor.scan(ctx)
	if client.calls != 2 {
		t.Fatalf("凭证变化且满最短时长后应恢复，calls=%d", client.calls)
	}
	loginSecurityCookie(t, store, "unb=1; cookie2=newer; _m_h5_tk=newer")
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

// TestSecurityHoldIgnoresSigningTokenRotation 验证风控阻断不因其他请求换发签名令牌而解除，更新验证票据后才解除。
func TestSecurityHoldIgnoresSigningTokenRotation(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx、now 是测试上下文与可推进的时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// security、chat 是安全中心与聊天资料的阻断记录。
	security, chat := NewSecurityHold(store), newChatIdentityHold(store)
	security.now, chat.now = func() time.Time { return now }, func() time.Time { return now }
	saveSecurityCookie(t, store, "unb=1; cookie2=a; _m_h5_tk=t1")
	// credential、err 是失败请求对应的凭证及读取错误。
	credential, err := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if err != nil {
		t.Fatal(err)
	}
	// risk 是平台风控错误。
	risk := errors.New("mtop 错误: RGV587_ERROR::SM")
	security.Note(credential, risk)
	chat.Note(ctx, "cid", chat.Baseline(ctx, "cid"), risk)
	now = now.Add(time.Hour)
	saveSecurityCookie(t, store, "unb=1; cookie2=a; _m_h5_tk=t2")
	if !security.Paused(ctx, "cid") || !chat.Paused(ctx, "cid") {
		t.Fatal("签名令牌轮换不得解除风控阻断")
	}
	saveSecurityCookie(t, store, "unb=1; cookie2=a; _m_h5_tk=t2; x5sec=passed")
	if security.Paused(ctx, "cid") || chat.Paused(ctx, "cid") {
		t.Fatal("通过验证并更新凭证后应解除")
	}
}

// TestPlatformHoldKeepsConcurrentBlock 验证解除判断读库期间重新登记的阻断不会被旧判断删除。
func TestPlatformHoldKeepsConcurrentBlock(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx、now 是测试上下文与可推进的时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// security、chat 是安全中心与聊天资料的阻断记录。
	security, chat := NewSecurityHold(store), newChatIdentityHold(store)
	security.now, chat.now = func() time.Time { return now }, func() time.Time { return now }
	// risk、latest 是先后两次登记的风控错误。
	risk, latest := errors.New("RGV587_ERROR::first"), errors.New("RGV587_ERROR::second")
	// credential 是登记使用的凭证。
	credential := db.CookiePlatformRuntimeData{ID: "cid", Value: "unb=1"}
	security.Note(credential, risk)
	chat.Note(ctx, "cid", chat.Baseline(ctx, "cid"), risk)
	// oldSecurity、oldChat 是并发判断先读到的旧登记。
	oldSecurity, oldChat := security.blocks["cid"], chat.blocks["cid"]
	now = now.Add(time.Hour)
	security.Note(credential, latest)
	chat.Note(ctx, "cid", chat.Baseline(ctx, "cid"), latest)
	// cause 是旧判断得到的阻断原因，必须来自最新登记。
	if cause := security.settle("cid", oldSecurity, "已更新"); !errors.Is(cause, latest) || security.blocks["cid"] == nil {
		t.Fatalf("新登记的安全中心阻断被旧判断删除: %v", cause)
	}
	// kept 表示聊天资料阻断是否仍有登记。
	_, kept := chat.blocks["cid"]
	if !chat.settle("cid", oldChat, "已更新") || !kept {
		t.Fatal("新登记的聊天资料阻断被旧判断删除")
	}
	delete(security.blocks, "cid")
	delete(chat.blocks, "cid")
	if security.settle("cid", oldSecurity, "已更新") != nil || chat.settle("cid", oldChat, "已更新") {
		t.Fatal("已解除的阻断不应被旧判断恢复")
	}
}

// TestSecuritySessionExpiredTriggersRecovery 验证扫描、违规列表和闲气值发现登录失效时都触发一次自动续期。
func TestSecuritySessionExpiredTriggersRecovery(t *testing.T) {
	// ctx 是测试上下文；expired 是登录失效错误。
	ctx, expired := context.Background(), &mtop.MTopResponseError{Kind: mtop.MTopErrorSessionExpired}
	// testCase 是首先发现登录失效的来源。
	for _, testCase := range []struct {
		// name 是用例名称。
		name string
		// client 返回登录失效。
		client *fakeSecurityClient
		// scanFirst 表示先由后台扫描请求平台。
		scanFirst bool
	}{
		{"扫描", &fakeSecurityClient{pageErr: expired}, true},
		{"违规列表", &fakeSecurityClient{pageErr: expired}, false},
		{"闲气值", &fakeSecurityClient{page: &mtop.ViolationPage{}, scoreErr: expired}, false},
	} {
		// monitor、store、cleanup 是待测 worker、数据库及释放函数。
		monitor, store, cleanup := newTestMonitor(t, testCase.client, &fakeNotifyRepository{}, time.Now())
		// recovered 是自动续期触发次数。
		recovered := 0
		// onExpired 记录自动续期请求。
		onExpired := func(context.Context, string, error) { recovered++ }
		monitor.recovery = NewSecurityRecovery(store, onExpired)
		// repository 与扫描共用阻断和后台续期。
		repository := NewSecurityRepository(store, monitor.client, nil, nil, monitor.recovery, monitor.hold)
		if testCase.scanFirst {
			monitor.scan(ctx)
		}
		_, _ = repository.FetchViolations(ctx, securityTestQuery(t, store))
		_, _ = repository.FetchViolations(ctx, securityTestQuery(t, store))
		// closeErr 是等待后台续期结束的错误。
		if closeErr := monitor.Close(ctx); closeErr != nil {
			t.Fatal(closeErr)
		}
		if recovered != 1 || testCase.client.calls != 1 {
			t.Errorf("%s：续期次数=%d 平台请求=%d，均应为 1", testCase.name, recovered, testCase.client.calls)
		}
		cleanup()
	}
}

// TestSecurityTokenExpiredHoldScope 验证闲气值令牌过期不停止扫描；违规列表令牌耗尽则暂停并返回专用错误码。
func TestSecurityTokenExpiredHoldScope(t *testing.T) {
	// ctx 是测试上下文；tokenErr 是签名令牌过期错误。
	ctx, tokenErr := context.Background(), &mtop.MTopResponseError{Kind: mtop.MTopErrorTokenExpired}
	// client 先只让闲气值失败。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{}, scoreErr: tokenErr}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	// repository 与扫描共用阻断。
	repository := NewSecurityRepository(store, monitor.client, nil, nil, nil, monitor.hold)
	// page、err 是闲气值失败时的查询结果。
	if page, err := repository.FetchViolations(ctx, securityTestQuery(t, store)); err != nil || page.Score != nil || monitor.hold.Paused(ctx, "cid") {
		t.Fatalf("闲气值令牌过期应只影响闲气值: page=%+v err=%v", page, err)
	}
	client.pageErr = tokenErr
	// 首次由平台返回，第二次由本地阻断返回，错误码必须一致。
	for range 2 {
		// err 是令牌耗尽后的查询错误。
		_, err := repository.FetchViolations(ctx, securityTestQuery(t, store))
		// paused 是带停止类错误码的查询暂停错误。
		var paused *securityPausedError
		if !errors.As(err, &paused) || paused.PlatformBlockCode() != securityPausedCode {
			t.Fatalf("应返回查询暂停错误码: %v", err)
		}
	}
	if client.calls != 2 {
		t.Fatalf("暂停期间不应请求平台，calls=%d", client.calls)
	}
}

// TestSecurityMonitorSeedsLegacyBaseline 验证旧版本基线升级后不补发历史违规，基线之后的新违规仍通知。
func TestSecurityMonitorSeedsLegacyBaseline(t *testing.T) {
	// ctx、now 是测试上下文与旧基线时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// client 返回一条略早于基线、一条没有时间、一条基线后的违规，以及证明当时已有历史的旧违规。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{
		violation("new", now.UnixMilli()+1000, 0), violation("old", now.UnixMilli()-3_600_000, 0), violation("no-time", 0, 10), violation("ancient", now.Add(-48*time.Hour).UnixMilli(), 0),
	}}}
	// repo 记录通知入队次数。
	repo := &fakeNotifyRepository{}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, repo, now.Add(time.Hour))
	defer cleanup()
	// insertErr 是写入旧版本基线行的错误；不写新列，由迁移默认值标记为未登记。
	if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO security_violation_watch (cookie_id, baseline_time_ms) VALUES ('cid', ?)`, now.UnixMilli()); insertErr != nil {
		t.Fatal(insertErr)
	}
	monitor.scan(ctx)
	monitor.scan(ctx)
	if repo.enqueued != 1 {
		t.Fatalf("升级后只应通知基线后的违规，实际 %d 次", repo.enqueued)
	}
	// baseline、err 是补记后的基线，时间必须沿用旧值。
	if baseline, err := store.SecurityViolationWatch.GetBaseline(ctx, "cid"); err != nil || !baseline.Seeded() || baseline.TimeMs != now.UnixMilli() {
		t.Fatalf("旧基线补记异常: %+v err=%v", baseline, err)
	}
}

// TestSecurityMonitorIgnoresShiftedHistory 验证基线页还有后续页时，后移进第 1 页的历史违规不通知，延迟上榜的新违规仍通知。
func TestSecurityMonitorIgnoresShiftedHistory(t *testing.T) {
	// ctx、now 是测试上下文与基线时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// oldest 是基线页最早一条的违规时间，与后续页历史同在 24 小时内。
	oldest := now.Add(-2 * time.Hour).UnixMilli()
	// client 首轮返回还有后续页的列表。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{NextPage: true, Items: []mtop.Violation{
		violation("p1", now.UnixMilli()-1000, 0), violation("p20", oldest, 0),
	}}}
	// repo 记录通知入队次数。
	repo := &fakeNotifyRepository{}
	// monitor、cleanup 是待测 worker 及释放函数。
	monitor, _, cleanup := newTestMonitor(t, client, repo, now)
	defer cleanup()
	monitor.scan(ctx)
	client.page.Items = append(client.page.Items, violation("p21", oldest-1000, 0))
	monitor.scan(ctx)
	if repo.enqueued != 0 {
		t.Fatalf("后移的历史违规不应通知，实际 %d 次", repo.enqueued)
	}
	client.page.Items = append(client.page.Items, violation("late", oldest+1000, 0))
	monitor.scan(ctx)
	if repo.enqueued != 1 {
		t.Fatalf("延迟上榜的新违规应通知一次，实际 %d 次", repo.enqueued)
	}
}

// TestSecurityRecoveryDoesNotBlock 验证慢续期不阻塞页面响应，关闭等待受 ctx 限制，关闭后不再接受续期。
func TestSecurityRecoveryDoesNotBlock(t *testing.T) {
	// release 控制续期何时结束；started 在续期开始时收到通知。
	release, started := make(chan struct{}), make(chan struct{}, 2)
	// client 违规列表成功、闲气值报告登录失效。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{}, scoreErr: &mtop.MTopResponseError{Kind: mtop.MTopErrorSessionExpired}}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	monitor.recovery = NewSecurityRecovery(store, func(context.Context, string, error) { started <- struct{}{}; <-release })
	// repository 与 worker 共用后台续期。
	repository := NewSecurityRepository(store, monitor.client, nil, nil, monitor.recovery, monitor.hold)
	// err 是查询错误；续期尚未结束时也必须返回违规列表。
	if _, err := repository.FetchViolations(context.Background(), securityTestQuery(t, store)); err != nil {
		t.Fatal(err)
	}
	<-started
	// ctx、cancel 是已到期的关闭预算。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// closeErr 是续期未结束时的关闭结果。
	if closeErr := monitor.Close(ctx); !errors.Is(closeErr, context.Canceled) {
		t.Fatalf("关闭应受 ctx 限制: %v", closeErr)
	}
	monitor.recovery.closeWait = time.Millisecond
	// closeErr 是达到固定上限但关闭预算仍有效时的结果；剩余续期交给账号管理器，不算关闭失败。
	if closeErr := monitor.Close(context.Background()); closeErr != nil {
		t.Fatalf("达到续期等待上限不应报告关闭失败: %v", closeErr)
	}
	monitor.recovery.closeWait = time.Minute
	close(release)
	// closeErr 是续期结束后重复关闭的结果。
	if closeErr := monitor.Close(context.Background()); closeErr != nil {
		t.Fatal(closeErr)
	}
	monitor.recovery.Request(context.Background(), db.CookiePlatformRuntimeData{ID: "cid"}, client.scoreErr)
	if len(started) != 0 {
		t.Fatal("关闭后不得再发起续期")
	}
}

// TestSecurityRecoverySkipsNewLogin 验证请求期间已重新登录时不续期，仅签名令牌轮换时仍续期。
func TestSecurityRecoverySkipsNewLogin(t *testing.T) {
	// testCase 是请求期间写入的 Cookie 与预期续期次数。
	for _, testCase := range []struct {
		// cookie 是请求期间写入的新 Cookie。
		cookie string
		// login 表示写入来自用户重新登录。
		login bool
		// want 是预期续期次数。
		want int
	}{{"unb=1; cookie2=new; _m_h5_tk=t1", true, 0}, {"unb=1; cookie2=new; _m_h5_tk=t1", false, 1}, {"unb=1; cookie2=a; _m_h5_tk=t2", false, 1}} {
		// client 报告登录失效。
		client := &fakeSecurityClient{pageErr: &mtop.MTopResponseError{Kind: mtop.MTopErrorSessionExpired}}
		// monitor、store、cleanup 是待测 worker、数据库及释放函数。
		monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
		saveSecurityCookie(t, store, "unb=1; cookie2=a; _m_h5_tk=t1")
		client.onFetch = func(context.Context) {
			if testCase.login {
				loginSecurityCookie(t, store, testCase.cookie)
				return
			}
			saveSecurityCookie(t, store, testCase.cookie)
		}
		// recovered 是续期次数。
		recovered := 0
		monitor.recovery = NewSecurityRecovery(store, func(context.Context, string, error) { recovered++ })
		monitor.scan(context.Background())
		// closeErr 是等待后台续期结束的错误。
		if closeErr := monitor.Close(context.Background()); closeErr != nil {
			t.Fatal(closeErr)
		}
		if recovered != testCase.want {
			t.Errorf("续期次数=%d，应为 %d", recovered, testCase.want)
		}
		cleanup()
	}
}

// TestSecurityMonitorKeepsUnseenAfterUpgrade 验证旧版本已登记历史编号时，升级后首次扫描仍通知未见违规，且只补历史界线。
func TestSecurityMonitorKeepsUnseenAfterUpgrade(t *testing.T) {
	// ctx、now 是测试上下文与旧基线时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// known 是已登记历史违规的时间。
	known := now.Add(-3 * time.Hour).UnixMilli()
	// client 返回延迟上榜、没有时间、已登记以及后移进本页的历史违规，且还有后续页。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{NextPage: true, Items: []mtop.Violation{
		violation("late", now.UnixMilli()-3_600_000, 0), violation("no-time", 0, 0), violation("known", known, 0), violation("shifted", known-1000, 0),
	}}}
	// repo 记录通知入队次数。
	repo := &fakeNotifyRepository{}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, repo, now.Add(time.Hour))
	defer cleanup()
	// insertErr 是写入旧版本基线行的错误。
	if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO security_violation_watch (cookie_id, baseline_time_ms) VALUES ('cid', ?)`, now.UnixMilli()); insertErr != nil {
		t.Fatal(insertErr)
	}
	// markErr 是登记历史编号的错误。
	if markErr := store.SecurityViolationWatch.MarkPunishIDSeen(ctx, "cid", "known"); markErr != nil {
		t.Fatal(markErr)
	}
	monitor.scan(ctx)
	monitor.scan(ctx)
	if repo.enqueued != 2 {
		t.Fatalf("应只通知延迟上榜和没有时间的两条，实际 %d 次", repo.enqueued)
	}
}

// TestSecurityMonitorNotifiesAfterEmptyLegacyBaseline 验证旧版本在空列表上建立的基线，升级后首次出现的延迟或无时间违规照常通知。
func TestSecurityMonitorNotifiesAfterEmptyLegacyBaseline(t *testing.T) {
	// ctx、now 是测试上下文与旧基线时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// client 返回略早于基线和没有时间的两条违规。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{violation("late", now.UnixMilli()-60_000, 0), violation("no-time", 0, 0)}}}
	// repo 记录通知入队次数。
	repo := &fakeNotifyRepository{}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, repo, now.Add(time.Hour))
	defer cleanup()
	// insertErr 是写入旧版本基线行的错误。
	if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO security_violation_watch (cookie_id, baseline_time_ms) VALUES ('cid', ?)`, now.UnixMilli()); insertErr != nil {
		t.Fatal(insertErr)
	}
	monitor.scan(ctx)
	monitor.scan(ctx)
	if repo.enqueued != 2 {
		t.Fatalf("两条违规应各通知一次，实际 %d 次", repo.enqueued)
	}
}

// TestSecurityHoldAfterRenewal 验证续期失败写回的 Cookie 不解除登录失效阻断，续期成功或期间重新登录则按时解除。
func TestSecurityHoldAfterRenewal(t *testing.T) {
	// testCase 是续期响应、续期结果与 30 分钟后的预期阻断状态。
	for _, testCase := range []struct {
		// setCookies 是续期响应换发的 Cookie。
		setCookies []string
		// renewed 是续期是否成功。
		renewed bool
		// paused 表示之后是否应继续阻断。
		paused bool
	}{
		{[]string{"XSRF-TOKEN=new; Path=/", "sdkSilent=9; Path=/"}, false, true},
		{[]string{"cookie2=; Max-Age=0; Path=/"}, false, true},
		{[]string{"cookie2=fresh; Path=/"}, false, true},
		{[]string{"cookie2=fresh; Path=/"}, true, false},
		{[]string{"t=new; Path=/"}, true, false},
		{nil, true, false},
	} {
		// client 报告登录失效；now 是可推进的时间。
		client, now := &fakeSecurityClient{pageErr: &mtop.MTopResponseError{Kind: mtop.MTopErrorSessionExpired}}, time.Unix(1_800_000_000, 0)
		// monitor、store、cleanup 是待测 worker、数据库及释放函数。
		monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, now)
		monitor.hold.now = func() time.Time { return now }
		saveSecurityCookie(t, store, "unb=1; cookie2=a")
		monitor.recovery = NewSecurityRecovery(store, func(ctx context.Context, _ string, _ error) {
			saveSecurityCookie(t, store, "unb=1; cookie2=a")
			// data、loadErr 是续期开始时的凭证及读取错误。
			data, loadErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
			if loadErr != nil {
				t.Error(loadErr)
				return
			}
			// adapter 是执行真实写回逻辑的适配器；续期只换发测试指定的 Cookie。
			adapter := &Adapter{store: store, logger: slog.Default()}
			// persistErr 是续期结果写回错误。
			if persistErr := adapter.persistProtocolRenewalResponse(ctx, &data, &renew.Result{Success: testCase.renewed, SetCookies: testCase.setCookies}); persistErr != nil {
				t.Error(persistErr)
			}
		})
		monitor.scan(context.Background())
		// closeErr 是等待后台续期结束的错误。
		if closeErr := monitor.Close(context.Background()); closeErr != nil {
			t.Fatal(closeErr)
		}
		now = now.Add(time.Hour)
		// paused 是一小时后的阻断状态。
		if paused := monitor.hold.Paused(context.Background(), "cid"); paused != testCase.paused {
			t.Errorf("Set-Cookie=%q 成功=%v：阻断=%v，应为 %v", testCase.setCookies, testCase.renewed, paused, testCase.paused)
		}
		cleanup()
	}
}

// TestSecurityMonitorCountsLoginDuringRequest 验证请求期间重新保存同一 Cookie 时，即使响应同时轮换令牌，也算作阻断后的更新。
func TestSecurityMonitorCountsLoginDuringRequest(t *testing.T) {
	// now 是可推进的测试时间。
	now := time.Unix(1_800_000_000, 0)
	// client 返回风控错误并轮换签名令牌。
	client := &fakeSecurityClient{pageErr: errors.New("mtop 错误: RGV587_ERROR::SM")}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, now)
	defer cleanup()
	monitor.hold.now = func() time.Time { return now }
	client.onFetch = func(ctx context.Context) {
		rotateSecurityCookie(ctx)
		// markErr 是记录登录时间的错误；凭证内容不变。
		if markErr := store.Cookies.MarkManualUpdated(ctx, "cid"); markErr != nil {
			t.Error(markErr)
		}
	}
	monitor.scanAccount(context.Background(), "cid")
	if !strings.Contains(securityCookieValue(t, store), "_m_h5_tk=rotated") || !monitor.hold.Paused(context.Background(), "cid") {
		t.Fatal("应写回轮换的令牌并登记阻断")
	}
	now = now.Add(securityHoldMinimum)
	if monitor.hold.Paused(context.Background(), "cid") {
		t.Fatal("请求期间已重新登录，满最短时长后应解除")
	}
}

// TestSecurityRiskReleasesAfterRenewal 验证风控阻断在自动续期成功且满 30 分钟后自动解除，续期失败换发的登录 Cookie 不解除。
func TestSecurityRiskReleasesAfterRenewal(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx、now 是测试上下文与可推进的时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// hold 是使用可控时间的阻断记录。
	hold := NewSecurityHold(store)
	hold.now = func() time.Time { return now }
	saveSecurityCookie(t, store, "unb=1; cookie2=a")
	// renewWith 写回一次结果为 success 的续期响应。
	renewWith := func(success bool) {
		t.Helper()
		// data、err 是续期前的凭证及读取错误。
		data, err := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
		if err != nil {
			t.Fatal(err)
		}
		// persistErr 是续期结果写回错误。
		if persistErr := (&Adapter{store: store, logger: slog.Default()}).persistProtocolRenewalResponse(ctx, &data, &renew.Result{Success: success, SetCookies: []string{"cookie2=fresh; Path=/"}}); persistErr != nil {
			t.Fatal(persistErr)
		}
	}
	// credential、err 是触发风控的凭证及读取错误。
	credential, err := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if err != nil {
		t.Fatal(err)
	}
	hold.Note(credential, errors.New("mtop 错误: RGV587_ERROR::SM"))
	renewWith(false)
	now = now.Add(securityHoldMinimum - time.Second)
	renewWith(true)
	if !hold.Paused(ctx, "cid") {
		t.Fatal("未满 30 分钟不得解除")
	}
	now = now.Add(time.Second)
	if hold.Paused(ctx, "cid") {
		t.Fatal("续期成功且满 30 分钟后应自动解除")
	}
	// latest、latestErr 是再次触发风控时的凭证及读取错误。
	latest, latestErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if latestErr != nil {
		t.Fatal(latestErr)
	}
	hold.Note(latest, errors.New("mtop 错误: RGV587_ERROR::SM"))
	saveSecurityCookie(t, store, "unb=1; cookie2=a")
	renewWith(false)
	now = now.Add(time.Hour)
	if !hold.Paused(ctx, "cid") {
		t.Fatal("失败续期换发的登录 Cookie 不得解除风控阻断")
	}
}

// TestSecurityMonitorTimelessSeenDoesNotProveHistory 验证旧基线下只有没有时间的已见编号时，仍补记历史，不误报旧违规。
func TestSecurityMonitorTimelessSeenDoesNotProveHistory(t *testing.T) {
	// ctx、now 是测试上下文与旧基线时间。
	ctx, now := context.Background(), time.Unix(1_800_000_000, 0)
	// client 返回已通知过的无时间违规与两条未登记的历史违规。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{
		violation("notified", 0, 0), violation("recent-old", now.UnixMilli()-3_600_000, 0), violation("old", now.Add(-72*time.Hour).UnixMilli(), 0),
	}}}
	// repo 记录通知入队次数。
	repo := &fakeNotifyRepository{}
	// monitor、store、cleanup 是待测 worker、数据库及释放函数。
	monitor, store, cleanup := newTestMonitor(t, client, repo, now.Add(time.Hour))
	defer cleanup()
	// insertErr 是写入旧版本基线行的错误。
	if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO security_violation_watch (cookie_id, baseline_time_ms) VALUES ('cid', ?)`, now.UnixMilli()); insertErr != nil {
		t.Fatal(insertErr)
	}
	// markErr 是登记已通知编号的错误。
	if markErr := store.SecurityViolationWatch.MarkPunishIDSeen(ctx, "cid", "notified"); markErr != nil {
		t.Fatal(markErr)
	}
	monitor.scan(ctx)
	if repo.enqueued != 0 {
		t.Fatalf("历史违规不应通知，实际 %d 次", repo.enqueued)
	}
}

// TestLoginHoldsRequireLateConfirmation 验证三处登录失效阻断只接受满最短时长后发起的登录检查。
func TestLoginHoldsRequireLateConfirmation(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx、blockedAt 是测试上下文与阻断时间。
	ctx, blockedAt := context.Background(), time.Now()
	// now 是可推进的时间。
	now := blockedAt
	// security、chat 是安全中心与聊天资料的阻断记录。
	security, chat := NewSecurityHold(store), newChatIdentityHold(store)
	security.now, chat.now = func() time.Time { return now }, func() time.Time { return now }
	// port 是只使用上传阻断表的批量发布适配器。
	port := &ItemBatchPublishPort{store: store}
	// expired 是登录失效错误。
	expired := &mtop.SessionExpiredError{API: "测试接口"}
	// load 读取账号当前凭证。
	load := func() db.CookiePlatformRuntimeData {
		t.Helper()
		// data、err 是凭证视图及读取错误。
		data, err := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	security.Note(load(), expired)
	chat.Note(ctx, "cid", chat.Baseline(ctx, "cid"), expired)
	port.blockUpload(ctx, load(), &itemapp.ImageUploadError{Err: expired})
	now = now.Add(2 * time.Hour)
	// step 依次为阻断期内与满最短时长后发起的登录检查。
	for _, step := range []struct {
		// offset 是检查相对阻断的发起时间。
		offset time.Duration
		// paused 表示之后是否仍应阻断。
		paused bool
	}{{10 * time.Minute, true}, {time.Hour, false}} {
		// markErr 是记录登录检查的错误。
		if markErr := store.Cookies.MarkLoginConfirmed(ctx, "cid", blockedAt.Add(step.offset)); markErr != nil {
			t.Fatal(markErr)
		}
		// got 依次为安全中心、聊天资料与图片上传的阻断状态。
		got := []bool{security.Paused(ctx, "cid"), chat.Paused(ctx, "cid"), port.blockedUpload("cid", load()) != nil}
		if !slices.Equal(got, []bool{step.paused, step.paused, step.paused}) {
			t.Errorf("检查发起于阻断后 %v：阻断=%v，应均为 %v", step.offset, got, step.paused)
		}
	}
}

// TestRenewalWithoutCookiesSurvivesReadFailure 验证续期成功但没有新 Cookie 时，凭证读取失败不会把续期报告为失败，且仍记录成功时间。
func TestRenewalWithoutCookiesSurvivesReadFailure(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// breakErr 是写入无法解密的 metadata 的错误。
	if _, breakErr := store.DB.ExecContext(ctx, `UPDATE cookies SET metadata_json='enc:v1:!!!' WHERE id='cid'`); breakErr != nil {
		t.Fatal(breakErr)
	}
	// persistErr 是续期结果写回错误。
	if persistErr := (&Adapter{store: store, logger: slog.Default()}).persistProtocolRenewalResponse(ctx, &db.CookiePlatformRuntimeData{ID: "cid"}, &renew.Result{Success: true}); persistErr != nil {
		t.Fatalf("没有 Cookie 需要保存时不应报告失败: %v", persistErr)
	}
	// renewedAt 是记录的续期成功时间。
	var renewedAt int64
	// readErr 是读取时间的错误。
	if readErr := store.DB.QueryRowContext(ctx, `SELECT session_renewed_at FROM cookies WHERE id='cid'`).Scan(&renewedAt); readErr != nil || renewedAt == 0 {
		t.Fatalf("应记录续期成功时间: %d err=%v", renewedAt, readErr)
	}
}

// TestSecurityHoldRetriesRenewal 验证登录失效阻断期间按 30 分钟、1 小时、2 小时补发续期后停止，期间不请求安全中心，风控阻断不补发。
func TestSecurityHoldRetriesRenewal(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// testCase 是阻断原因与期望的续期总次数。
	for _, testCase := range []struct {
		// blockErr 是平台错误。
		blockErr error
		// want 依次为各时间点之后累计的续期次数。
		want []int
		// viaPage 表示由页面查询而不是后台扫描触发补发。
		viaPage bool
	}{
		{&mtop.SessionExpiredError{API: "测试接口"}, []int{1, 2, 2, 3, 3, 4, 4}, false},
		{&mtop.SessionExpiredError{API: "测试接口"}, []int{1, 2, 2, 3, 3, 4, 4}, true},
		{errors.New("mtop 错误: RGV587_ERROR::SM"), []int{0, 0, 0, 0, 0, 0, 0}, false},
	} {
		// now 是可推进的时间。
		now := time.Now()
		// client 始终返回阻断错误。
		client := &fakeSecurityClient{pageErr: testCase.blockErr}
		// monitor、store、cleanup 是待测 worker、数据库及释放函数。
		monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, now)
		monitor.hold.now = func() time.Time { return now }
		// recovered 是续期次数；续期始终不成功。
		recovered := 0
		monitor.recovery = NewSecurityRecovery(store, func(context.Context, string, error) { recovered++ })
		// repository 与扫描共用阻断和后台续期。
		repository := NewSecurityRepository(store, monitor.client, nil, nil, monitor.recovery, monitor.hold)
		// step 是时间点序号，elapsed 是距上一时间点的时长。
		for step, elapsed := range []time.Duration{0, 30 * time.Minute, 59 * time.Minute, time.Minute, 119 * time.Minute, time.Minute, 24 * time.Hour} {
			now = now.Add(elapsed)
			if testCase.viaPage {
				_, _ = repository.FetchViolations(ctx, securityTestQuery(t, store))
			} else {
				monitor.scan(ctx)
			}
			monitor.recovery.wg.Wait()
			if recovered != testCase.want[step] {
				t.Errorf("%v 第 %d 步续期次数=%d，应为 %d", testCase.blockErr, step, recovered, testCase.want[step])
			}
		}
		if client.calls != 1 {
			t.Errorf("阻断期间不应请求安全中心，calls=%d", client.calls)
		}
		cleanup()
	}
}

// TestUploadRiskCountsVerificationDuringRequest 验证上传期间通过的安全验证在满最短时长后解除风控阻断。
func TestUploadRiskCountsVerificationDuringRequest(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文；port 是只使用上传阻断表的批量发布适配器。
	ctx, port := context.Background(), &ItemBatchPublishPort{store: store}
	// before、beforeErr 是请求前的凭证及读取错误。
	before, beforeErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if beforeErr != nil {
		t.Fatal(beforeErr)
	}
	saveSecurityCookie(t, store, "unb=1; x5sec=passed")
	port.blockUpload(ctx, before, &itemapp.ImageUploadError{Err: errors.New("mtop 错误: RGV587_ERROR::SM")})
	// current、currentErr 是通过验证后的凭证及读取错误。
	current, currentErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, "cid")
	if currentErr != nil {
		t.Fatal(currentErr)
	}
	if port.blockedUpload("cid", current) == nil {
		t.Fatal("未满最短时长不得解除")
	}
	// entry 是已登记的阻断，改写为最短时长已过。
	entry, _ := port.uploadBlocks.Load("cid")
	// block 是可修改的阻断副本。
	block := entry.(publishUploadBlock)
	block.heldUntil = time.Now().Add(-time.Second)
	port.uploadBlocks.Store("cid", block)
	// err 是上传放行判断。
	if err := port.blockedUpload("cid", current); err != nil {
		t.Fatalf("上传期间已通过安全验证，应解除: %v", err)
	}
}

// securityDetailQuery 返回测试账号的违规详情查询参数。
func securityDetailQuery(t *testing.T, store *db.Store, punishID int64) securityapp.DetailQuery {
	t.Helper()
	// admin、err 是账号所属用户及读取错误。
	admin, err := store.Users.GetByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return securityapp.DetailQuery{UserID: admin.ID, CookieID: "cid", PunishID: punishID}
}

// TestSecurityFetchViolationDetail 验证违规详情返回商品名称与商品 ID，平台轮换的 Cookie 会写回账号。
func TestSecurityFetchViolationDetail(t *testing.T) {
	// client 返回注入的违规详情，并在请求期间轮换 Cookie。
	client := &fakeSecurityClient{
		detail:        &mtop.ViolationDetail{PunishID: "1206345041129", ItemID: "1108876813178", ItemTitle: "其它-猫将军《测试商品》"},
		onDetailFetch: rotateSecurityCookie,
	}
	// monitor、store、cleanup 提供共用夹具。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	// notified 保存同步给运行时的 Cookie。
	var notified []string
	monitor.updateRunningCookie = func(_ context.Context, _ string, value string) { notified = append(notified, value) }
	// detail、err 是违规详情查询结果。
	detail, err := NewSecurityRepository(store, monitor.client, nil, monitor.updateRunningCookie, nil, monitor.hold).FetchViolationDetail(context.Background(), securityDetailQuery(t, store, 1206345041129))
	if err != nil || detail.ItemID != "1108876813178" || detail.ItemTitle != "其它-猫将军《测试商品》" || detail.PunishID != "1206345041129" {
		t.Fatalf("违规详情映射错误: %+v err=%v", detail, err)
	}
	if client.detailCalls != 1 || client.lastPunishID != 1206345041129 {
		t.Fatalf("应以正确违规编号请求一次: calls=%d punishID=%d", client.detailCalls, client.lastPunishID)
	}
	// saved 是写回后的扁平 Cookie。
	saved := securityCookieValue(t, store)
	if !strings.Contains(saved, "_m_h5_tk=rotated") || len(notified) != 1 || notified[0] != saved {
		t.Fatalf("违规详情请求换发的 Cookie 未写回或未同步运行时")
	}
}

// TestSecurityFetchViolationDetailPlatformBlock 验证违规详情遇到风控后登记账号阻断，后续请求不再到达平台。
func TestSecurityFetchViolationDetailPlatformBlock(t *testing.T) {
	// risk 是平台风控错误，携带停止类错误码。
	risk := &mtop.MTopResponseError{Kind: mtop.MTopErrorRiskVerification, Ret: []string{"RGV587_ERROR::SM"}}
	// client 返回风控错误。
	client := &fakeSecurityClient{detailErr: risk}
	// monitor、store、cleanup 提供共用夹具。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	// repository 与轮询共用阻断记录。
	repository := NewSecurityRepository(store, monitor.client, nil, nil, nil, monitor.hold)
	// query 是违规详情查询参数。
	query := securityDetailQuery(t, store, 1206345041129)
	_, _ = repository.FetchViolationDetail(context.Background(), query)
	// err 是阻断期间再次查询的错误，必须保留原风控原因与停止类错误码。
	_, err := repository.FetchViolationDetail(context.Background(), query)
	// coded 是服务端用于返回停止类错误码的接口。
	var coded interface{ PlatformBlockCode() string }
	if client.detailCalls != 1 || !errors.Is(err, securityapp.ErrPlatform) || !errors.Is(err, risk) || !errors.As(err, &coded) || coded.PlatformBlockCode() != "platform_risk_verification" {
		t.Fatalf("违规详情风控未阻断或原因丢失: calls=%d err=%v", client.detailCalls, err)
	}
}

// TestSecurityFetchViolationDetailPausedCode 验证违规详情签名令牌耗尽时返回 platform_query_paused，且阻断后不再请求平台、不触发登录续期。
func TestSecurityFetchViolationDetailPausedCode(t *testing.T) {
	// tokenErr 是签名 Token 刷新耗尽后的平台错误。
	tokenErr := &mtop.MTopResponseError{Kind: mtop.MTopErrorTokenExpired}
	// client 返回令牌过期错误。
	client := &fakeSecurityClient{detailErr: tokenErr}
	// monitor、store、cleanup 提供共用夹具。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	// recovered 记录后台续期次数，令牌过期不应触发登录续期。
	recovered := 0
	monitor.recovery = NewSecurityRecovery(store, func(context.Context, string, error) { recovered++ })
	// repository 与页面查询使用同一后台续期与阻断记录。
	repository := NewSecurityRepository(store, monitor.client, nil, nil, monitor.recovery, monitor.hold)
	// query 是违规详情查询参数。
	query := securityDetailQuery(t, store, 1206345041129)
	// err 是详情查询错误，必须携带查询暂停码。
	_, err := repository.FetchViolationDetail(context.Background(), query)
	// coded 是读取停止类错误码的接口。
	var coded interface{ PlatformBlockCode() string }
	if !errors.As(err, &coded) || coded.PlatformBlockCode() != "platform_query_paused" {
		t.Fatalf("详情令牌耗尽应返回查询暂停码: err=%v", err)
	}
	// 阻断期间再次查询应直接返回暂停码且不再请求平台。
	_, againErr := repository.FetchViolationDetail(context.Background(), query)
	if client.detailCalls != 1 || !errors.As(againErr, &coded) || coded.PlatformBlockCode() != "platform_query_paused" {
		t.Fatalf("阻断期间应复用暂停码且不再请求: calls=%d err=%v", client.detailCalls, againErr)
	}
	// closeErr 是收束后台续期的错误。
	if closeErr := monitor.Close(context.Background()); closeErr != nil {
		t.Fatal(closeErr)
	}
	if recovered != 0 {
		t.Fatalf("令牌耗尽不应触发登录续期，实际 %d 次", recovered)
	}
}

// TestSecurityFetchViolationDetailTriggersRecovery 验证违规详情首先发现登录失效时返回会话错误码，并在后台触发一次续期。
func TestSecurityFetchViolationDetailTriggersRecovery(t *testing.T) {
	// client 返回登录失效错误。
	client := &fakeSecurityClient{detailErr: &mtop.MTopResponseError{Kind: mtop.MTopErrorSessionExpired}}
	// monitor、store、cleanup 提供共用夹具。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	// recovered 记录后台续期调用次数。
	recovered := 0
	monitor.recovery = NewSecurityRecovery(store, func(context.Context, string, error) { recovered++ })
	// err 是详情查询错误，必须携带会话失效码。
	_, err := NewSecurityRepository(store, monitor.client, nil, nil, monitor.recovery, monitor.hold).FetchViolationDetail(context.Background(), securityDetailQuery(t, store, 1206345041129))
	// coded 是读取停止类错误码的接口。
	var coded interface{ PlatformBlockCode() string }
	if !errors.As(err, &coded) || coded.PlatformBlockCode() != "platform_session_expired" {
		t.Fatalf("详情登录失效应返回会话失效码: err=%v", err)
	}
	// closeErr 等待后台续期结束后退出。
	if closeErr := monitor.Close(context.Background()); closeErr != nil {
		t.Fatal(closeErr)
	}
	if recovered != 1 {
		t.Fatalf("登录失效的详情请求应触发一次后台续期，实际 %d 次", recovered)
	}
}

// TestSecurityFetchViolationDetailBlockedRenewalRetry 验证详情发现登录失效被阻断后，到补发时间再次详情查询会触发重试而不请求平台。
func TestSecurityFetchViolationDetailBlockedRenewalRetry(t *testing.T) {
	// now 是可控的当前时间。
	now := time.Unix(1_800_000_000, 0)
	// client 返回登录失效错误。
	client := &fakeSecurityClient{detailErr: &mtop.MTopResponseError{Kind: mtop.MTopErrorSessionExpired}}
	// monitor、store、cleanup 提供共用夹具。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, now)
	defer cleanup()
	monitor.hold.now = func() time.Time { return now }
	// recovered 记录后台续期调用次数。
	recovered := 0
	monitor.recovery = NewSecurityRecovery(store, func(context.Context, string, error) { recovered++ })
	// repository 与页面查询共用后台续期与阻断记录。
	repository := NewSecurityRepository(store, monitor.client, nil, nil, monitor.recovery, monitor.hold)
	// query 是违规详情查询参数。
	query := securityDetailQuery(t, store, 1206345041129)
	_, _ = repository.FetchViolationDetail(context.Background(), query)
	monitor.recovery.wg.Wait()
	now = now.Add(securityRenewalRetryDelays[0])
	// err 是登录失效满补发间隔后的详情查询错误，必须复用会话失效码。
	_, err := repository.FetchViolationDetail(context.Background(), query)
	monitor.recovery.wg.Wait()
	// coded 是读取停止类错误码的接口。
	var coded interface{ PlatformBlockCode() string }
	if client.detailCalls != 1 || !errors.As(err, &coded) || coded.PlatformBlockCode() != "platform_session_expired" {
		t.Fatalf("阻断期间详情查询不应请求平台且应复用会话失效码: calls=%d err=%v", client.detailCalls, err)
	}
	if recovered != 2 {
		t.Fatalf("首次失败与补发时点应各触发一次后台续期，实际 %d 次", recovered)
	}
	// closeErr 是收束监控与后台续期的错误。
	if closeErr := monitor.Close(context.Background()); closeErr != nil {
		t.Fatal(closeErr)
	}
}

// TestSecurityFetchViolationDetailKeepsConcurrentLogin 验证详情请求期间重新登录时不覆盖新凭证，仍返回已取得的详情。
func TestSecurityFetchViolationDetailKeepsConcurrentLogin(t *testing.T) {
	// client 返回详情，并在请求期间用旧会话轮换 Cookie 后模拟用户重新登录。
	client := &fakeSecurityClient{detail: &mtop.ViolationDetail{PunishID: "1", ItemID: "9"}, onDetailFetch: rotateSecurityCookie}
	// monitor、store、cleanup 提供共用夹具。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	client.onDetailFetch = func(ctx context.Context) {
		rotateSecurityCookie(ctx)
		saveSecurityCookie(t, store, "unb=1; cookie2=relogin; _m_h5_tk=fresh")
	}
	monitor.updateRunningCookie = func(context.Context, string, string) { t.Error("凭证已变化时不应同步旧会话") }
	// detail、err 是并发登录时的详情查询结果。
	detail, err := NewSecurityRepository(store, monitor.client, nil, monitor.updateRunningCookie, nil, nil).FetchViolationDetail(context.Background(), securityDetailQuery(t, store, 1206345041129))
	if err != nil || detail.ItemID != "9" {
		t.Fatalf("凭证冲突不应丢弃已取得的详情: %+v err=%v", detail, err)
	}
	if !strings.Contains(securityCookieValue(t, store), "cookie2=relogin") {
		t.Fatal("违规详情写回覆盖了请求期间更新的登录凭证")
	}
}

// TestSecurityQueriesSerializedPerAccount 验证同账号并发的详情与列表查询逐个执行：风控后排队的查询不再请求平台，Cookie 轮换后排队的查询使用新凭证并成功。
func TestSecurityQueriesSerializedPerAccount(t *testing.T) {
	// risky 表示首个详情请求触发风控，否则首个请求轮换 Cookie。
	for _, risky := range []bool{true, false} {
		// started 在首个请求到达平台时关闭，proceed 放行首个请求。
		started, proceed := make(chan struct{}), make(chan struct{})
		// client 返回固定详情与空列表。
		client := &fakeSecurityClient{detail: &mtop.ViolationDetail{ItemID: "1"}, page: &mtop.ViolationPage{}, score: &mtop.SecurityScore{}}
		if risky {
			client.detailErr = &mtop.MTopResponseError{Kind: mtop.MTopErrorRiskVerification, Ret: []string{"RGV587_ERROR::SM"}}
		}
		client.onDetailFetch = func(ctx context.Context) {
			if client.detailCalls > 1 {
				return
			}
			close(started)
			<-proceed
			rotateSecurityCookie(ctx)
		}
		// monitor、store、cleanup 提供共用夹具。
		monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
		// repository 是被测的页面查询适配器。
		repository := NewSecurityRepository(store, monitor.client, nil, nil, nil, monitor.hold)
		// detailQuery、listQuery 是同一账号的详情与列表查询参数。
		detailQuery, listQuery := securityDetailQuery(t, store, 5), securityTestQuery(t, store)
		// results 收集全部查询的错误。
		results := make(chan error, 4)
		// fetchDetail 执行一次详情查询。
		fetchDetail := func() {
			// err 是详情查询错误。
			_, err := repository.FetchViolationDetail(context.Background(), detailQuery)
			results <- err
		}
		go fetchDetail()
		<-started
		go fetchDetail()
		go fetchDetail()
		go func() {
			// err 是列表查询错误。
			_, err := repository.FetchViolations(context.Background(), listQuery)
			results <- err
		}()
		// waitCtx、cancel 是排队查询被取消的上下文。
		waitCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		// err 是排队期间取消的错误，不得等待首个请求结束。
		if _, err := repository.FetchViolationDetail(waitCtx, detailQuery); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("排队查询应随调用方取消: %v", err)
		}
		cancel()
		close(proceed)
		for range 4 {
			// err 是单个查询的结果；风控时全部失败，轮换时全部成功。
			if err := <-results; (err != nil) != risky {
				t.Errorf("风控=%v 时查询结果异常: %v", risky, err)
			}
		}
		// wantDetail、wantList 是期望到达平台的详情与列表请求次数。
		wantDetail, wantList := 3, 1
		if risky {
			wantDetail, wantList = 1, 0
		}
		if client.detailCalls != wantDetail || client.calls != wantList {
			t.Errorf("风控=%v 时详情请求 %d 次、列表请求 %d 次，应为 %d 与 %d", risky, client.detailCalls, client.calls, wantDetail, wantList)
		}
		cleanup()
	}
}

// TestSecurityListKeepsResultOnConcurrentLogin 验证列表查询期间重新登录时不覆盖新凭证，仍返回已取得的违规列表。
func TestSecurityListKeepsResultOnConcurrentLogin(t *testing.T) {
	// client 返回一条违规。
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{violation("p1", 1, 0)}}}
	// monitor、store、cleanup 提供共用夹具。
	monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
	defer cleanup()
	client.onFetch = func(ctx context.Context) {
		rotateSecurityCookie(ctx)
		saveSecurityCookie(t, store, "unb=1; cookie2=relogin; _m_h5_tk=fresh")
	}
	// page、err 是并发登录时的列表查询结果。
	page, err := NewSecurityRepository(store, monitor.client, nil, nil, nil, monitor.hold).FetchViolations(context.Background(), securityTestQuery(t, store))
	if err != nil || len(page.Violations) != 1 {
		t.Fatalf("凭证冲突不应丢弃已取得的列表: %+v err=%v", page, err)
	}
	if !strings.Contains(securityCookieValue(t, store), "cookie2=relogin") {
		t.Fatal("列表写回覆盖了请求期间更新的登录凭证")
	}
}

// TestSecurityScanAndPageShareGate 验证后台扫描与页面查询互相排队：任一方触发风控后，另一方排队中的请求不再发出。
func TestSecurityScanAndPageShareGate(t *testing.T) {
	// scanFirst 表示由后台扫描先请求平台并触发风控。
	for _, scanFirst := range []bool{true, false} {
		// started 在首个请求到达平台时关闭，proceed 放行首个请求。
		started, proceed := make(chan struct{}), make(chan struct{})
		// risk 是平台风控错误。
		risk := &mtop.MTopResponseError{Kind: mtop.MTopErrorRiskVerification, Ret: []string{"RGV587_ERROR::SM"}}
		// block 使首个请求停在平台侧。
		block := func(context.Context) { close(started); <-proceed }
		// client 的列表与详情都返回风控。
		client := &fakeSecurityClient{pageErr: risk, detailErr: risk, onFetch: block, onDetailFetch: block}
		// monitor、store、cleanup 提供共用夹具。
		monitor, store, cleanup := newTestMonitor(t, client, &fakeNotifyRepository{}, time.Now())
		// query 是详情查询参数。
		query := securityDetailQuery(t, store, 5)
		// repository 与扫描共用阻断记录。
		repository := NewSecurityRepository(store, monitor.client, nil, nil, nil, monitor.hold)
		// first、second 依次为先发起与排队的请求。
		first, second := func() { monitor.scan(context.Background()) }, func() { _, _ = repository.FetchViolationDetail(context.Background(), query) }
		if !scanFirst {
			first, second = second, first
		}
		// done 等待两个请求结束。
		var done sync.WaitGroup
		done.Add(2)
		go func() { defer done.Done(); first() }()
		<-started
		go func() { defer done.Done(); second() }()
		// 留出时间让第二个请求进入排队；即使尚未排队，结论也不变。
		time.Sleep(20 * time.Millisecond)
		close(proceed)
		done.Wait()
		// total 是到达平台的请求总数。
		if total := client.calls + client.detailCalls; total != 1 {
			t.Errorf("扫描先发起=%v 时到达平台 %d 次，应为 1", scanFirst, total)
		}
		cleanup()
	}
}
