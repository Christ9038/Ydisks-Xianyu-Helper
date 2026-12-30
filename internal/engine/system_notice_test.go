package engine

import (
	"context"
	"errors"
	"testing"
)

// noticeCapturingHandler 记录分发器交来的平台通知；err 是预设写入结果。
type noticeCapturingHandler struct {
	recordingHandler
	// notices 是按顺序收到的平台通知；仅由同步分发调用写入。
	notices []ChatMessage
	// err 是 HandleSystemNotice 返回的预设错误。
	err error
}

// HandleSystemNotice 记录通知并返回预设错误。
func (h *noticeCapturingHandler) HandleSystemNotice(_ context.Context, message ChatMessage) error {
	h.notices = append(h.notices, message)
	return h.err
}

// noticeFrame 构造带平台消息 ID 的系统通知；overrides 覆盖或删除（值为 nil）展示扩展字段。
func noticeFrame(overrides map[string]any) map[string]any {
	// extension 是消息展示扩展。
	extension := map[string]any{"reminderContent": "[退款成功]", "senderUserId": "222", "reminderTitle": "买家", "extJson": `{"contentType":"14"}`,
		"reminderUrl": "fleamarket://message_chat?itemId=1063177864132&peerUserId=222"}
	// key、value 是当前覆盖的字段名与值。
	for key, value := range overrides {
		extension[key] = value
	}
	return map[string]any{"1": map[string]any{"2": "631@goofish", "3": "123.PNM", "10": extension}}
}

// TestExtractSystemNotice 验证只提取带平台消息 ID 的单聊通知。
func TestExtractSystemNotice(t *testing.T) {
	// notice 是标准通知的提取结果。
	notice := extractSystemNotice(noticeFrame(nil), "cid", "unb=111")
	if notice == nil || notice.ChatID != "631" || notice.MessageID != "123.PNM" || notice.SenderUserID != "222" || notice.Text != "[退款成功]" || notice.ItemID != "1063177864132" {
		t.Fatalf("平台通知提取错误: %+v", notice)
	}
	// name、overrides 是应跳过的场景与字段覆盖。
	for name, overrides := range map[string]map[string]any{
		"普通聊天": {"extJson": `{"contentType":"1"}`},
		"占位提醒": {"reminderContent": "发来一条新消息"},
		"空文案":  {"reminderContent": " "},
		"非单聊":  {"sessionType": "3"},
		"闲小蜜":  {"senderUserId": "1400@goofish"},
	} {
		// got 是不应产生的通知。
		if got := extractSystemNotice(noticeFrame(overrides), "cid", "unb=111"); got != nil {
			t.Fatalf("%s 不应写入: %+v", name, got)
		}
	}
	// withoutID 是缺少平台消息 ID 的通知。
	withoutID := noticeFrame(nil)
	delete(withoutID["1"].(map[string]any), "3")
	if extractSystemNotice(withoutID, "cid", "") != nil || extractSystemNotice(map[string]any{"1": "simple"}, "cid", "") != nil {
		t.Fatal("缺少平台消息 ID 或正文的帧不应写入")
	}
}

// TestHandleMessageRecordsSystemNotice 验证平台通知交给展示端口而不进入回复链，写入失败也不影响后续消息。
func TestHandleMessageRecordsSystemNotice(t *testing.T) {
	// acc、cleanup 是测试账号运行时及其清理函数。
	acc, _, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()
	// handler 首次写入即返回错误。
	handler := &noticeCapturingHandler{err: errors.New("写入失败")}
	acc.handler = handler
	acc.handleMessage(noticeFrame(nil))
	acc.handleMessage(noticeFrame(nil))
	if len(handler.notices) != 2 || handler.notices[0].ObservedAt <= 0 {
		t.Fatalf("平台通知应同步交给展示端口: %+v", handler.notices)
	}
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if len(handler.chats) != 0 {
		t.Fatalf("平台通知不得进入回复链: %d", len(handler.chats))
	}
}

// TestSystemMessagePeer 验证对端只取自深链，并排除本账号与平台系统用户。
func TestSystemMessagePeer(t *testing.T) {
	// card 是把展示字段放在字段 4 的新版卡片帧。
	card := map[string]any{"1": "123.PNM", "4": map[string]any{"reminderUrl": "fleamarket://message_chat?peerUserId=222"}}
	if SystemMessagePeer(noticeFrame(nil), "111") != "222" || SystemMessagePeer(card, "111") != "222" {
		t.Fatal("应从深链读取会话对端")
	}
	if SystemMessagePeer(noticeFrame(nil), "222") != "" || SystemMessagePeer(map[string]any{}, "111") != "" {
		t.Fatal("对端为本账号或深链缺失时应留空")
	}
	// peer 是不能写入会话的平台系统用户。
	for _, peer := range []string{"0", "1400"} {
		// got 是系统用户深链的解析结果。
		if got := SystemMessagePeer(noticeFrame(map[string]any{"reminderUrl": "fleamarket://message_chat?peerUserId=" + peer}), "111"); got != "" {
			t.Fatalf("系统用户不得成为会话对端: %q", got)
		}
	}
}
