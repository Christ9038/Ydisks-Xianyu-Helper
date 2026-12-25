package adapter

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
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
	// calls 记录 FetchViolationListPage 的调用次数。
	calls int
}

func (f *fakeSecurityClient) FetchUserProfile(context.Context, string) (*mtop.UserProfileResult, error) {
	return nil, nil
}
func (f *fakeSecurityClient) ConsignContext(context.Context, string, string) (bool, []string, string, error) {
	return false, nil, "", nil
}
func (f *fakeSecurityClient) AdjustOrderPriceContext(context.Context, string, string, int64) (bool, []string, string, error) {
	return false, nil, "", nil
}
func (f *fakeSecurityClient) FetchItemsPage(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return nil, nil
}
func (f *fakeSecurityClient) FetchAllItems(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return nil, nil
}
func (f *fakeSecurityClient) PublishItem(context.Context, string, mtop.PublishItemRequest) (*mtop.PublishItemResult, error) {
	return nil, nil
}
func (f *fakeSecurityClient) RefreshTokenWithDeviceIDContext(context.Context, string, string) (*mtop.RefreshResult, error) {
	return nil, nil
}
func (f *fakeSecurityClient) FetchViolationListPage(context.Context, string, int, int, string) (*mtop.ViolationPage, error) {
	f.calls++
	return f.page, f.pageErr
}
func (f *fakeSecurityClient) FetchSecurityScore(context.Context, string) (*mtop.SecurityScore, error) {
	return f.score, f.scoreErr
}

// fakeNotifyRepository 满足 notify.Repository，记录入队并允许注入失败。
type fakeNotifyRepository struct {
	// enqueueErr 是 EnqueueOutbox 返回的错误。
	enqueueErr error
	// enqueued 累计成功入队次数。
	enqueued int
}

func (r *fakeNotifyRepository) AccountChannels(context.Context, string) ([]db.NotificationChannel, error) {
	// 空 EventTypes 表示订阅全部事件，覆盖 violation_detected。
	return []db.NotificationChannel{{ID: 1, Type: "webhook", EventTypes: ""}}, nil
}
func (r *fakeNotifyRepository) EnqueueOutbox(context.Context, []db.NotificationOutboxInput) error {
	if r.enqueueErr != nil {
		return r.enqueueErr
	}
	r.enqueued++
	return nil
}
func (r *fakeNotifyRepository) DueOutboxChannels(context.Context, time.Time) ([]int64, error) {
	return nil, nil
}
func (r *fakeNotifyRepository) ClaimOutbox(context.Context, string, time.Time, int, ...int64) ([]db.NotificationOutboxMessage, error) {
	return nil, nil
}
func (r *fakeNotifyRepository) GetChannel(context.Context, int64) (*db.NotificationChannel, error) {
	return nil, nil
}
func (r *fakeNotifyRepository) CompleteOutbox(context.Context, int64, string) (bool, error) {
	return false, nil
}
func (r *fakeNotifyRepository) MarkOutboxUncertain(context.Context, int64, string, string) (bool, error) {
	return false, nil
}
func (r *fakeNotifyRepository) RetryOutbox(context.Context, int64, string, string, int64, bool) (bool, error) {
	return false, nil
}
func (r *fakeNotifyRepository) GetSetting(context.Context, string) (string, error) {
	return "", nil
}

// newTestMonitor 构造一个使用假平台客户端与假通知仓储的轮询 worker。
func newTestMonitor(t *testing.T, client *fakeSecurityClient, repo *fakeNotifyRepository, now time.Time) (*SecurityMonitor, *db.Store, func()) {
	t.Helper()
	store, cleanup := newAdapterTestStore(t)
	// notifier 是使用假仓储构造的通知器。
	notifier := notify.NewWithRepository("", repo, slog.New(slog.NewTextHandler(nilWriter{}, nil)))
	monitor := NewSecurityMonitor(store, func() mtop.Client { return client }, notifier, slog.Default(), time.Minute)
	monitor.now = func() time.Time { return now }
	return monitor, store, cleanup
}

// nilWriter 丢弃日志，避免测试输出噪声。
type nilWriter struct{}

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
	now := time.Unix(1_800_000_000, 0)
	// 基线时点（毫秒）。
	baselineMs := now.UnixMilli()
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{}}}
	repo := &fakeNotifyRepository{}
	monitor, _, cleanup := newTestMonitor(t, client, repo, now)
	defer cleanup()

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
	// 历史违规：时间早于基线，不通知。
	client.page = &mtop.ViolationPage{Items: []mtop.Violation{violation("20", baselineMs-1000, 0)}}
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
	now := time.Unix(1_800_000_000, 0)
	baselineMs := now.UnixMilli()
	client := &fakeSecurityClient{page: &mtop.ViolationPage{Items: []mtop.Violation{}}}
	repo := &fakeNotifyRepository{enqueueErr: errors.New("outbox 写失败")}
	monitor, _, cleanup := newTestMonitor(t, client, repo, now)
	defer cleanup()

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
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	hold := newSecurityHold(store)
	ctx := context.Background()
	// 普通网络错误不阻断。
	if hold.Note(ctx, "cid", errors.New("connection reset")) || hold.Paused(ctx, "cid") {
		t.Fatal("普通网络错误不应阻断账号")
	}
	// 风控错误阻断账号。
	risk := errors.New("mtop 错误: RGV587_ERROR::SM")
	if !hold.Note(ctx, "cid", risk) || !hold.Paused(ctx, "cid") {
		t.Fatal("风控应阻断账号")
	}
	if hold.Paused(ctx, "other") {
		t.Fatal("风控只应阻断当前账号")
	}
}
