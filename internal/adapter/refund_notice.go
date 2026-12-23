package adapter

import (
	"context"
	"strings"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/chat"
	"xianyu-go/internal/logsafe"
	"xianyu-go/internal/xianyu/protocol"
)

// recordRefundNotice 把买家退款申请卡片实时写入聊天记录并推送给已打开的聊天页，让退款提示与订单卡片立即刷新。
// 平台交易卡片原本只靠历史同步入库；这里沿用卡片的平台消息 ID 作为消息键，与历史同步写入的是同一条记录，不会重复。
// 没有可用消息 ID 时跳过，交给历史同步补齐，避免生成与历史记录不同的消息键而出现两条。系统卡片不计未读、不触发通知和自动回复。
func (a *Adapter) recordRefundNotice(ctx context.Context, task automation.Task) {
	if a == nil || a.chat == nil || strings.TrimSpace(task.ChatID) == "" {
		return
	}
	// messageID 是退款卡片的平台消息 ID。
	messageID := refundEventKey(task.Raw)
	if messageID == "" {
		return
	}
	// notice 是平台消息展示字段；缺失时回退到任务文本和订单买家。
	notice := refundNoticeFields(task.Raw)
	// text 是写入聊天记录的退款提示文案。
	text := firstNonEmptyString(notice["reminderContent"], task.Text)
	if text == "" {
		return
	}
	// stored、inserted、err 是落库结果；失败只记日志，不影响退款回调。
	stored, inserted, err := a.chat.RecordIncoming(ctx, chat.Incoming{
		AccountID: task.AccountID, AccountUserID: protocol.TransCookies(task.CookieStr)["unb"], ChatID: task.ChatID,
		BuyerID:   firstNonEmptyString(task.BuyerID, notice["senderUserId"]),
		BuyerName: firstNonEmptyString(notice["senderNick"], notice["reminderTitle"], task.BuyerNickname),
		Text:      text, MessageID: messageID, ItemID: task.ItemID, ObservedAt: time.Now().UTC().UnixMilli(), Raw: task.Raw,
	})
	if err != nil {
		a.logger.WarnContext(ctx, "退款申请消息写入聊天记录失败", "account", task.AccountID, "chat_id", task.ChatID, "err", logsafe.Error(err))
		return
	}
	if stored != nil {
		a.logger.DebugContext(ctx, "退款申请消息已写入聊天记录", "account", task.AccountID, "chat_id", task.ChatID, "message_type", stored.MessageType, "inserted", inserted)
	}
}

// refundNoticeFields 读取常规帧 1.10 中的展示字段；新版卡片帧没有这些字段时返回空映射。
func refundNoticeFields(raw map[string]any) map[string]string {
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
