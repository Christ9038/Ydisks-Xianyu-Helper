package mtop

import (
	"regexp"
	"strings"
)

// refundReturnedText 是订单详情状态说明中表示退款已经到达买家的固定文案，只有出现它时同段金额才是已退金额。
const refundReturnedText = "退款已退回买家"

// refundAmountPattern 匹配状态说明里独立成段的金额，例如“￥35.50”；括号内是去除货币符号后的金额文本。
var refundAmountPattern = regexp.MustCompile(`^[¥￥]\s*([0-9][0-9,]*(?:\.[0-9]+)?)$`)

// isCompletedWithRefundTitle 判断平台状态文案 title 是否表示“交易成功，有退款”；“无退款”“退款中”等文案返回 false。
func isCompletedWithRefundTitle(title string) bool {
	title = strings.TrimSpace(title)
	return strings.HasPrefix(title, "交易成功") && strings.Contains(title, "有退款")
}

// parseOrderDetailRefund 从详情根节点 data 读取“交易成功后有退款”的事实。
// hasRefund 只认根节点的状态码 4 与主标题，避免把商品描述或历史节点的退款文字当成当前状态；
// amount 是不含货币符号的已退金额（元），平台没有给出唯一金额时为空串，由调用方按金额未知处理。
func parseOrderDetailRefund(data map[string]any) (hasRefund bool, amount string) {
	// args 是订单详情根节点的状态参数；类型不符时为空 map，后续读取得到空值。
	args, _ := data["utArgs"].(map[string]any)
	if mtopString(args["orderStatus"]) != "4" || !isCompletedWithRefundTitle(mtopString(args["orderMainTitle"])) {
		return false, ""
	}
	// components 是详情页组件列表，退款金额只出现在 orderStatusVO 组件。
	components, _ := data["components"].([]any)
	// raw 是当前检查的详情组件。
	for _, raw := range components {
		// component 是组件对象；非对象组件按空 map 跳过。
		component, _ := raw.(map[string]any)
		if mtopString(component["render"]) != "orderStatusVO" {
			continue
		}
		// componentData、statusInfo 逐层取出状态说明所在节点。
		componentData, _ := component["data"].(map[string]any)
		// statusInfo 是主标题与富文本说明所在节点。
		statusInfo, _ := componentData["orderStatusInfo"].(map[string]any)
		return true, refundAmountFromRichText(statusInfo["descRichText"])
	}
	return true, ""
}

// refundAmountFromRichText 从状态说明富文本 node 中取出已退金额（元）；
// 必须出现退款到账文案且恰好有一段金额，否则返回空串，不猜测哪一段是退款。
func refundAmountFromRichText(node any) string {
	// segments 是平台按样式拆分的文本段。
	segments, _ := node.([]any)
	// returned 表示说明中出现了退款到账文案。
	returned := false
	// amounts 保存独立成段的金额文本。
	var amounts []string
	// raw 是当前检查的文本段。
	for _, raw := range segments {
		// segment 是文本段对象。
		segment, _ := raw.(map[string]any)
		// text 是去除首尾空白的段落文字。
		text := strings.TrimSpace(mtopString(segment["text"]))
		if strings.Contains(text, refundReturnedText) {
			returned = true
		}
		// match 是金额匹配结果，第二项为去除货币符号的金额。
		if match := refundAmountPattern.FindStringSubmatch(text); match != nil {
			amounts = append(amounts, match[1])
		}
	}
	if !returned || len(amounts) != 1 {
		return ""
	}
	return amounts[0]
}
