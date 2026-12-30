package engine

import (
	"strings"

	"xianyu-go/internal/xianyu/protocol"
)

// extractSystemNotice 提取需要在聊天页实时显示、但不触发自动化的平台卡片和通知；accountID、cookieStr 用于归属和自身身份判断。
// 只接受带平台消息 ID 的单聊通知：该 ID 与历史同步使用同一消息键，之后刷新不会重复。
// 闲小蜜、非单聊通知和没有实际内容的占位提醒返回 nil，仍由历史同步补齐。
func extractSystemNotice(decrypted map[string]any, accountID, cookieStr string) *ChatMessage {
	// m1 是常规帧的平台消息主体；其他帧结构没有可展示的通知正文。
	m1, _ := decrypted["1"].(map[string]any)
	// m10 是消息展示扩展。
	m10, _ := m1["10"].(map[string]any)
	// text 是通知摘要。
	text, _ := m10["reminderContent"].(string)
	text = strings.TrimSpace(text)
	if text == "" || text == "发来一条新消息" || !isNonUserChatNotice(m1, m10, text) {
		return nil
	}
	// sessionType 非空且不为 1 时不是买卖双方的单聊。
	if sessionType := strings.TrimSpace(toString(m10["sessionType"])); sessionType != "" && sessionType != "1" {
		return nil
	}
	// senderUserID 是通知关联的平台用户；1400 是闲小蜜。
	senderUserID := extractChatSenderUserIDFromMaps(m1, m10)
	if strings.TrimSuffix(strings.TrimSpace(senderUserID), "@goofish") == "1400" {
		return nil
	}
	// chatID 是去掉协议后缀的会话标识。
	chatID, _, _ := strings.Cut(strings.TrimSpace(toString(m1["2"])), "@")
	// messageID 只取平台消息 ID，不使用推送关联 ID，否则历史同步会再写入一条。
	messageID := strings.TrimSpace(toString(m1["3"]))
	if chatID == "" || messageID == "" || messageID == "<nil>" {
		return nil
	}
	if isSelfUserID(senderUserID, protocol.TransCookies(cookieStr)["unb"]) {
		senderUserID = ""
	}
	// senderName、reminderURL 是通知标题和用于提取商品标识的深链。
	senderName, _ := m10["reminderTitle"].(string)
	// reminderURL 是通知深链。
	reminderURL, _ := m10["reminderUrl"].(string)
	return &ChatMessage{AccountID: accountID, CookieStr: cookieStr, ChatID: chatID, SenderUserID: senderUserID, SenderName: senderName,
		Text: text, MessageID: messageID, ItemID: extractItemID(reminderURL), Raw: decrypted}
}
