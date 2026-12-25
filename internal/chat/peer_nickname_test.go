package chat

import (
	"context"
	"testing"
)

// nicknamePage 构造只含一个会话的联系人页；最后一条消息的发送者、类型和标题由参数决定。
func nicknamePage(sender, contentType, title string) map[string]any {
	return map[string]any{"userConvs": []any{map[string]any{"singleChatUserConversation": map[string]any{
		"visible": float64(1), "modifyTime": float64(2000),
		"singleChatConversation": map[string]any{"cid": "chat@goofish", "pairFirst": "self@goofish", "pairSecond": "peer@goofish", "extension": map[string]any{}},
		"lastMessage": map[string]any{"message": map[string]any{"createAt": float64(2000),
			"extension": map[string]any{"senderUserId": sender, "reminderTitle": title},
			"content":   map[string]any{"custom": map[string]any{"summary": "消息", "type": contentType}}}},
	}}}}
}

// TestConversationPageStoresPeerNickname 验证联系人页只采用对方普通消息中的昵称，且无效标题不清除已有昵称。
func TestConversationPageStoresPeerNickname(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// ctx 是本地仓储上下文；service 是生产仓储聊天服务。
	ctx, service := context.Background(), New(store)
	// step 按顺序作用于同一会话。
	for _, step := range []struct {
		// name、sender、contentType、title 是步骤说明与消息字段；want 是期望昵称。
		name, sender, contentType, title, want string
	}{
		{"系统卡片", "peer@goofish", "26", "等待你发货", ""},
		{"普通类型但标题是提醒", "peer@goofish", "1", "你有一条新消息", ""},
		{"自己发送", "self@goofish", "1", "我的昵称", ""},
		{"对方普通消息", "peer@goofish", "1", "真实昵称", "真实昵称"},
		{"遮罩昵称不覆盖", "peer@goofish", "1", "真***称", "真实昵称"},
		{"卡片不覆盖", "peer@goofish", "26", "交易消息", "真实昵称"},
		{"改名后更新", "peer@goofish", "1", "新昵称", "新昵称"},
	} {
		// err 保存联系人页写入错误。
		if _, err := service.RecordConversationPage(ctx, "account-1", "self", nicknamePage(step.sender, step.contentType, step.title)); err != nil {
			t.Fatal(err)
		}
		// session、err 是写入后的会话资料。
		if session, err := store.Chats.AccountSessionIdentity(ctx, "account-1", "chat"); err != nil || session.BuyerName != step.want {
			t.Fatalf("%s: name=%q want=%q err=%v", step.name, session.BuyerName, step.want, err)
		}
	}
}

// TestIncomingCardTitleIsNotNickname 验证实时系统卡片标题和无效昵称不写入会话，普通消息昵称正常保存。
func TestIncomingCardTitleIsNotNickname(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// ctx 是本地仓储上下文；service 是生产仓储聊天服务。
	ctx, service := context.Background(), New(store)
	// card 是交易卡片载荷；plain 是普通文字载荷。
	card, plain := map[string]any{"contentType": 26}, map[string]any{"contentType": 1}
	// step 按顺序作用于同一会话。
	for index, step := range []struct {
		// title、want 是消息标题与期望昵称。
		title, want string
		// raw 是消息载荷。
		raw map[string]any
	}{
		{"等待你发货", "", card}, {"某个未登记的卡片标题", "", card}, {"你有一条新消息", "", plain},
		{"真实昵称", "真实昵称", plain}, {"等待你发货", "真实昵称", card}, {"真***称", "真实昵称", plain},
	} {
		// err 保存消息写入错误。
		if _, _, err := service.RecordIncoming(ctx, Incoming{AccountID: "account-1", AccountUserID: "1", ChatID: "live", BuyerID: "peer",
			BuyerName: step.title, Text: "内容", MessageID: string(rune('a' + index)), Raw: step.raw}); err != nil {
			t.Fatal(err)
		}
		// session、err 是写入后的会话资料。
		if session, err := store.Chats.AccountSessionIdentity(ctx, "account-1", "live"); err != nil || session.BuyerName != step.want {
			t.Fatalf("%q: name=%q want=%q err=%v", step.title, session.BuyerName, step.want, err)
		}
	}
}

// TestIncomingAutomationNicknameFallbacks 验证自动化昵称依次取会话、历史消息和同一买家其他会话，遮罩昵称最后，且不跨账号。
func TestIncomingAutomationNicknameFallbacks(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := chatTestStore(t)
	defer cleanup()
	// ctx 是本地仓储上下文。
	ctx := context.Background()
	// seed 写入一个会话。
	seed := func(account, chatID, buyer, name, avatar string) {
		t.Helper()
		// err 保存会话写入错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO chat_sessions (cookie_id,chat_id,buyer_id,buyer_name,buyer_avatar_url,created_at,updated_at) VALUES (?,?,?,?,?,1,1)`, account, chatID, buyer, name, avatar); err != nil {
			t.Fatal(err)
		}
	}
	// want 断言会话的自动化昵称。
	want := func(chatID, expected string) {
		t.Helper()
		// name、err 是自动化昵称及读取错误。
		if name, err := store.Chats.BuyerNicknameForAutomation(ctx, "account-1", chatID); err != nil || name != expected {
			t.Fatalf("%s: name=%q want=%q err=%v", chatID, name, expected, err)
		}
	}
	seed("account-2", "foreign", "buyer", "别的账号", "x.png")
	seed("account-1", "title", "buyer", "等待你发货", "")
	want("title", "")
	want("unknown-chat", "")
	seed("account-1", "masked", "buyer", "买***家", "")
	want("masked", "买***家")
	want("title", "")
	seed("account-1", "sibling", "buyer@goofish", "完整昵称", "a.png")
	want("title", "完整昵称")
	want("masked", "完整昵称")
	// service 写入一条历史消息，历史昵称优先于其他会话。
	service := New(store)
	// err 保存消息写入错误。
	if _, _, err := service.RecordIncoming(ctx, Incoming{AccountID: "account-1", AccountUserID: "1", ChatID: "history", BuyerID: "buyer", BuyerName: "历史昵称", Text: "你好", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}
	// err 保存把会话昵称改为旧版错误标题的结果。
	if _, err := store.DB.ExecContext(ctx, `UPDATE chat_sessions SET buyer_name='交易消息' WHERE chat_id='history'`); err != nil {
		t.Fatal(err)
	}
	want("history", "历史昵称")

	// updated、err 是批量复用结果：标题会话和遮罩会话被补齐，已完整的会话不变。
	updated, err := store.Chats.ReuseSiblingIdentities(ctx, "account-1")
	if err != nil || len(updated) != 3 {
		t.Fatalf("updated=%+v err=%v", updated, err)
	}
	// session 逐个核对补齐结果。
	for _, session := range updated {
		// stored、readErr 是数据库中的结果。
		stored, readErr := store.Chats.AccountSessionIdentity(ctx, "account-1", session.ChatID)
		if readErr != nil || stored.BuyerName != "完整昵称" || stored.BuyerAvatar != "a.png" {
			t.Fatalf("stored=%+v err=%v", stored, readErr)
		}
	}
	// again、err 是重复执行结果，应没有变化。
	if again, err := store.Chats.ReuseSiblingIdentities(ctx, "account-1"); err != nil || len(again) != 0 {
		t.Fatalf("again=%+v err=%v", again, err)
	}
	// err 保存遮罩昵称写入结果，不应覆盖完整昵称。
	if err := store.Chats.UpdateSessionIdentity(ctx, "account-1", "sibling", "", "完***称", ""); err != nil {
		t.Fatal(err)
	}
	want("sibling", "完整昵称")
}
