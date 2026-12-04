package orders

import (
	"context"
	"errors"
	"testing"
)

// manualReviewGiftRepositoryFake 是评价赠品补发用例的订单仓储替身。
type manualReviewGiftRepositoryFake struct {
	// ownedIDs 是当前用户拥有的账号标识。
	ownedIDs []string
	// order 是待返回的订单；为空表示不存在。
	order *Order
	// listErr 是读取账号归属失败时返回的错误。
	listErr error
	// getErr 是读取订单失败时返回的错误。
	getErr error
}

// ListOwnedIDs 返回测试配置的账号归属。
func (f *manualReviewGiftRepositoryFake) ListOwnedIDs(context.Context, int64) ([]string, error) {
	return f.ownedIDs, f.listErr
}

// GetOrder 返回测试配置的订单。
func (f *manualReviewGiftRepositoryFake) GetOrder(context.Context, string) (*Order, error) {
	return f.order, f.getErr
}

// manualReviewGiftRuntimeFake 是评价赠品补发用例的运行时替身。
type manualReviewGiftRuntimeFake struct {
	// ready 表示自动化依赖是否已装配。
	ready bool
	// sent 是补发成功时返回的发送数量。
	sent int
	// giftErr 是补发失败时返回的错误。
	giftErr error
	// calls 记录 ManualReviewGift 调用次数。
	calls int
}

// AutomationReady 返回测试配置的自动化装配状态。
func (f *manualReviewGiftRuntimeFake) AutomationReady() bool { return f.ready }

// ManualReviewGift 记录一次补发调用并返回测试配置结果。
func (f *manualReviewGiftRuntimeFake) ManualReviewGift(context.Context, *Order) (int, error) {
	f.calls++
	return f.sent, f.giftErr
}

// TestManualReviewGiftServiceSuccess 验证归属校验通过后转发自动化补发并返回成功结果。
func TestManualReviewGiftServiceSuccess(t *testing.T) {
	// repository 保存归属与订单事实。
	repository := &manualReviewGiftRepositoryFake{ownedIDs: []string{"cid"}, order: &Order{OrderID: "o1", CookieID: "cid"}}
	// runtime 保存已装配的自动化运行时。
	runtime := &manualReviewGiftRuntimeFake{ready: true, sent: 2}
	// service 是待测应用服务。
	service := NewManualReviewGiftService(repository, runtime)
	// result、err 保存补发结果。
	result, err := service.ManualReviewGift(context.Background(), ManualReviewGiftRequest{UserID: 1, OrderID: "o1"})
	if err != nil || result.Status != "succeeded" || result.SentCount != 2 || runtime.calls != 1 {
		t.Fatalf("成功路径异常: result=%+v err=%v calls=%d", result, err, runtime.calls)
	}
}

// TestManualReviewGiftServiceGuards 验证缺失订单、越权、自动化未装配和业务拒绝路径。
func TestManualReviewGiftServiceGuards(t *testing.T) {
	// cases 覆盖评价赠品补发的主要拒绝分支。
	cases := []struct {
		// name 是场景名称。
		name string
		// repository 是本场景仓储替身。
		repository *manualReviewGiftRepositoryFake
		// runtime 是本场景运行时替身。
		runtime *manualReviewGiftRuntimeFake
		// want 是期望的稳定错误。
		want error
	}{
		{name: "missing", repository: &manualReviewGiftRepositoryFake{ownedIDs: []string{"cid"}}, runtime: &manualReviewGiftRuntimeFake{ready: true}, want: ErrNotFound},
		{name: "forbidden", repository: &manualReviewGiftRepositoryFake{ownedIDs: []string{"other"}, order: &Order{OrderID: "o1", CookieID: "cid"}}, runtime: &manualReviewGiftRuntimeFake{ready: true}, want: ErrForbidden},
		{name: "unavailable", repository: &manualReviewGiftRepositoryFake{ownedIDs: []string{"cid"}, order: &Order{OrderID: "o1", CookieID: "cid"}}, runtime: &manualReviewGiftRuntimeFake{ready: false}, want: ErrReviewGiftUnavailable},
		{name: "rejected", repository: &manualReviewGiftRepositoryFake{ownedIDs: []string{"cid"}, order: &Order{OrderID: "o1", CookieID: "cid"}}, runtime: &manualReviewGiftRuntimeFake{ready: true, giftErr: errors.New("未匹配到规则")}, want: ErrReviewGiftRejected},
	}
	// tc 表示当前拒绝场景。
	for _, tc := range cases {
		// service 是本场景应用服务。
		service := NewManualReviewGiftService(tc.repository, tc.runtime)
		// _, err 保存拒绝结果。
		_, err := service.ManualReviewGift(context.Background(), ManualReviewGiftRequest{UserID: 1, OrderID: "o1"})
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s err=%v want %v", tc.name, err, tc.want)
		}
	}
}
