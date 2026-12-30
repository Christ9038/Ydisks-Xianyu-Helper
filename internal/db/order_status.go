package db

import "strings"

// OrderStatusMap 将数字状态码转换为文本状态。
var OrderStatusMap = map[string]string{
	"paid": "pending_ship", "pending_delivery": "pending_ship",
	"1": "processing", "2": "pending_ship", "3": "shipped", "4": "completed",
	"5": "refunding", "6": "cancelled", "7": "refunding", "8": "cancelled",
	"9": "refunding", "10": "cancelled", "11": "completed", "12": "cancelled",
}

// pendingShipStatuses 是库内可能出现的全部“待发货”存量取值：规范文本、历史 paid、平台数字码 2 与 pending_delivery 别名。
// partial_success、partial_pending_finalize 表示部分发货，没有写入方且不得触发自动发货，故刻意不在此列。
var pendingShipStatuses = []string{"pending_ship", "paid", "2", "pending_delivery"}

// pendingShipStatusSQLList 返回待发货取值的 SQL 字面量列表（含括号），内容全部来自 pendingShipStatuses 常量，不含用户输入。
func pendingShipStatusSQLList() string {
	// quoted 保存逐项加单引号后的取值。
	quoted := make([]string, 0, len(pendingShipStatuses))
	// status 是待发货存量取值之一。
	for _, status := range pendingShipStatuses {
		quoted = append(quoted, "'"+status+"'")
	}
	return "(" + strings.Join(quoted, ",") + ")"
}

// completedStatuses 是库内可能出现的全部“交易成功”存量取值：规范文本，以及历史上由订单详情原样写入的平台数字码 4、11。
var completedStatuses = []string{"completed", "4", "11"}

// completedStatusSQLList 返回交易成功取值的 SQL 字面量列表（含括号），内容全部来自 completedStatuses 常量，不含用户输入。
func completedStatusSQLList() string {
	// quoted 保存逐项加单引号后的取值。
	quoted := make([]string, 0, len(completedStatuses))
	// status 是交易成功存量取值之一。
	for _, status := range completedStatuses {
		quoted = append(quoted, "'"+status+"'")
	}
	return "(" + strings.Join(quoted, ",") + ")"
}

// IsPendingShipStatus 判断订单状态（含历史别名与数字码）是否表示付款后待发货。
func IsPendingShipStatus(status string) bool {
	return NormalizeOrderStatus(strings.TrimSpace(status)) == "pending_ship"
}

// NormalizeOrderStatus 数字码归一为文本。
func NormalizeOrderStatus(s string) string {
	if // t、ok 用于本次流程后续判断的t、ok
	t, ok := OrderStatusMap[s]; ok {
		return t
	}
	if s == "" {
		return "unknown"
	}
	return s
}
