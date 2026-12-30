package db

import "strings"

// storedRefundFacts 是写入前读取到的退款相关事实，用于决定平台快照能否覆盖本地内容。
type storedRefundFacts struct {
	// status、amount 是本地当前状态与实付金额，可能为空。
	status, amount string
	// hasRefund 非零表示本地已保存退款标记；cancelledByUser 非零表示当前“已取消”由用户手动修改。
	hasRefund, cancelledByUser int
}

// protectRefundFacts 调整候选写入 candidate，避免平台快照破坏已退款订单的本地事实；没有退款的订单原样返回：
//   - 用户手动改成的“已取消”不再改为“已完成”或“退款中”（平台的退款中标记可能在退款结束后残留），同步写入的“已取消”仍可恢复；
//   - 已有实付金额不被覆盖，因为平台退款后返回的金额可能已扣减，再减去已退金额会重复扣除。
func protectRefundFacts(stored storedRefundFacts, candidate OrderUpsertOpts) OrderUpsertOpts {
	if stored.hasRefund == 0 && !candidate.HasRefund {
		return candidate
	}
	// incoming 是候选状态的归一化值；“已取消”只可能被这两种平台快照状态改写。
	incoming := NormalizeOrderStatus(candidate.OrderStatus)
	if stored.cancelledByUser != 0 && NormalizeOrderStatus(stored.status) == "cancelled" && (incoming == "completed" || incoming == "refunding") {
		candidate.OrderStatus = ""
	}
	if candidate.PlatformSnapshot && strings.TrimSpace(stored.amount) != "" {
		candidate.Amount = ""
	}
	return candidate
}

// cancelledByUserPatch 返回人工把状态改为 status 时维护手动取消标记的赋值语句与参数。
// 原本就是“已取消”时保留原标记，避免把同步写入的取消误记为人工；语句引用修改前的 order_status，
// MySQL 按书写顺序求值，因此必须排在 order_status 赋值之前。
func cancelledByUserPatch(status string) (assignment string, args []any) {
	if NormalizeOrderStatus(status) != "cancelled" {
		return "cancelled_by_user=0", nil
	}
	// candidates 是“已取消”在库内可能出现的取值。
	candidates := normalizedStatusCandidates("cancelled")
	// candidate 是当前取值。
	for _, candidate := range candidates {
		args = append(args, candidate)
	}
	return "cancelled_by_user=CASE WHEN order_status IN (" + strings.TrimSuffix(strings.Repeat("?,", len(candidates)), ",") + ") THEN cancelled_by_user ELSE 1 END", args
}

// orderRefundCompleted 判断本次写入是否首次得知已完成订单发生过退款，且此前没有以退款中或已取消提醒过。
// 旧状态未知的订单可能是首次同步的历史退款，不算新的退款事件。
func orderRefundCompleted(change OrderStatusChange) bool {
	if !change.RefundRecorded || NormalizeOrderStatus(change.NewStatus) != "completed" {
		return false
	}
	switch NormalizeOrderStatus(strings.TrimSpace(change.OldStatus)) {
	case "unknown", "refunding", "cancelled":
		return false
	default:
		return true
	}
}
