package orders

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// countingShipRuntime 统计平台确认发货与完整发货次数。
type countingShipRuntime struct {
	// manualShipRuntimeFake 提供其余默认平台行为。
	manualShipRuntimeFake
	// confirms、deliveries 是确认发货与完整发货的调用次数。
	confirms, deliveries int
}

// ConfirmShipment 统计调用并返回预置结果。
func (r *countingShipRuntime) ConfirmShipment(ctx context.Context, accountID, orderID string, userID int64) ConsignResult {
	r.confirms++
	return r.manualShipRuntimeFake.ConfirmShipment(ctx, accountID, orderID, userID)
}

// ManualFullDelivery 统计调用并返回预置结果。
func (r *countingShipRuntime) ManualFullDelivery(ctx context.Context, order *Order) (int, error) {
	r.deliveries++
	return r.manualShipRuntimeFake.ManualFullDelivery(ctx, order)
}

// TestManualShipStopsBlockedAccount 验证账号被平台阻断后本批不再为它请求平台，两种发货方式一致，超量请求直接拒绝。
func TestManualShipStopsBlockedAccount(t *testing.T) {
	// orders、ids 是同一账号的三个待发货订单。
	orders, ids := map[string]*Order{}, []string{}
	// index 是订单序号。
	for index := range 3 {
		// id 是订单标识。
		id := fmt.Sprintf("order-%d", index)
		orders[id] = &Order{OrderID: id, CookieID: "cookie-1", ItemID: "item", BuyerID: "buyer", ChatID: "chat", OrderStatus: "pending_ship"}
		ids = append(ids, id)
	}
	// mode 是当前发货方式。
	for _, mode := range []string{"status_only", "full_delivery"} {
		// runtime 的两种平台调用都返回阻断。
		runtime := &countingShipRuntime{manualShipRuntimeFake: manualShipRuntimeFake{mtopAvailable: true, automationReady: true, accountRunning: true,
			consign: ConsignResult{Messages: []string{"需要验证"}, Blocked: true}, fullDeliveryErr: fmt.Errorf("%w: 需要验证", ErrPlatformBlocked)}}
		// service 是待测手动发货服务。
		service := NewManualShipService(&manualShipRepositoryFake{ownedIDs: []string{"cookie-1"}, orders: orders}, runtime)
		// result、err 是批量发货结果与错误。
		result, err := service.ManualShip(context.Background(), ManualShipRequest{UserID: 1, OrderIDs: ids, ShipMode: mode})
		if err != nil || runtime.confirms+runtime.deliveries != 1 {
			t.Fatalf("%s: err=%v confirms=%d deliveries=%d result=%+v", mode, err, runtime.confirms, runtime.deliveries, result)
		}
		if text := fmt.Sprintf("%+v", result); strings.Count(text, manualShipBlockedMessage) < 2 { // text 是结果文本，用于检查未执行说明。
			t.Fatalf("%s: 剩余订单应标明未执行: %s", mode, text)
		}
	}
	// err 是超量请求的错误。
	if _, err := NewManualShipService(&manualShipRepositoryFake{}, &countingShipRuntime{}).ManualShip(context.Background(), ManualShipRequest{UserID: 1, OrderIDs: make([]string, ManualShipMaxOrders+1)}); !errors.Is(err, ErrManualShipTooMany) {
		t.Fatalf("err=%v", err)
	}
}

// contextAwareCompleteRepository 在终态写入时要求上下文仍然有效。
type contextAwareCompleteRepository struct {
	// refreshRunnerTestRepository 提供其余默认仓储行为。
	*refreshRunnerTestRepository
}

// Complete 拒绝使用已取消的上下文写入终态。
func (r *contextAwareCompleteRepository) Complete(ctx context.Context, jobID, token, status, resultJSON, errorMessage string) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	return r.refreshRunnerTestRepository.Complete(ctx, jobID, token, status, resultJSON, errorMessage)
}

// TestRefreshJobRunnerWritesTerminalStateAfterCancel 验证已完成的刷新在关闭时仍落库成功；因关闭而失败的刷新保持运行中留给恢复扫描。
func TestRefreshJobRunnerWritesTerminalStateAfterCancel(t *testing.T) {
	// ctx 是已取消的运行上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// job 是被执行的任务。
	job := &RefreshJob{ID: "job", UserID: 1}
	// refreshErr 是刷新业务错误；空值表示刷新已完成。
	for _, refreshErr := range []error{nil, context.Canceled} {
		// repository 拒绝已取消的写入。
		repository := &contextAwareCompleteRepository{completeAppliedRepository()}
		// runner、err 是刷新运行器及构造错误。
		runner, err := NewRefreshJobRunner(repository, &refreshRunnerTestRefresher{err: refreshErr}, RefreshJobRunnerOptions{})
		if err != nil {
			t.Fatal(err)
		}
		// runErr 是任务执行结果。
		runErr := runner.RunJob(ctx, job, "token")
		// completed 表示是否写入终态。
		completed := len(repository.completeCalls) == 1
		if completed != (refreshErr == nil) || (runErr == nil) != (refreshErr == nil) {
			t.Fatalf("refreshErr=%v completed=%v runErr=%v", refreshErr, completed, runErr)
		}
	}
}
