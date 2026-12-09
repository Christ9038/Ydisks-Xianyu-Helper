package automation

import (
	"strings"
	"unicode"
)

// reviewNoticeKeyShapeMaxSegments 限制诊断摘要保留的业务键段数，避免异常长键撑大日志。
const reviewNoticeKeyShapeMaxSegments = 8

// UnrecognizedReviewNotice 是“看起来像买家评价、但缺少 BUYER_RATE_SELLER 业务键”的系统卡片诊断摘要。
// 字段只含会话号、订单号、内容类型和去掉标识后的业务键形状，不含卡片正文、买家昵称或凭证。
type UnrecognizedReviewNotice struct {
	// ChatID 是卡片所属会话，缺失时为空。
	ChatID string
	// OrderID 是从卡片中解析到的订单号，缺失时为空。
	OrderID string
	// ContentType 是平台卡片内容类型；已知买家评价卡片为 26。
	ContentType string
	// Reason 说明未触发的原因：missing_review_key 表示缺少评价业务键；not_system_message 表示带评价业务键但被标为普通聊天方向而被入口门禁丢弃。
	Reason string
	// KeyShape 是 updateKey 去掉会话号、订单号和长数字后的形状，例如 "{chat}:{order}:10:XXX:26"；缺少业务键时为空。
	KeyShape string
}

// DetectUnrecognizedReviewNotice 判断 raw 是否为疑似买家评价卡片但没有被 ExtractTaskFromWS 转为任何自动化事件，供接收层输出诊断日志。
// 已转为自动化事件的卡片、明确买家角色的副本和与评价无关的消息返回 false；本函数无副作用，不影响任何自动化判断。
func DetectUnrecognizedReviewNotice(raw map[string]any) (UnrecognizedReviewNotice, bool) {
	if raw == nil || ExtractTaskFromWS("", "", raw) != nil {
		return UnrecognizedReviewNotice{}, false
	}
	// f 是与评价识别相同的协议字段解析结果。
	f := fieldsFromRaw(raw)
	if f.orderRole == "buyer" || f.orderRoleConflict {
		return UnrecognizedReviewNotice{}, false
	}
	// reason 区分“有评价业务键但被入口门禁丢弃”和“像评价但缺少业务键”两类协议差异。
	reason := ""
	switch {
	case isBuyerReviewedEvent(f):
		reason = "not_system_message"
	case looksLikeReviewNotice(f):
		reason = "missing_review_key"
	default:
		return UnrecognizedReviewNotice{}, false
	}
	return UnrecognizedReviewNotice{
		ChatID:      f.chatID,
		OrderID:     f.orderID,
		ContentType: strings.TrimSpace(f.contentType),
		Reason:      reason,
		KeyShape:    reviewNoticeKeyShape(f.updateKey, f.chatID, f.orderID),
	}, true
}

// looksLikeReviewNotice 判断卡片内容类型或系统提醒字段是否指向交易评价；“服务评价邀请”等不含这些固定词的卡片不算。
// 明确的普通聊天消息（方向 2 且无系统标记）只看内容类型和红色提醒，避免买家在聊天正文里提到“评价”时产生误报。
func looksLikeReviewNotice(f rawFields) bool {
	if strings.TrimSpace(f.contentType) == "26" || reviewNoticeText(f.redReminder) {
		return true
	}
	if f.messageDirection == "2" && !isSystemEvent(f) {
		return false
	}
	// display 汇总系统卡片的提醒与标题字段。
	display := strings.Join([]string{f.reminderContent, f.title, f.reminderNotice, f.cardTitle}, "\n")
	return reviewNoticeText(display)
}

// reviewNoticeText 判断 text 是否含交易评价卡片的固定提示词。
func reviewNoticeText(text string) bool {
	return strings.Contains(text, "交易评价") || strings.Contains(text, "完成了评价")
}

// reviewNoticeKeyShape 把 updateKey 中的会话号、订单号和长数字替换为占位符，只保留业务类型段，供日志比对协议差异。
func reviewNoticeKeyShape(updateKey, chatID, orderID string) string {
	// trimmed 是去除空白后的业务键。
	trimmed := strings.TrimSpace(updateKey)
	if trimmed == "" {
		return ""
	}
	// parts 是按冒号切分的业务键段。
	parts := strings.Split(trimmed, ":")
	if len(parts) > reviewNoticeKeyShapeMaxSegments {
		parts = parts[:reviewNoticeKeyShapeMaxSegments]
	}
	// shaped 保存替换后的各段。
	shaped := make([]string, 0, len(parts))
	// part 是当前业务键段。
	for _, part := range parts {
		switch {
		case chatID != "" && part == chatID:
			shaped = append(shaped, "{chat}")
		case orderID != "" && part == orderID:
			shaped = append(shaped, "{order}")
		default:
			shaped = append(shaped, reviewNoticeKeySegment(part))
		}
	}
	return strings.Join(shaped, ":")
}

// reviewNoticeKeySegment 保留短数字和大写业务标识段，其余（长数字或可能含标识的混合文本）替换为占位符。
func reviewNoticeKeySegment(part string) string {
	if part == "" {
		return ""
	}
	// digits、upper 分别表示该段是否全为数字、是否全为大写字母/数字/下划线。
	digits, upper := true, true
	// r 是段内当前字符。
	for _, r := range part {
		if !unicode.IsDigit(r) {
			digits = false
		}
		if !unicode.IsUpper(r) && !unicode.IsDigit(r) && r != '_' {
			upper = false
		}
	}
	if digits {
		if len(part) <= 4 {
			return part
		}
		return "{id}"
	}
	if upper && len(part) <= 40 {
		return part
	}
	return "{text}"
}
