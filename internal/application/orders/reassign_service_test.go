package orders

import (
	"context"
	"errors"
	"testing"
)

// reassignRepositoryFake 为改挂用例提供可编程仓储。
type reassignRepositoryFake struct {
	// ownedIDs 是用户拥有的账号。
	ownedIDs []string
	// order 是待改挂订单。
	order *Order
	// itemOwned 表示目标账号是否拥有商品。
	itemOwned bool
	// persist 是改挂事务结果。
	persist ReassignPersistenceResult
	// persistErr 是改挂事务错误。
	persistErr error
	// listErr、getErr、itemErr 分别是列表、读取、商品校验错误。
	listErr, getErr, itemErr error
	// lastTarget、lastVersion 记录最近一次持久化参数。
	lastTarget  string
	lastVersion int
}

// ListOwnedIDs 返回测试账号集合。
func (f *reassignRepositoryFake) ListOwnedIDs(context.Context, int64) ([]string, error) {
	return f.ownedIDs, f.listErr
}

// GetOrder 返回测试订单。
func (f *reassignRepositoryFake) GetOrder(context.Context, string) (*Order, error) {
	return f.order, f.getErr
}

// ItemExistsOnCookie 返回商品归属。
func (f *reassignRepositoryFake) ItemExistsOnCookie(context.Context, string, string) (bool, error) {
	return f.itemOwned, f.itemErr
}

// ManualReassignOwnership 记录参数并返回配置结果。
func (f *reassignRepositoryFake) ManualReassignOwnership(_ context.Context, _ int64, _, targetCookieID string, expectedVersion int) (ReassignPersistenceResult, error) {
	f.lastTarget = targetCookieID
	f.lastVersion = expectedVersion
	return f.persist, f.persistErr
}

// TestReassignServiceSuccess 验证确认后改挂并透传已发卡提示。
func TestReassignServiceSuccess(t *testing.T) {
	// repository 保存成功路径仓储。
	repository := &reassignRepositoryFake{
		ownedIDs:  []string{"buyer", "seller"},
		order:     &Order{OrderID: "o1", CookieID: "buyer", ItemID: "item-1", Version: 3},
		itemOwned: true,
		persist:   ReassignPersistenceResult{OldCookieID: "buyer", NewCookieID: "seller", CardsAlreadyDelivered: true},
	}
	// service 是人工改挂应用服务。
	service := NewReassignService(repository)
	// result、err 是成功改挂结果。
	result, err := service.Reassign(context.Background(), ReassignRequest{
		UserID: 1, OrderID: "o1", TargetCookieID: "seller", Confirm: true,
	})
	if err != nil || !result.CardsAlreadyDelivered || result.NewCookieID != "seller" || repository.lastVersion != 3 {
		t.Fatalf("result=%+v err=%v version=%d", result, err, repository.lastVersion)
	}
}

// TestReassignServiceGuards 验证未确认、越权、商品不匹配与冲突路径。
func TestReassignServiceGuards(t *testing.T) {
	// base 是可成功改挂的基线仓储。
	base := &reassignRepositoryFake{
		ownedIDs:  []string{"buyer", "seller"},
		order:     &Order{OrderID: "o1", CookieID: "buyer", ItemID: "item-1", Version: 1},
		itemOwned: true,
		persist:   ReassignPersistenceResult{OldCookieID: "buyer", NewCookieID: "seller"},
	}
	// cases 覆盖主要拒绝分支。
	cases := []struct {
		name string
		req  ReassignRequest
		repo *reassignRepositoryFake
		want error
	}{
		{name: "not-confirmed", req: ReassignRequest{UserID: 1, OrderID: "o1", TargetCookieID: "seller"}, repo: base, want: ErrReassignNotConfirmed},
		{name: "forbidden-target", req: ReassignRequest{UserID: 1, OrderID: "o1", TargetCookieID: "seller", Confirm: true}, repo: &reassignRepositoryFake{ownedIDs: []string{"buyer"}, order: base.order, itemOwned: true}, want: ErrForbidden},
		{name: "missing", req: ReassignRequest{UserID: 1, OrderID: "missing", TargetCookieID: "seller", Confirm: true}, repo: &reassignRepositoryFake{ownedIDs: base.ownedIDs}, want: ErrNotFound},
		{name: "same-account", req: ReassignRequest{UserID: 1, OrderID: "o1", TargetCookieID: "buyer", Confirm: true}, repo: base, want: ErrReassignConflict},
		{name: "item-missing", req: ReassignRequest{UserID: 1, OrderID: "o1", TargetCookieID: "seller", Confirm: true}, repo: &reassignRepositoryFake{ownedIDs: base.ownedIDs, order: base.order, itemOwned: false}, want: ErrReassignConflict},
		{name: "persist-conflict", req: ReassignRequest{UserID: 1, OrderID: "o1", TargetCookieID: "seller", Confirm: true}, repo: &reassignRepositoryFake{ownedIDs: base.ownedIDs, order: base.order, itemOwned: true, persistErr: ErrReassignConflict}, want: ErrReassignConflict},
	}
	// tc 是当前拒绝分支用例。
	for _, tc := range cases {
		// service 使用该分支仓储构造改挂服务。
		service := NewReassignService(tc.repo)
		// err 是该分支实际返回的错误。
		_, err := service.Reassign(context.Background(), tc.req)
		if !errors.Is(err, tc.want) {
			t.Fatalf("%s err=%v want=%v", tc.name, err, tc.want)
		}
	}
}
