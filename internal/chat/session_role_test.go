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

// TestApplyLocalSessionRoleSellerAndSiblingBuyer 验证本账号商品写 seller、互拍对端写 buyer、对店客户会话跳过。
func TestApplyLocalSessionRoleSellerAndSiblingBuyer(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// sellerSession 接收本账号卖家角色写入。
	sellerSession := db.ChatSession{}
	// keepSeller 表示本账号商品会话应落库。
	keepSeller, err := applyLocalSessionRole(ctx, roleRepoFake{owned: true}, &sellerSession, "acc-a", "item-1", "me", "peer")
	if err != nil || !keepSeller {
		t.Fatalf("seller keep=%v err=%v", keepSeller, err)
	}
	if sellerSession.AccountRole != "seller" || sellerSession.BuyerUserID != "peer" || sellerSession.SellerUserID != "me" || sellerSession.RoleSource != "local_item" {
		t.Fatalf("sellerSession=%+v", sellerSession)
	}
	// buyerSession 接收互拍买家侧角色写入（对端就是拥有商品的兄弟店）。
	buyerSession := db.ChatSession{}
	// keepBuyer 表示互拍会话应落库。
	keepBuyer, err := applyLocalSessionRole(ctx, roleRepoFake{sibling: "acc-b"}, &buyerSession, "acc-a", "item-1", "me", "acc-b")
	if err != nil || !keepBuyer {
		t.Fatalf("buyer keep=%v err=%v", keepBuyer, err)
	}
	if buyerSession.AccountRole != "buyer" || buyerSession.BuyerUserID != "me" || buyerSession.SellerUserID != "acc-b" || buyerSession.RoleSource != "sibling_account_item" {
		t.Fatalf("buyerSession=%+v", buyerSession)
	}
	// leakedSession 是对店商品但与外部客户的会话，不得写入本店。
	leakedSession := db.ChatSession{}
	// keepLeak 必须为 false。
	keepLeak, err := applyLocalSessionRole(ctx, roleRepoFake{sibling: "acc-b"}, &leakedSession, "acc-a", "item-1", "me", "external-customer")
	if err != nil || keepLeak {
		t.Fatalf("leak keep=%v err=%v session=%+v", keepLeak, err, leakedSession)
	}
	// unknownSession 在无本地证据时保持不变并允许落库。
	unknownSession := db.ChatSession{AccountRole: "unknown"}
	// keepUnknown 表示无归属证据时仍落库。
	keepUnknown, err := applyLocalSessionRole(ctx, roleRepoFake{}, &unknownSession, "acc-a", "item-1", "me", "peer")
	if err != nil || !keepUnknown {
		t.Fatalf("unknown keep=%v err=%v", keepUnknown, err)
	}
	if unknownSession.AccountRole != "unknown" {
		t.Fatalf("unknownSession=%+v", unknownSession)
	}
}

// TestRecordConversationPageSkipsForeignAccountPair 验证本账号不在 pair 内的联系人不会写入本店。
func TestRecordConversationPageSkipsForeignAccountPair(t *testing.T) {
	// store、cleanup 是隔离的测试数据库与收尾函数。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// service 是聊天领域服务。
	service := New(store)
	// ctx 是测试上下文。
	ctx := context.Background()
	// body 模拟企业店刷新时混入「个人店与外部客户」会话：pair 双方都不是本店 account-1。
	body := map[string]any{
		"userConvs": []any{
			map[string]any{
				"singleChatUserConversation": map[string]any{
					"visible": float64(1),
					"lastMessage": map[string]any{"message": map[string]any{"createAt": float64(100), "content": map[string]any{"custom": map[string]any{"summary": "串号消息"}}}},
					"singleChatConversation": map[string]any{
						"cid":        "leak-chat@goofish",
						"pairFirst":  "2481365711@goofish",
						"pairSecond": "customer-9@goofish",
						"extension":  map[string]any{"itemId": "item-personal", "itemTitle": "农场脚本"},
					},
				},
			},
			map[string]any{
				"singleChatUserConversation": map[string]any{
					"visible": float64(1),
					"lastMessage": map[string]any{"message": map[string]any{"createAt": float64(200), "content": map[string]any{"custom": map[string]any{"summary": "本店会话"}}}},
					"singleChatConversation": map[string]any{
						"cid":        "own-chat@goofish",
						"pairFirst":  "account-1@goofish",
						"pairSecond": "buyer@goofish",
						"extension":  map[string]any{"itemId": "item-enterprise", "itemTitle": "企业店商品"},
					},
				},
			},
		},
	}
	if _, err := service.RecordConversationPage(ctx, "account-1", "account-1", body); err != nil {
		t.Fatal(err)
	}
	// count 是本店 cookie 下落库会话数。
	var count int
	if queryErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_sessions WHERE cookie_id=?`, "account-1").Scan(&count); queryErr != nil {
		t.Fatal(queryErr)
	}
	if count != 1 {
		t.Fatalf("expected only own-chat under account-1, got count=%d", count)
	}
	// chatID 是唯一落库的会话标识。
	var chatID string
	if queryErr := store.DB.QueryRowContext(ctx, `SELECT chat_id FROM chat_sessions WHERE cookie_id=?`, "account-1").Scan(&chatID); queryErr != nil {
		t.Fatal(queryErr)
	}
	if chatID != "own-chat" {
		t.Fatalf("chat_id=%s", chatID)
	}
}
