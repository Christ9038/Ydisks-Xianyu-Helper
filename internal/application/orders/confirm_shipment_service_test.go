package orders

import (
	"context"
	"errors"
	"testing"
)

// confirmShipmentPortFake 同时实现确认发货服务的仓储与运行时 Port。
type confirmShipmentPortFake struct {
	// ready 表示自动化中心是否装配。
	ready bool
	// order、orderErr 是预设的订单读取结果。
	order    *Order
	orderErr error
	// owned、ownedErr 是预设的账号归属结果。
	owned    []string
	ownedErr error
	// confirmErr 是预设登记结果；calls 记录账号与订单号。
	confirmErr error
	calls      []string
}

// ListOwnedIDs 返回预设账号归属。
func (f *confirmShipmentPortFake) ListOwnedIDs(context.Context, int64) ([]string, error) {
	return f.owned, f.ownedErr
}

// GetOrder 返回预设订单。
func (f *confirmShipmentPortFake) GetOrder(context.Context, string) (*Order, error) {
	return f.order, f.orderErr
}

// AutomationReady 返回预设装配状态。
func (f *confirmShipmentPortFake) AutomationReady() bool { return f.ready }

// RequestShipmentConfirm 记录登记请求并返回预设结果。
func (f *confirmShipmentPortFake) RequestShipmentConfirm(_ context.Context, cookieID, orderID string) error {
	f.calls = append(f.calls, cookieID+"/"+orderID)
	return f.confirmErr
}

// TestConfirmShipmentService 覆盖依赖缺失、参数、归属、装配状态与登记结果转发；归属校验未通过时不得登记。
func TestConfirmShipmentService(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// err 是未初始化服务的结果。
	if err := (*ConfirmShipmentService)(nil).ConfirmShipment(ctx, 1, "o1"); err == nil {
		t.Fatal("未初始化服务必须报错")
	}
	// order 是账号 acc 的订单；rejection 是预设拒绝原因；broken 是归属读取错误。
	order, rejection, broken := &Order{OrderID: "o1", CookieID: "acc"}, &ConfirmShipmentRejection{Code: ConfirmShipmentCodeNotPending, Reason: "未付款"}, errors.New("owned")
	// cases 覆盖全部分支。
	cases := []struct {
		// name 是用例名称；fake 是依赖替身；userID、orderID 是调用参数。
		name    string
		fake    *confirmShipmentPortFake
		userID  int64
		orderID string
		// want 是期望错误，anyErr 表示只要求非空；calls 是期望登记次数。
		want   error
		anyErr bool
		calls  int
	}{
		{"未登录", &confirmShipmentPortFake{}, 0, "o1", ErrNotFound, false, 0},
		{"空订单号", &confirmShipmentPortFake{}, 1, " ", ErrNotFound, false, 0},
		{"订单不存在", &confirmShipmentPortFake{orderErr: ErrNotFound}, 1, "o1", ErrNotFound, false, 0},
		{"归属读取失败", &confirmShipmentPortFake{order: order, ownedErr: broken}, 1, "o1", broken, false, 0},
		{"其他用户订单", &confirmShipmentPortFake{order: order, owned: []string{"other"}, ready: true}, 1, "o1", ErrNotFound, false, 0},
		{"自动化未装配", &confirmShipmentPortFake{order: order, owned: []string{"acc"}}, 1, "o1", nil, true, 0},
		{"条件不满足", &confirmShipmentPortFake{order: order, owned: []string{"acc"}, ready: true, confirmErr: rejection}, 1, "o1", rejection, false, 1},
		{"登记成功", &confirmShipmentPortFake{order: order, owned: []string{"acc"}, ready: true}, 1, " o1 ", nil, false, 1},
	}
	// tc 是当前用例。
	for _, tc := range cases {
		// err 是登记结果。
		err := NewConfirmShipmentService(tc.fake, tc.fake).ConfirmShipment(ctx, tc.userID, tc.orderID)
		if (tc.anyErr && err == nil) || (!tc.anyErr && !errors.Is(err, tc.want)) || len(tc.fake.calls) != tc.calls {
			t.Fatalf("%s: err=%v calls=%v", tc.name, err, tc.fake.calls)
		}
		if tc.calls == 1 && tc.fake.calls[0] != "acc/o1" {
			t.Fatalf("%s: 登记参数 %v", tc.name, tc.fake.calls)
		}
	}
}
