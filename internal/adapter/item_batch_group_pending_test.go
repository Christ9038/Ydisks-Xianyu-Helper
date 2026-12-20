package adapter

import (
	"context"
	"errors"
	"testing"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/db"
)

// TestItemGroupAssignmentState 验证重试归组判断与依赖、查询、租约失败分支。
func TestItemGroupAssignmentState(t *testing.T) {
	// store、cleanup 是隔离的测试存储及释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// admin、err 是分组所属用户。
	admin, err := store.Users.GetByUsername(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	// target、targetErr 是模板绑定的分组。
	target, targetErr := store.ItemGroups.Create(ctx, admin.ID, db.ItemGroupWrite{Name: "目标组", AgentReplyWrite: db.AgentReplyWrite{RequestTimeoutSeconds: 10, MaxSessionSeconds: 300}})
	// other、otherErr 是用户手动选择的分组。
	other, otherErr := store.ItemGroups.Create(ctx, admin.ID, db.ItemGroupWrite{Name: "其他组", AgentReplyWrite: db.AgentReplyWrite{RequestTimeoutSeconds: 10, MaxSessionSeconds: 300}})
	if targetErr != nil || otherErr != nil {
		t.Fatal(targetErr, otherErr)
	}
	// repository 是待测适配器。
	repository := NewItemBatchRepository(store)
	// check 断言指定商品对指定分组的判断结果。
	check := func(groupID string, wantPending, wantMissing bool) {
		t.Helper()
		// got、checkErr 是判断结果。
		pending, missing, checkErr := repository.ItemGroupAssignmentState(ctx, admin.ID, "cid", "item-1", groupID)
		if checkErr != nil || pending != wantPending || missing != wantMissing {
			t.Fatalf("group=%s pending=%v missing=%v err=%v", groupID, pending, missing, checkErr)
		}
	}
	check(target.ID, true, false)
	check("deleted-group", false, true)
	// assignErr 是模拟用户手动归组的错误。
	if assignErr := store.ItemGroups.AssignItem(ctx, admin.ID, "cid", "item-1", other.ID); assignErr != nil {
		t.Fatal(assignErr)
	}
	check(target.ID, false, false)
	check("deleted-group", false, false)

	// emptyErr 是缺少数据库依赖时的错误。
	if _, _, emptyErr := (&ItemBatchRepository{}).ItemGroupAssignmentState(ctx, admin.ID, "cid", "item-1", target.ID); emptyErr == nil {
		t.Fatal("缺少依赖应报错")
	}
	// dropEmptyErr 是缺少数据库依赖时清除目标的错误。
	if dropEmptyErr := (&ItemBatchRepository{}).DropItemGroupTarget(ctx, itemapp.BatchRow{}, "w"); dropEmptyErr == nil {
		t.Fatal("缺少依赖应报错")
	}
	// badErr 是检查点损坏时的错误。
	if badErr := repository.DropItemGroupTarget(ctx, itemapp.BatchRow{RawJSON: "{"}, "w"); badErr == nil {
		t.Fatal("损坏的检查点应报错")
	}
	// leaseErr 是租约失效时的错误。
	if leaseErr := repository.DropItemGroupTarget(ctx, itemapp.BatchRow{ID: 999, ItemID: "item-1", RawJSON: `{"item_group_id":"g"}`}, "w"); !errors.Is(leaseErr, itemapp.ErrBatchLeaseLost) {
		t.Fatalf("租约失效应返回 ErrBatchLeaseLost: %v", leaseErr)
	}
	// noGroups 是缺少分组依赖的存储副本。
	noGroups := db.NewStore(store.DB, store.Dialect)
	noGroups.ItemGroups = nil
	// noGroupsErr 是缺少分组依赖时的错误。
	if _, _, noGroupsErr := NewItemBatchRepository(noGroups).ItemGroupAssignmentState(ctx, admin.ID, "cid", "item-1", target.ID); noGroupsErr == nil {
		t.Fatal("缺少分组依赖应报错")
	}
	// canceled、cancel 用于触发分组查询失败。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	// listErr 是查询失败的错误。
	if _, _, listErr := repository.ItemGroupAssignmentState(canceled, admin.ID, "cid", "item-1", target.ID); listErr == nil {
		t.Fatal("查询失败应报错")
	}
}
