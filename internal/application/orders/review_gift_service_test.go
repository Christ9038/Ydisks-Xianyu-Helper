package orders

import (
	"context"
	"errors"
	"testing"
)

// reviewGiftRuntimeFake 是补发评价赠品测试使用的运行时 Port。
type reviewGiftRuntimeFake struct {
	// ready、running 分别表示自动化中心是否装配、订单账号是否在线。
	ready, running bool
	// outcome、err 是预设的补发结果。
	outcome ReviewGiftOutcome
	err     error
	// calls 记录收到的订单号。
	calls []string
}

// AutomationReady 返回预设的自动化装配状态。
func (f *reviewGiftRuntimeFake) AutomationReady() bool { return f.ready }

// AccountRunning 返回预设的账号在线状态。
func (f *reviewGiftRuntimeFake) AccountRunning(string) bool { return f.running }

// ManualReviewGift 记录调用并返回预设结果。
func (f *reviewGiftRuntimeFake) ManualReviewGift(_ context.Context, order *Order) (ReviewGiftOutcome, error) {
	f.calls = append(f.calls, order.OrderID)
	return f.outcome, f.err
}

// TestReviewGiftServiceGuardsAndForwards 覆盖补发评价赠品的依赖、参数、归属、运行时前提与结果透传。
func TestReviewGiftServiceGuardsAndForwards(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// newRepo 构造只含 cid 账号订单 o1 的仓储。
	newRepo := func() *manualShipRepositoryFake {
		return &manualShipRepositoryFake{ownedIDs: []string{"cid"}, orders: map[string]*Order{"o1": {OrderID: "o1", CookieID: "cid"}, "other": {OrderID: "other", CookieID: "foreign"}}}
	}
	// _, nilErr 是依赖缺失时的结果。
	if _, nilErr := (*ReviewGiftService)(nil).SendReviewGift(ctx, 1, "o1"); nilErr == nil {
		t.Fatal("依赖缺失应返回错误")
	}
	// runtime 是在线且就绪的运行时。
	runtime := &reviewGiftRuntimeFake{ready: true, running: true, outcome: ReviewGiftOutcome{Started: 1, Queued: true}}
	// service 是被测服务。
	service := NewReviewGiftService(newRepo(), runtime)
	// notFound 列出应返回 ErrNotFound 的输入。
	notFound := []struct {
		// userID、orderID 是请求参数。
		userID  int64
		orderID string
	}{{0, "o1"}, {1, "  "}, {1, "missing"}, {1, "other"}}
	// tc 是当前输入。
	for _, tc := range notFound {
		// _, err 是补发结果。
		if _, err := service.SendReviewGift(ctx, tc.userID, tc.orderID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%+v: 应返回 ErrNotFound，err=%v", tc, err)
		}
	}
	// listErrRepo 是账号列表读取失败的仓储。
	listErrRepo := newRepo()
	listErrRepo.listErr = errors.New("db down")
	// _, listErr 是账号列表读取失败时的结果。
	if _, listErr := NewReviewGiftService(listErrRepo, runtime).SendReviewGift(ctx, 1, "o1"); listErr == nil || errors.Is(listErr, ErrNotFound) {
		t.Fatalf("账号列表读取失败应原样返回，err=%v", listErr)
	}
	// _, notReady 是自动化中心未装配时的结果。
	if _, notReady := NewReviewGiftService(newRepo(), &reviewGiftRuntimeFake{}).SendReviewGift(ctx, 1, "o1"); notReady == nil {
		t.Fatal("自动化中心未装配应返回错误")
	}
	// _, offline 是账号离线时的结果。
	if _, offline := NewReviewGiftService(newRepo(), &reviewGiftRuntimeFake{ready: true}).SendReviewGift(ctx, 1, "o1"); !errors.Is(offline, ErrReviewGiftNotEligible) {
		t.Fatalf("账号离线应返回 ErrReviewGiftNotEligible，err=%v", offline)
	}
	// outcome、err 是正常补发结果。
	outcome, err := service.SendReviewGift(ctx, 1, " o1 ")
	if err != nil || outcome.Started != 1 || !outcome.Queued || len(runtime.calls) != 1 || runtime.calls[0] != "o1" {
		t.Fatalf("应透传运行时结果，outcome=%+v err=%v calls=%v", outcome, err, runtime.calls)
	}
	runtime.err = ErrReviewGiftAlreadySent
	// _, sentErr 是运行时报告已发送时的结果。
	if _, sentErr := service.SendReviewGift(ctx, 1, "o1"); !errors.Is(sentErr, ErrReviewGiftAlreadySent) {
		t.Fatalf("应透传运行时错误，err=%v", sentErr)
	}
}
