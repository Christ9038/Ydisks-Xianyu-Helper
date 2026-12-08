// conversation_unread.go 计算联系人会话的未读数，排除平台系统卡片。

package chat

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// conversationUnreadCount 以平台红点为上限，并用本地真实用户消息已读状态排除系统卡片。
func (s *Service) conversationUnreadCount(ctx context.Context, accountID, chatID, peerID string, conv, last map[string]any, summary string) int {
	// official 保存平台会话红点；负数响应按零处理。
	official := int(int64Value(conv["redPoint"]))
	if official < 0 {
		official = 0
	}
	if official == 0 {
		return 0
	}

	// local、err 保存本地真实用户未读数及查询错误；查询失败时回退平台红点。
	if local, err := s.repository.CountUnreadUserMessages(ctx, accountID, chatID); err == nil && local > 0 {
		// A stale local event must not make the badge exceed the official
		// conversation signal. In normal operation these values are equal.
		if local > official {
			return official
		}
		return local
	}

	if !historyMessageIsSystem(last, summary) {
		// No message-level row exists yet (for example immediately after a
		// fresh login), so retain the official count as a safe fallback.
		return official
	}

	// 闲小蜜会话只包含平台消息，永远不能制造用户红点。
	if strings.TrimSuffix(strings.TrimSpace(peerID), "@goofish") == "1400" {
		return 0
	}

	// The official last-message envelope exposes unreadCount/readStatus for
	// that item. Subtract that system portion from redPoint; when older server
	// responses omit the fields, conservatively remove one system item.
	// systemUnread 保存最后一条系统消息在官方会话红点中的未读份额。
	systemUnread := int(int64Value(last["unreadCount"]))
	// readStatus 保存最后一条系统消息的协议已读状态，缺少未读数时用于保守扣除。
	readStatus := int64Value(last["readStatus"])
	if systemUnread <= 0 && readStatus != 2 {
		systemUnread = 1
	}
	if systemUnread > official {
		systemUnread = official
	}
	return official - systemUnread
}

// historyMessageIsSystem 判断平台会话摘要是否代表系统消息，避免系统卡片制造用户未读。
func historyMessageIsSystem(last map[string]any, summary string) bool {
	// extension 保存会话末条消息的扩展字段，包含协议发送者身份。
	extension := mapValue(last["extension"])
	// senderID 保存协议发送者标识，供系统账号和系统卡片分类使用。
	senderID := cleanNilString(extension["senderUserId"])
	// content 保存解码后的系统卡片内容；解码失败时保留空对象供后续摘要规则判断。
	content := map[string]any{}
	// contentMap、ok 保存消息内容对象及其类型断言结果，非对象响应无需继续读取卡片字段。
	if contentMap, ok := last["content"].(map[string]any); ok {
		// custom、ok 保存自定义消息容器及其类型断言结果，卡片编码仅存在于该容器。
		if custom, ok := contentMap["custom"].(map[string]any); ok {
			// encoded 保存 Base64 卡片载荷，空载荷代表没有可解码的系统协议内容。
			if encoded := cleanNilString(custom["data"]); encoded != "" {
				// raw、err 保存解码后的卡片 JSON 与解码错误；错误时退回摘要分类，且不传播载荷。
				if raw, err := base64.StdEncoding.DecodeString(encoded); err == nil {
					_ = json.Unmarshal(raw, &content)
				}
			}
		}
	}
	return isOfficialSystemMessage(content, senderID, summary)
}
