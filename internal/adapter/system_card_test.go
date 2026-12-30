package adapter

import (
	"context"
	"testing"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/chat"
	"xianyu-go/internal/engine"
)

// systemCardRaw 构造带平台消息 ID 的卡片原始消息；messageID 是消息 ID，sender 是发送者标识，peer 是深链中的会话对端，text 是卡片文案。
func systemCardRaw(messageID, sender, peer, text string) map[string]any {
	return map[string]any{"1": map[string]any{"3": messageID, "10": map[string]any{
		"reminderContent": text, "senderUserId": sender, "senderNick": "买家昵称", "title": "卡片标题", "extJson": `{"contentType":"6"}`,
		"reminderUrl": "fleamarket://message_chat?peerUserId=" + peer,
	}, "5": float64(1786945729928)}}
}

// nextChatEvent 读取下一条实时事件；events 是订阅通道，超时即判定页面收不到推送。
func nextChatEvent(t *testing.T, events <-chan chat.Event) chat.Event {
	t.Helper()
	select {
	// event 是收到的实时事件。
	case event := <-events:
		return event
	case <-time.After(3 * time.Second):
		t.Fatal("等待聊天实时事件超时")
		return chat.Event{}
	}
}

// TestHandleSystemEventPushesEveryCardLive 验证所有自动化卡片都实时入库并推送、不计未读，随后通知页面重读订单，重复推送不会多出一条。
func TestHandleSystemEventPushesEveryCardLive(t *testing.T) {
	// trigger 是当前验证的卡片触发类型。
	for _, trigger := range []string{automation.TriggerOrderCreated, automation.TriggerOrderPaid, automation.TriggerBargainPending,
		automation.TriggerOrderCompleted, automation.TriggerBuyerReviewed, automation.TriggerRefundRequested} {
		t.Run(trigger, func(t *testing.T) {
			// ctx 是本用例的上下文。
			ctx := context.Background()
			// store、cleanup 是带账号 cid 的测试库及其清理函数。
			store, cleanup, _ := refundFixture(t, "")
			defer cleanup()
			// service 是真实聊天服务。
			service := chat.New(store)
			// adapter 装配真实自动化中心；没有匹配规则，因此不会执行外部动作。
			adapter := New(store, nil, nil)
			adapter.SetChatService(service)
			adapter.automation = automation.New(store, nil, nil)
			// ownerID、ownerErr 是账号归属用户及读取错误。
			ownerID, ownerErr := store.Cookies.GetOwnerID(ctx, "cid")
			if ownerErr != nil {
				t.Fatal(ownerErr)
			}
			// events、cancel、subErr 是实时订阅、取消函数及订阅错误。
			events, cancel, subErr := service.Subscribe(ctx, ownerID)
			if subErr != nil {
				t.Fatal(subErr)
			}
			defer cancel()
			// task 是 contentType 不属于系统类型的卡片事件，用于证明分类由引擎结论决定。
			task := automation.Task{Source: "ws", AccountID: "cid", TriggerType: trigger, OrderID: "order-live", ChatID: "chat-live", BuyerID: "buyer-1", Raw: systemCardRaw("pnm-live", "buyer-1", "buyer-1", "[平台卡片]")}
			// 自动化自身的结果不是本用例关注点，出错时也必须推送。
			_ = adapter.HandleSystemEvent(ctx, task)
			// created 是卡片消息事件。
			created := nextChatEvent(t, events)
			if created.Type != "message.created" || created.Message == nil || created.Message.MessageType != "system" || created.Message.Content != "[平台卡片]" || created.Message.SentAt != 1786945729928 {
				t.Fatalf("卡片应先以系统消息和平台创建时间推送: %+v", created)
			}
			if created.Session == nil || created.Session.UnreadCount != 0 || created.Session.ItemTitle != "" {
				t.Fatalf("卡片不应计未读或把卡片标题写成商品标题: %+v", created.Session)
			}
			// changed 是订单变化事件。
			changed := nextChatEvent(t, events)
			if changed.Type != "session.orders" || changed.Session == nil || changed.Session.CookieID != "cid" || changed.Session.ChatID != "chat-live" {
				t.Fatalf("处理结束后应通知重读订单: %+v", changed)
			}
			_ = adapter.HandleSystemEvent(ctx, task)
			// repeated 是重复推送产生的下一个事件；不得再次出现卡片消息。
			if repeated := nextChatEvent(t, events); repeated.Type != "session.orders" {
				t.Fatalf("重复卡片不应再次推送消息: %+v", repeated)
			}
		})
	}
}

// TestRecordSystemCardBoundaries 验证无消息 ID 时跳过、本账号触发的卡片不改写会话买家、写入失败与未装配聊天服务都不影响调用方。
func TestRecordSystemCardBoundaries(t *testing.T) {
	// ctx 是本用例的上下文。
	ctx := context.Background()
	// store、cleanup 是测试库及其清理函数。
	store, cleanup, _ := refundFixture(t, "")
	defer cleanup()
	// adapter 只装配聊天服务。
	adapter := New(store, nil, nil)
	// base 是由买家触发的首张卡片。
	base := automation.Task{Source: "ws", AccountID: "cid", CookieStr: "unb=self-1", TriggerType: automation.TriggerOrderPaid, OrderID: "order-b", ChatID: "chat-b", BuyerID: "buyer-1", Raw: systemCardRaw("pnm-b1", "buyer-1", "buyer-1", "[我已付款]")}
	adapter.recordSystemCard(ctx, base)
	// err 是未装配聊天服务时的通知写入结果。
	if err := adapter.HandleSystemNotice(ctx, engine.ChatMessage{AccountID: "cid"}); err != nil {
		t.Fatalf("未装配聊天服务应直接返回: %v", err)
	}
	adapter.SetChatService(chat.New(store))
	adapter.recordSystemCard(ctx, base)
	// self 是发送者为本账号的卡片。
	self := base
	self.BuyerID = "self-1@goofish"
	self.Raw = systemCardRaw("pnm-b2", "self-1", "self-1", "[我已发货]")
	adapter.recordSystemCard(ctx, self)
	// platform 是由平台系统用户发送、深链没有对端的通知。
	platform := engine.ChatMessage{AccountID: "cid", ChatID: "chat-b", SenderUserID: "100", MessageID: "pnm-platform", Text: "[平台提醒]", Raw: systemCardRaw("pnm-platform", "100", "", "[平台提醒]")}
	// err 是平台系统通知的写入结果。
	if err := adapter.HandleSystemNotice(ctx, platform); err != nil {
		t.Fatal(err)
	}
	// buyerID 是会话中保存的对端标识。
	var buyerID string
	// err 是会话读取错误。
	if err := store.DB.QueryRowContext(ctx, `SELECT buyer_id FROM chat_sessions WHERE cookie_id='cid' AND chat_id='chat-b'`).Scan(&buyerID); err != nil || buyerID != "buyer-1" {
		t.Fatalf("本账号或平台系统用户触发的卡片不得改写会话买家: %q err=%v", buyerID, err)
	}
	// missing 是没有平台消息 ID 的简化帧。
	missing := base
	missing.Raw = map[string]any{"1": "simple"}
	adapter.recordSystemCard(ctx, missing)
	// blank 是没有文案的通知。
	blank := engine.ChatMessage{AccountID: "cid", ChatID: "chat-b", MessageID: "pnm-blank", Text: " "}
	// err 是空文案通知的写入结果。
	if err := adapter.HandleSystemNotice(ctx, blank); err != nil {
		t.Fatal(err)
	}
	// notice 是不触发自动化的平台通知。
	notice := engine.ChatMessage{AccountID: "cid", ChatID: "chat-b", SenderUserID: "buyer-1", MessageID: "pnm-notice", Text: "[退款成功]"}
	// err 是通知写入结果。
	if err := adapter.HandleSystemNotice(ctx, notice); err != nil {
		t.Fatal(err)
	}
	// total、system 是会话消息总数与系统消息数。
	var total, system int
	// err 是消息统计错误。
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*),SUM(CASE WHEN message_type='system' THEN 1 ELSE 0 END) FROM chat_messages WHERE chat_id='chat-b'`).Scan(&total, &system); err != nil || total != 4 || system != 4 {
		t.Fatalf("应只有两张卡片与两条通知且均为系统消息: total=%d system=%d err=%v", total, system, err)
	}
	// canceled、cancel 是已取消的上下文，用于制造写入失败。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	// failed 是写入会失败的新卡片；函数只记日志并正常返回。
	failed := base
	failed.Raw = systemCardRaw("pnm-failed", "buyer-1", "buyer-1", "[我已付款]")
	adapter.recordSystemCard(canceled, failed)
	notice.MessageID = "pnm-failed-notice"
	if adapter.HandleSystemNotice(canceled, notice) == nil {
		t.Fatal("通知写入失败应返回给引擎记录")
	}
}

// TestSystemCardDoesNotReviveDeletedConversation 验证补推的旧卡片不会让已删除会话重新出现，删除后的新卡片仍会显示。
func TestSystemCardDoesNotReviveDeletedConversation(t *testing.T) {
	// ctx 是本用例的上下文。
	ctx := context.Background()
	// store、cleanup 是测试库及其清理函数。
	store, cleanup, _ := refundFixture(t, "")
	defer cleanup()
	// adapter 只装配聊天服务。
	adapter := New(store, nil, nil)
	adapter.SetChatService(chat.New(store))
	// card 是平台时间固定的付款卡片。
	card := automation.Task{AccountID: "cid", TriggerType: automation.TriggerOrderPaid, ChatID: "chat-del", BuyerID: "buyer-1", Raw: systemCardRaw("pnm-del", "buyer-1", "buyer-1", "[我已付款]")}
	adapter.recordSystemCard(ctx, card)
	// ownerID、ownerErr 是账号归属用户及读取错误。
	ownerID, ownerErr := store.Cookies.GetOwnerID(ctx, "cid")
	if ownerErr != nil {
		t.Fatal(ownerErr)
	}
	// cleared、err 是删除会话的结果与错误。
	if cleared, err := store.Chats.HideAndClearSession(ctx, ownerID, "cid", "chat-del", 0); err != nil || !cleared {
		t.Fatalf("删除会话失败: %v %v", cleared, err)
	}
	// state 读取会话隐藏时间与消息数。
	state := func() (hiddenAt int64, count int) {
		t.Helper()
		// err 是状态查询错误。
		if err := store.DB.QueryRowContext(ctx, `SELECT user_hidden_at,(SELECT COUNT(*) FROM chat_messages WHERE chat_id='chat-del') FROM chat_sessions WHERE chat_id='chat-del'`).Scan(&hiddenAt, &count); err != nil {
			t.Fatal(err)
		}
		return hiddenAt, count
	}
	adapter.recordSystemCard(ctx, card)
	// hiddenAt、count 是补推旧卡片后的会话状态。
	if hiddenAt, count := state(); hiddenAt == 0 || count != 0 {
		t.Fatalf("旧卡片不得恢复已删除会话: hidden=%d count=%d", hiddenAt, count)
	}
	// untimed 是没有平台时间、且在删除之前已到达引擎的卡片。
	untimed := card
	untimed.Raw = systemCardRaw("pnm-untimed", "buyer-1", "buyer-1", "[我已付款]")
	delete(untimed.Raw["1"].(map[string]any), "5")
	untimed.ObservedAt = 1
	adapter.recordSystemCard(ctx, untimed)
	// hiddenAt、count 是删除前到达的卡片处理后的状态。
	if hiddenAt, count := state(); hiddenAt == 0 || count != 0 {
		t.Fatalf("删除前到达的卡片不得恢复会话: hidden=%d count=%d", hiddenAt, count)
	}
	// fresh 是删除之后产生的新卡片。
	fresh := card
	fresh.Raw = systemCardRaw("pnm-fresh", "buyer-1", "buyer-1", "[我完成了评价]")
	fresh.Raw["1"].(map[string]any)["5"] = float64(1786945729929)
	adapter.recordSystemCard(ctx, fresh)
	// hiddenAt、count 是新卡片写入后的状态。
	if hiddenAt, count := state(); hiddenAt != 0 || count != 1 {
		t.Fatalf("新卡片应恢复会话: hidden=%d count=%d", hiddenAt, count)
	}
}

// TestSystemCardPeerAndEvidence 验证没有对端时不新建会话，以及没有平台卡片证据的买家文字不会写成系统消息。
func TestSystemCardPeerAndEvidence(t *testing.T) {
	// ctx 是本用例的上下文。
	ctx := context.Background()
	// store、cleanup 是测试库及其清理函数。
	store, cleanup, _ := refundFixture(t, "")
	defer cleanup()
	// adapter 只装配聊天服务。
	adapter := New(store, nil, nil)
	adapter.SetChatService(chat.New(store))
	// text 是缺少方向字段、contentType 为普通文本的买家手写消息。
	text := systemCardRaw("pnm-text", "buyer-1", "buyer-1", "我已拍下，麻烦发货")
	text["1"].(map[string]any)["10"].(map[string]any)["extJson"] = `{"contentType":"1"}`
	adapter.recordSystemCard(ctx, automation.Task{AccountID: "cid", TriggerType: automation.TriggerOrderCreated, ChatID: "chat-text", BuyerID: "buyer-1", Raw: text})
	// buyer 是没有深链对端时事件给出的不可信买家。
	for _, buyer := range []string{"", "0", "1400", "self-1@goofish"} {
		adapter.recordSystemCard(ctx, automation.Task{AccountID: "cid", CookieStr: "unb=self-1", TriggerType: automation.TriggerOrderPaid, ChatID: "chat-none", BuyerID: buyer, Raw: systemCardRaw("pnm-none", "100", "", "[我已付款]")})
	}
	// count 是不应出现的会话数。
	var count int
	// err 是会话统计错误。
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_sessions WHERE chat_id IN ('chat-text','chat-none')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("不应写入无对端或无平台证据的消息: count=%d err=%v", count, err)
	}
	adapter.recordSystemCard(ctx, automation.Task{AccountID: "cid", CookieStr: "unb=self-1", TriggerType: automation.TriggerOrderPaid, ChatID: "chat-event", BuyerID: "buyer-9", Raw: systemCardRaw("pnm-event", "buyer-9", "", "[我已付款]")})
	// session、err 是使用事件买家新建的会话及读取错误。
	if session, err := store.Chats.AccountSessionIdentity(ctx, "cid", "chat-event"); err != nil || session.BuyerID != "buyer-9" {
		t.Fatalf("应使用事件买家建立会话: %+v err=%v", session, err)
	}
}
