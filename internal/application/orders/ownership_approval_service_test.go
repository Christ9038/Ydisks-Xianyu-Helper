package orders

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// approvalRecoveryFixture 构造 #159 场景的同步夹具：订单 wrong 错挂在账号 acc-a，A 不是平台买家，自动恢复不会放行。
// approvals 是预置的人工确认；返回仓储替身与平台返回的已售订单。
func approvalRecoveryFixture(approvals map[string]OwnershipApproval) (*soldRecoveryRepository, RefreshSoldOrder) {
	// repository 预置错挂快照；自动恢复返回不可迁移，迫使编排走人工确认路径。
	repository := &soldRecoveryRepository{
		refreshRepositoryFake: refreshRepositoryFake{orders: map[string]*Order{}, approvals: approvals},
		ownership: map[string]RefreshOwnership{
			"wrong": {OrderID: "wrong", CookieID: "acc-a", BuyerID: "real-buyer", ItemID: "item", Owned: true, Version: 3},
		},
		recoveryErr: ErrSoldRecoveryUnsafe,
	}
	return repository, RefreshSoldOrder{OrderID: "wrong", BuyerID: "real-buyer", ItemID: "item", OrderStatus: "shipped"}
}

// TestSoldRecoveryConsumesOwnershipApproval 验证卖家同步在平台确认订单后消费指向本账号的人工确认并计入修正。
func TestSoldRecoveryConsumesOwnershipApproval(t *testing.T) {
	// repository、remote 是带确认的错挂夹具。
	repository, remote := approvalRecoveryFixture(map[string]OwnershipApproval{"wrong": {OrderID: "wrong", TargetCookieID: "acc-seller"}})
	// service 只使用持久化依赖，不请求平台。
	service := &RefreshService{repository: repository}
	// result、err 是同步写入结果。
	_, _, result, _, err := service.persistSoldSnapshot(context.Background(), 7, "acc-seller", "seller-uid", []RefreshSoldOrder{remote})
	if err != nil || result.Reassigned != 1 || repository.approvedRecoveries != 1 || len(result.Results) != 1 ||
		!result.Results[0].Success || result.Results[0].Message != "已按人工确认改挂到本账号" {
		t.Fatalf("应按确认迁移: result=%+v err=%v", result, err)
	}
}

// TestSoldRecoveryApprovalNotApplicable 验证没有确认、确认指向其他账号或平台证据不足时不调用人工迁移，并提示确认入口。
func TestSoldRecoveryApprovalNotApplicable(t *testing.T) {
	// cases 是不适用人工确认的场景。
	cases := []struct {
		// name 是场景名。
		name string
		// approvals 是预置确认。
		approvals map[string]OwnershipApproval
		// seller 是已售请求会话身份，空值表示无法证明卖家。
		seller string
	}{
		{"无确认", nil, "seller-uid"},
		{"确认指向其他账号", map[string]OwnershipApproval{"wrong": {OrderID: "wrong", TargetCookieID: "acc-other"}}, "seller-uid"},
		{"缺少卖家会话身份", map[string]OwnershipApproval{"wrong": {OrderID: "wrong", TargetCookieID: "acc-seller"}}, ""},
	}
	// tc 是当前场景。
	for _, tc := range cases {
		// t 接收当前场景断言。
		t.Run(tc.name, func(t *testing.T) {
			// repository、remote 是错挂夹具。
			repository, remote := approvalRecoveryFixture(tc.approvals)
			// service 只使用持久化依赖。
			service := &RefreshService{repository: repository}
			// result、err 是同步写入结果。
			_, _, result, _, err := service.persistSoldSnapshot(context.Background(), 7, "acc-seller", tc.seller, []RefreshSoldOrder{remote})
			if !errors.Is(err, ErrSoldRecoveryUnsafe) || repository.approvedRecoveries != 0 || len(result.Results) != 1 ||
				!strings.Contains(result.Results[0].Error, "改挂到真实卖家账号") {
				t.Fatalf("不应尝试人工迁移: result=%+v err=%v recoveries=%d", result, err, repository.approvedRecoveries)
			}
		})
	}
}

// TestSoldRecoveryApprovalStaleAndInfrastructureErrors 验证确认失效展示重新确认提示，读取确认失败按基础设施错误中断。
func TestSoldRecoveryApprovalStaleAndInfrastructureErrors(t *testing.T) {
	// repository、remote 是带确认、但迁移返回确认失效的夹具。
	repository, remote := approvalRecoveryFixture(map[string]OwnershipApproval{"wrong": {OrderID: "wrong", TargetCookieID: "acc-seller"}})
	repository.approvedRecoveryErr = ErrOwnershipApprovalStale
	// service 只使用持久化依赖。
	service := &RefreshService{repository: repository}
	// result、err 是确认失效时的同步结果。
	_, _, result, _, err := service.persistSoldSnapshot(context.Background(), 7, "acc-seller", "seller-uid", []RefreshSoldOrder{remote})
	if !errors.Is(err, ErrSoldRecoveryUnsafe) || len(result.Results) != 1 || result.Results[0].Error != ErrOwnershipApprovalStale.Error() {
		t.Fatalf("确认失效应提示重新确认: result=%+v err=%v", result, err)
	}
	// failure 是读取确认的数据库故障。
	failure := errors.New("确认读取失败")
	repository, remote = approvalRecoveryFixture(nil)
	repository.approvalErr = failure
	service = &RefreshService{repository: repository}
	if // err 必须保留读取故障，不能伪装成普通冲突。
	_, _, _, _, err := service.persistSoldSnapshot(context.Background(), 7, "acc-seller", "seller-uid", []RefreshSoldOrder{remote}); !errors.Is(err, failure) {
		t.Fatalf("读取确认失败应中断: %v", err)
	}
	// unsafe 是人工迁移仍不可迁移（如补偿未完成）时的结果。
	repository, remote = approvalRecoveryFixture(map[string]OwnershipApproval{"wrong": {OrderID: "wrong", TargetCookieID: "acc-seller"}})
	repository.approvedRecoveryErr = ErrSoldRecoveryUnsafe
	service = &RefreshService{repository: repository}
	if // result、err 是仍不可迁移时的结果。
	_, _, result, _, err := service.persistSoldSnapshot(context.Background(), 7, "acc-seller", "seller-uid", []RefreshSoldOrder{remote}); !errors.Is(err, ErrSoldRecoveryUnsafe) ||
		!strings.Contains(result.Results[0].Error, "改挂到真实卖家账号") {
		t.Fatalf("仍不可迁移应保留失败明细: result=%+v err=%v", result, err)
	}
}

// approvalRepositoryFake 是改挂确认服务的内存替身。
type approvalRepositoryFake struct {
	// ownership 是订单归属读取结果。
	ownership RefreshOwnership
	// ownershipErr 是订单归属读取错误。
	ownershipErr error
	// saveErr 是保存确认的预设错误。
	saveErr error
	// saved、deleted 记录收到的保存与删除调用。
	saved, deleted []string
	// approval、found 是预设的读取结果。
	approval OwnershipApproval
	found    bool
}

// SaveOwnershipApproval 记录保存调用并返回预设结果。
func (f *approvalRepositoryFake) SaveOwnershipApproval(_ context.Context, _ int64, orderID, target string) (OwnershipApproval, error) {
	f.saved = append(f.saved, orderID+">"+target)
	return OwnershipApproval{OrderID: orderID, TargetCookieID: target, ApprovedAt: 1}, f.saveErr
}

// FindOwnershipApproval 返回预设确认。
func (f *approvalRepositoryFake) FindOwnershipApproval(context.Context, int64, string) (OwnershipApproval, bool, error) {
	return f.approval, f.found, nil
}

// DeleteOwnershipApproval 记录删除调用。
func (f *approvalRepositoryFake) DeleteOwnershipApproval(_ context.Context, _ int64, orderID string) error {
	f.deleted = append(f.deleted, orderID)
	return nil
}

// FindOrderOwnership 返回预设归属。
func (f *approvalRepositoryFake) FindOrderOwnership(context.Context, int64, string) (RefreshOwnership, error) {
	return f.ownership, f.ownershipErr
}

// TestOwnershipApprovalServiceRules 验证确认服务的参数校验、透传与撤销前的归属检查。
func TestOwnershipApprovalServiceRules(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	if // err 验证未初始化依赖。
	_, err := (*OwnershipApprovalService)(nil).Approve(ctx, 1, "o", "t"); err == nil {
		t.Fatal("未初始化依赖应报错")
	}
	// repository、service 是被测服务及其替身。
	repository := &approvalRepositoryFake{ownership: RefreshOwnership{Owned: true}}
	// service 是被测服务实例
	service := NewOwnershipApprovalService(repository)
	if // err 保存本步骤的错误，用于断言预期的成功或拒绝
	_, err := service.Approve(ctx, 1, " ", "t"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("空订单号应视为不存在: %v", err)
	}
	if // err 保存本步骤的错误，用于断言预期的成功或拒绝
	_, err := service.Approve(ctx, 1, "o", " "); !errors.Is(err, ErrOwnershipApprovalTargetForbidden) {
		t.Fatalf("空目标账号应拒绝: %v", err)
	}
	if // approval、err 是正常确认结果。
	approval, err := service.Approve(ctx, 1, " o ", " t "); err != nil || approval.TargetCookieID != "t" || len(repository.saved) != 1 || repository.saved[0] != "o>t" {
		t.Fatalf("确认应去除空白后透传: %+v %v %v", approval, err, repository.saved)
	}
	if // err 验证撤销透传。
	err := service.Revoke(ctx, 1, "o"); err != nil || len(repository.deleted) != 1 {
		t.Fatalf("撤销应透传: %v %v", err, repository.deleted)
	}
	repository.ownership = RefreshOwnership{}
	if // err 验证越权订单不能撤销。
	err := service.Revoke(ctx, 1, "o"); !errors.Is(err, ErrNotFound) || len(repository.deleted) != 1 {
		t.Fatalf("越权撤销应视为不存在: %v", err)
	}
	repository.ownershipErr = ErrNotFound
	if // err 保存本步骤的错误，用于断言预期的成功或拒绝
	err := service.Revoke(ctx, 1, "o"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在订单撤销: %v", err)
	}
	if // err 保存本步骤的错误，用于断言预期的成功或拒绝
	err := service.Revoke(ctx, 1, " "); !errors.Is(err, ErrNotFound) {
		t.Fatalf("空订单号撤销: %v", err)
	}
	repository.approval, repository.found = OwnershipApproval{OrderID: "o", TargetCookieID: "t"}, true
	if // got、found、err 是读取结果。
	got, found, err := service.Get(ctx, 1, "o"); err != nil || !found || got.TargetCookieID != "t" {
		t.Fatalf("读取确认 %+v %v %v", got, found, err)
	}
}

// TestDetailServiceIncludesOwnershipApproval 验证订单详情带出待执行确认，读取失败时返回错误而不是静默省略。
func TestDetailServiceIncludesOwnershipApproval(t *testing.T) {
	// repository 预置可见订单与确认。
	repository := &detailRepositoryStub{order: &Order{OrderID: "o", CookieID: "c"}, owned: true,
		approval: OwnershipApproval{OrderID: "o", TargetCookieID: "seller"}, approvalFound: true}
	// result、err 是详情结果。
	result, err := NewDetailService(repository).GetView(context.Background(), 1, "o")
	if err != nil || result.OwnershipApproval == nil || result.OwnershipApproval.TargetCookieID != "seller" {
		t.Fatalf("详情应包含确认: %+v %v", result, err)
	}
	repository.approvalFound = false
	if result, err = NewDetailService(repository).GetView(context.Background(), 1, "o"); err != nil || result.OwnershipApproval != nil {
		t.Fatalf("无确认时应为空: %+v %v", result, err)
	}
	// failure 是读取确认的数据库故障。
	failure := errors.New("确认读取失败")
	repository.approvalErr = failure
	if // err 保存本步骤的错误，用于断言预期的成功或拒绝
	_, err := NewDetailService(repository).GetView(context.Background(), 1, "o"); !errors.Is(err, failure) {
		t.Fatalf("读取失败应返回错误: %v", err)
	}
}

// TestManualFullDeliveryRequiresConfirmationAfterPriorDelivery 验证曾发过货的订单完整发货需要二次确认，确认后才执行；仅改状态的发货不受影响。
func TestManualFullDeliveryRequiresConfirmationAfterPriorDelivery(t *testing.T) {
	// newFixture 创建一笔待发货订单；shipped 控制系统发货标记，records 是卡密台账条数，recordsErr 是台账读取错误。
	newFixture := func(shipped bool, records int, recordsErr error) (*manualShipRepositoryFake, *manualShipRuntimeFake) {
		// order 是待发货订单夹具。
		order := &Order{OrderID: "order-1", CookieID: "cookie-1", BuyerID: "b", ChatID: "c", OrderStatus: "2", SystemShipped: shipped}
		// repository 是带预设台账条数的订单仓储替身。
		repository := &manualShipRepositoryFake{ownedIDs: []string{"cookie-1"}, saleRecords: records, saleRecordsErr: recordsErr, orders: map[string]*Order{"order-1": order}}
		// runtime 是可完整发货、可确认发货的运行时替身。
		runtime := &manualShipRuntimeFake{automationReady: true, accountRunning: true, sentCount: 1, mtopAvailable: true, consign: ConsignResult{Success: true}}
		return repository, runtime
	}
	// cases 覆盖系统发货标记、其他账号的卡密台账与台账读取失败三种需要确认的情况。
	cases := []struct {
		// name 是场景名。
		name string
		// shipped、records、recordsErr 是夹具参数。
		shipped    bool
		records    int
		recordsErr error
	}{
		{"系统已发货", true, 0, nil},
		{"已有卡密台账", false, 1, nil},
		{"台账读取失败", false, 0, errors.New("db down")},
	}
	// tc 是当前场景。
	for _, tc := range cases {
		// t 接收当前场景断言。
		t.Run(tc.name, func(t *testing.T) {
			// repository、runtime 是当前场景夹具。
			repository, runtime := newFixture(tc.shipped, tc.records, tc.recordsErr)
			// service 是被测手动发货服务。
			service := NewManualShipService(repository, runtime)
			// result、err 是未确认时的完整发货结果。
			result, err := service.ManualShip(context.Background(), ManualShipRequest{UserID: 7, OrderIDs: []string{"order-1"}, ShipMode: "full_delivery"})
			if err != nil || result.FailedCount != 1 || result.Results[0].Status != ManualShipNeedsConfirmation || len(runtime.notifications) != 0 {
				t.Fatalf("未确认时不应发货: %+v err=%v", result, err)
			}
			// wantMessage 是当前场景应展示的说明：读取失败不得声称已经发过货。
			wantMessage := priorDeliveryMessage
			if tc.recordsErr != nil {
				wantMessage = priorDeliveryUnknownMessage
			}
			if result.Results[0].Message != wantMessage {
				t.Fatalf("二次确认说明=%q want=%q", result.Results[0].Message, wantMessage)
			}
			result, err = service.ManualShip(context.Background(), ManualShipRequest{UserID: 7, OrderIDs: []string{"order-1"}, ShipMode: "full_delivery", ConfirmPriorDelivery: true})
			if err != nil || result.SuccessCount != 1 {
				t.Fatalf("确认后应执行完整发货: %+v err=%v", result, err)
			}
		})
	}
	// repository、runtime 是无历史发货的订单夹具，完整发货无需确认。
	repository, runtime := newFixture(false, 0, nil)
	if // result、err 是直接完整发货结果。
	result, err := NewManualShipService(repository, runtime).ManualShip(context.Background(), ManualShipRequest{UserID: 7, OrderIDs: []string{"order-1"}, ShipMode: "full_delivery"}); err != nil || result.SuccessCount != 1 {
		t.Fatalf("无历史发货应直接执行: %+v err=%v", result, err)
	}
	// 只确认发货状态不会重复发卡，不需要二次确认。
	repository, runtime = newFixture(true, 1, nil)
	if // result、err 是仅确认状态的发货结果。
	result, err := NewManualShipService(repository, runtime).ManualShip(context.Background(), ManualShipRequest{UserID: 7, OrderIDs: []string{"order-1"}, ShipMode: "status_only"}); err != nil || result.SuccessCount != 1 {
		t.Fatalf("仅确认状态无需二次确认: %+v err=%v", result, err)
	}
}
