package chat

import (
	"context"
	"testing"

	"xianyu-go/internal/db"
)

// TestSessionCreationUsesLocalItemRole 验证实时消息和联系人创建会话时会用本地商品确定买卖双方且不访问平台。
func TestSessionCreationUsesLocalItemRole(t *testing.T) {
	// store 和 cleanup 提供迁移后的隔离 SQLite 数据库及关闭责任。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// ctx 控制当前测试的纯本地仓储操作。
	ctx := context.Background()
	// itemErr 保存账号本地商品夹具写入结果。
	if itemErr := store.Items.Upsert(ctx, &db.ItemInfoRow{CookieID: "account-1", ItemID: "owned-item", ItemTitle: "本地商品"}); itemErr != nil {
		t.Fatal(itemErr)
	}
	// service 是使用生产仓储适配器的聊天领域服务。
	service := New(store)
	// stored、inserted 和 recordErr 是实时消息落库及去重结果。
	stored, inserted, recordErr := service.RecordIncoming(ctx, Incoming{
		AccountID: "account-1", AccountUserID: "seller-self", ChatID: "live-chat", BuyerID: "buyer-peer",
		BuyerName: "对方", ItemID: "owned-item", MessageID: "live-message", Text: "你好", ObservedAt: 1000,
	})
	if recordErr != nil || !inserted || stored == nil {
		t.Fatalf("record incoming message=%+v inserted=%v err=%v", stored, inserted, recordErr)
	}
	// liveRole 和 liveRoleErr 验证实时会话在首次创建时已经固定当前账号为卖家。
	liveRole, liveRoleErr := store.Chats.SessionRole(ctx, "account-1", "live-chat", "owned-item")
	if liveRoleErr != nil || liveRole.AccountRole != "seller" || liveRole.BuyerUserID != "buyer-peer" || liveRole.SellerUserID != "seller-self" || liveRole.RoleSource != "local_item" {
		t.Fatalf("live role=%+v err=%v", liveRole, liveRoleErr)
	}
	// body 是联系人接口返回的本地合成会话页，商品同样已在当前账号商品表中。
	body := map[string]any{"userConvs": []any{map[string]any{"singleChatUserConversation": map[string]any{
		"visible": float64(1), "modifyTime": float64(2000),
		"singleChatConversation": map[string]any{"cid": "contact-chat@goofish", "pairFirst": "seller-self@goofish", "pairSecond": "contact-peer@goofish", "extension": map[string]any{"itemId": "owned-item"}},
		"lastMessage":            map[string]any{"message": map[string]any{"createAt": float64(2000), "content": map[string]any{"custom": map[string]any{"summary": "联系人消息"}}}},
	}}}}
	// page 和 pageErr 保存联系人页解析结果。
	page, pageErr := service.RecordConversationPage(ctx, "account-1", "seller-self", body)
	if pageErr != nil || page.HasMore {
		t.Fatalf("record conversations page=%+v err=%v", page, pageErr)
	}
	// contactRole 和 contactRoleErr 验证联系人会话在创建阶段已经固定双方身份。
	contactRole, contactRoleErr := store.Chats.SessionRole(ctx, "account-1", "contact-chat", "owned-item")
	if contactRoleErr != nil || contactRole.AccountRole != "seller" || contactRole.BuyerUserID != "contact-peer" || contactRole.SellerUserID != "seller-self" || contactRole.RoleSource != "local_item" {
		t.Fatalf("contact role=%+v err=%v", contactRole, contactRoleErr)
	}
}

// conversationRoleBody 构造只含一个会话的联系人页；sellerID 为空时省略卖家标识字段。
func conversationRoleBody(itemID, sellerID string) map[string]any {
	// extension 是平台会话扩展字段。
	extension := map[string]any{"itemId": itemID}
	if sellerID != "" {
		extension["itemSellerId"] = sellerID
	}
	return map[string]any{"userConvs": []any{map[string]any{"singleChatUserConversation": map[string]any{
		"visible": float64(1), "modifyTime": float64(2000),
		"singleChatConversation": map[string]any{"cid": "chat@goofish", "pairFirst": "self@goofish", "pairSecond": "peer@goofish", "extension": extension},
		"lastMessage":            map[string]any{"message": map[string]any{"createAt": float64(2000), "content": map[string]any{"custom": map[string]any{"summary": "消息"}}}},
	}}}}
}

// TestConversationPageUsesItemSellerForRole 验证联系人页按会话自带的卖家标识区分买卖身份，并保留已有结论。
func TestConversationPageUsesItemSellerForRole(t *testing.T) {
	// store、cleanup 提供隔离 SQLite 数据库及关闭责任。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// ctx 控制本测试的纯本地仓储操作。
	ctx := context.Background()
	// itemErr 保存本地商品夹具写入结果。
	if itemErr := store.Items.Upsert(ctx, &db.ItemInfoRow{CookieID: "account-1", ItemID: "owned", ItemTitle: "本地商品"}); itemErr != nil {
		t.Fatal(itemErr)
	}
	// service 是使用生产仓储的聊天服务。
	service := New(store)
	// step 按顺序作用于同一会话，后一步依赖前一步留下的结论。
	for _, step := range []struct {
		// name、itemID、sellerID 是步骤说明与本页会话字段。
		name, itemID, sellerID string
		// role、buyer、seller、source 是期望保存的身份结论。
		role, buyer, seller, source string
	}{
		{"字段缺失保持未知", "i1", "", "unknown", "", "", ""},
		{"卖家是对方则我方是买家", "i1", "peer@goofish", "buyer", "self", "peer", "platform_session"},
		{"重复刷新缺字段保留结论", "i1", "", "buyer", "self", "peer", "platform_session"},
		{"换商品后旧结论失效", "i2", "", "unknown", "", "", ""},
		{"卖家是本账号", "i2", "self", "seller", "peer", "self", "platform_session"},
		{"卖家是第三方不改结论", "i2", "other", "seller", "peer", "self", "platform_session"},
		{"零值卖家不作判断", "i3", "0", "unknown", "", "", ""},
		{"本地商品优先于报文", "owned", "peer", "seller", "peer", "self", "local_item"},
	} {
		// recordErr 保存联系人页写入错误。
		if _, recordErr := service.RecordConversationPage(ctx, "account-1", "self", conversationRoleBody(step.itemID, step.sellerID)); recordErr != nil {
			t.Fatalf("%s: %v", step.name, recordErr)
		}
		// got、roleErr 是会话当前保存的身份结论。
		got, roleErr := store.Chats.SessionRole(ctx, "account-1", "chat", step.itemID)
		if roleErr != nil || got.AccountRole != step.role || got.BuyerUserID != step.buyer || got.SellerUserID != step.seller || got.RoleSource != step.source {
			t.Fatalf("%s: 身份=%+v 错误=%v", step.name, got, roleErr)
		}
	}
}

// TestRecordIncomingUsesItemSellerForRole 验证实时消息带卖家标识时直接判定身份，不带时保留已有结论。
func TestRecordIncomingUsesItemSellerForRole(t *testing.T) {
	// store、cleanup 提供隔离 SQLite 数据库及关闭责任。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// ctx 控制本测试的纯本地仓储操作。
	ctx := context.Background()
	// service 是使用生产仓储的聊天服务。
	service := New(store)
	// index、raw 依次是带卖家标识和不带卖家标识的消息报文。
	for index, raw := range []map[string]any{{"itemSellerId": "peer"}, {}} {
		// recordErr 保存消息落库错误。
		if _, _, recordErr := service.RecordIncoming(ctx, Incoming{AccountID: "account-1", AccountUserID: "self", ChatID: "live", BuyerID: "peer",
			ItemID: "i1", MessageID: string(rune('a' + index)), Text: "你好", Raw: raw}); recordErr != nil {
			t.Fatal(recordErr)
		}
		// got、roleErr 是会话当前保存的身份结论。
		got, roleErr := store.Chats.SessionRole(ctx, "account-1", "live", "i1")
		if roleErr != nil || got.AccountRole != "buyer" || got.BuyerUserID != "self" || got.SellerUserID != "peer" {
			t.Fatalf("第 %d 条消息后身份=%+v 错误=%v", index+1, got, roleErr)
		}
	}
}
