package chat

import (
	"context"
	"testing"

	"xianyu-go/internal/db"
)

// roleRepoFake 是 applyLocalSessionRole 的最小归属替身。
type roleRepoFake struct {
	owned   bool
	sibling string
}

// ItemExists 返回预设本账号商品归属。
func (f roleRepoFake) ItemExists(context.Context, string, string) (bool, error) {
	return f.owned, nil
}

// SiblingCookieOwningItem 返回预设兄弟账号商品归属。
func (f roleRepoFake) SiblingCookieOwningItem(context.Context, string, string) (string, error) {
	return f.sibling, nil
}

// SessionRole 满足接口，测试中不调用。
func (f roleRepoFake) SessionRole(context.Context, string, string, string) (db.ChatSession, error) {
	return db.ChatSession{}, nil
}

// UpdateSessionRole 满足接口，测试中不调用。
func (f roleRepoFake) UpdateSessionRole(context.Context, string, string, string, string, string, string, string) error {
	return nil
}

// TestApplyLocalSessionRoleSellerAndSiblingBuyer 验证本账号商品写 seller、兄弟账号商品写 buyer。
func TestApplyLocalSessionRoleSellerAndSiblingBuyer(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// sellerSession 接收本账号卖家角色写入。
	sellerSession := db.ChatSession{}
	if err := applyLocalSessionRole(ctx, roleRepoFake{owned: true}, &sellerSession, "acc-a", "item-1", "me", "peer"); err != nil {
		t.Fatal(err)
	}
	if sellerSession.AccountRole != "seller" || sellerSession.BuyerUserID != "peer" || sellerSession.SellerUserID != "me" || sellerSession.RoleSource != "local_item" {
		t.Fatalf("sellerSession=%+v", sellerSession)
	}
	// buyerSession 接收互拍买家侧角色写入。
	buyerSession := db.ChatSession{}
	if err := applyLocalSessionRole(ctx, roleRepoFake{sibling: "acc-b"}, &buyerSession, "acc-a", "item-1", "me", "peer"); err != nil {
		t.Fatal(err)
	}
	if buyerSession.AccountRole != "buyer" || buyerSession.BuyerUserID != "me" || buyerSession.SellerUserID != "peer" || buyerSession.RoleSource != "sibling_account_item" {
		t.Fatalf("buyerSession=%+v", buyerSession)
	}
	// unknownSession 在无本地证据时保持不变。
	unknownSession := db.ChatSession{AccountRole: "unknown"}
	if err := applyLocalSessionRole(ctx, roleRepoFake{}, &unknownSession, "acc-a", "item-1", "me", "peer"); err != nil {
		t.Fatal(err)
	}
	if unknownSession.AccountRole != "unknown" {
		t.Fatalf("unknownSession=%+v", unknownSession)
	}
}
