package db

import (
	"context"
	"testing"
)

// TestItemGroupsExcludeDeletedItems 验证软删除商品不计入分组成员，恢复后回到原组。
func TestItemGroupsExcludeDeletedItems(t *testing.T) {
	// store、account 是带一个账号的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是测试上下文。
	ctx := context.Background()
	// owner 是分组所属用户。
	owner := testGroupOwner(t, store)
	// group、err 是新建分组。
	group, err := store.ItemGroups.Create(ctx, owner, ItemGroupWrite{Name: "组",
		AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 10, MaxSessionSeconds: 60}})
	if err != nil {
		t.Fatal(err)
	}
	// err 表示商品写入错误。
	if err := store.Items.Upsert(ctx, &ItemInfoRow{CookieID: account, ItemID: "item-1"}); err != nil {
		t.Fatal(err)
	}
	assignGroupMembers(t, store, group.ID, groupMembers(account, "item-1"))
	// count 返回分组当前成员数。
	count := func() int {
		t.Helper()
		// got、getErr 是读回的分组。
		got, getErr := store.ItemGroups.Get(ctx, owner, group.ID)
		if getErr != nil {
			t.Fatal(getErr)
		}
		return len(got.Items)
	}
	// err 表示软删除错误。
	if err := store.Items.Delete(ctx, account, "item-1"); err != nil {
		t.Fatal(err)
	}
	// got 是软删除后的成员数。
	if got := count(); got != 0 {
		t.Fatalf("软删除商品不应计入分组: %d", got)
	}
	// err 表示恢复商品的写入错误。
	if err := store.Items.UpsertBasic(ctx, &ItemInfoRow{CookieID: account, ItemID: "item-1"}); err != nil {
		t.Fatal(err)
	}
	// got 是商品恢复后的成员数。
	if got := count(); got != 1 {
		t.Fatalf("商品恢复后应回到原组: %d", got)
	}
}
