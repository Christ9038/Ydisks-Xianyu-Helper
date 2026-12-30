package adapter

import (
	"context"
	"strings"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/chat"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/logsafe"
	"xianyu-go/internal/xianyu/protocol"
)

// recordSystemCard 把触发自动化的平台卡片（下单、付款、小刀、确认收货、评价、退款申请）实时写入聊天记录并推送给已打开的聊天页。
// 这些卡片不进入聊天回复链，原本只能靠重新打开会话时的历史同步补齐。
// 没有可用消息 ID 时跳过，避免生成与历史记录不同的消息键而出现两条；写入失败只记日志，不影响后续自动化。
func (a *Adapter) recordSystemCard(ctx context.Context, task automation.Task) {
	if a == nil || a.chat == nil {
		return
	}
	// messageID 是卡片的平台消息 ID，与历史同步使用同一消息键。
	messageID := refundEventKey(task.Raw)
	if messageID == "" {
		return
	}
	// notice 是平台消息展示字段；缺失时回退到任务文本和订单买家。
	notice := systemCardFields(task.Raw)
	// err 是写入结果；失败时由历史同步补齐。
	err := a.recordSystemMessage(ctx, chat.Incoming{
		AccountID: task.AccountID, AccountUserID: protocol.TransCookies(task.CookieStr)["unb"], ChatID: task.ChatID,
		BuyerID:   firstNonEmptyString(task.BuyerID, notice["senderUserId"]),
		BuyerName: firstNonEmptyString(notice["senderNick"], notice["reminderTitle"], task.BuyerNickname),
		Text:      firstNonEmptyString(notice["reminderContent"], task.Text), MessageID: messageID, ItemID: task.ItemID, Raw: task.Raw,
	})
	if err != nil {
		a.logger.WarnContext(ctx, "平台卡片写入聊天记录失败", "account", task.AccountID, "chat_id", task.ChatID, "trigger", task.TriggerType, "err", logsafe.Error(err))
	}
}

// HandleSystemNotice 保存不触发自动化的平台通知（例如“退款成功”），使其无需刷新即可出现在聊天页。
func (a *Adapter) HandleSystemNotice(ctx context.Context, message engine.ChatMessage) error {
	if a == nil || a.chat == nil {
		return nil
	}
	return a.recordSystemMessage(ctx, chat.Incoming{
		AccountID: message.AccountID, AccountUserID: protocol.TransCookies(message.CookieStr)["unb"], ChatID: message.ChatID,
		BuyerID: message.SenderUserID, BuyerName: message.SenderName, Text: message.Text, MessageID: message.MessageID,
		ItemID: message.ItemID, ObservedAt: message.ObservedAt, Raw: message.Raw,
	})
}

// recordSystemMessage 以系统消息写入 incoming；系统消息不计未读，也不触发新消息通知和自动回复。
func (a *Adapter) recordSystemMessage(ctx context.Context, incoming chat.Incoming) error {
	if strings.TrimSpace(incoming.ChatID) == "" || strings.TrimSpace(incoming.Text) == "" {
		return nil
	}
	// 本账号触发的卡片会把自己写在发送者字段；对端留空以保留会话原有买家。
	if incoming.AccountUserID != "" && strings.TrimSuffix(strings.TrimSpace(incoming.BuyerID), "@goofish") == incoming.AccountUserID {
		incoming.BuyerID = ""
	}
	if incoming.ObservedAt <= 0 {
		incoming.ObservedAt = time.Now().UTC().UnixMilli()
	}
	incoming.System = true
	// err 是落库错误；重复推送的卡片按消息 ID 幂等，不会再次推送给页面。
	_, _, err := a.chat.RecordIncoming(ctx, incoming)
	return err
}

// systemCardFields 读取常规帧 1.10 中的展示字段；新版卡片帧没有这些字段时返回空映射。
func systemCardFields(raw map[string]any) map[string]string {
	// fields 是去除空白后的字段文本。
	fields := map[string]string{}
	// envelope 是常规帧的平台消息主体。
	envelope, _ := raw["1"].(map[string]any)
	// display 是消息展示扩展。
	display, _ := envelope["10"].(map[string]any)
	// key 是当前读取的字段名。
	for _, key := range []string{"reminderContent", "senderUserId", "senderNick", "reminderTitle"} {
		// value 是字段的文本值。
		if value, ok := display[key].(string); ok {
			fields[key] = strings.TrimSpace(value)
		}
	}
	return fields
}
