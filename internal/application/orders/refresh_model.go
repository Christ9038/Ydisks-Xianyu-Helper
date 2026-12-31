package orders

import (
	"strings"
	"time"

	"xianyu-go/internal/money"
)

// refundedCents 把详情 detail 的已退金额换算为整数分；没有退款、金额缺失或格式异常时返回 0，
// 表示金额未知：退款标记仍会保存，不因展示文案变化使整次同步失败。
func refundedCents(detail *RefreshDetail) int64 {
	if detail == nil || !detail.HasRefund || detail.RefundAmount == "" {
		return 0
	}
	// cents、err 是按订单金额规则解析的已退金额及格式或范围错误。
	cents, err := money.ParseOrderAmountCents(detail.RefundAmount)
	if err != nil {
		return 0
	}
	return cents
}

// refreshWrite 保存详情分片中等待事务写入的单条订单。
type refreshWrite struct {
	// OrderID 是待更新订单标识。
	OrderID string
	// CurrentStatus 是刷新前订单状态。
	CurrentStatus string
	// NewStatus 是刷新后订单状态。
	NewStatus string
	// Options 是订单写入字段。
	Options UpsertOptions
	// CookieUpdate 是本次详情请求观察到的 Cookie 更新。
	CookieUpdate RefreshCookieUpdate
}

// refreshTarget 保存单订单或其他显式详情补全流程的订单目标；批量列表同步不创建此目标。
type refreshTarget struct {
	// OrderID 是待刷新订单标识。
	OrderID string
	// CurrentStatus 是本地当前订单状态。
	CurrentStatus string
}

// refreshSoldOrderChanged 判断平台订单字段是否发生业务变化。
func refreshSoldOrderChanged(existing *Order, remote RefreshSoldOrder) bool {
	if existing == nil {
		return true
	}
	// refunded 表示订单有退款；写入层会保留人工取消和已有实付金额，两者都不算作变化。
	refunded := existing.HasRefund || remote.HasRefund
	// keptCancelled 表示用户把已退款订单手动改成了已取消，平台的已完成或退款中都不会覆盖它。
	keptCancelled := refunded && existing.CancelledByUser && NormalizeOrderStatus(existing.OrderStatus) == "cancelled" && (remote.OrderStatus == "completed" || remote.OrderStatus == "refunding")
	return (!keptCancelled && remote.OrderStatus != "" && remote.OrderStatus != "unknown" && NormalizeOrderStatus(existing.OrderStatus) != remote.OrderStatus) ||
		(remote.CreatedAt != "" && !sameRefreshOrderTime(existing.CreatedAt, remote.CreatedAt)) ||
		(remote.ItemID != "" && existing.ItemID != remote.ItemID) ||
		(remote.BuyerID != "" && existing.BuyerID != remote.BuyerID) ||
		(remote.Quantity != "" && existing.Quantity != remote.Quantity) ||
		(remote.Amount != "" && existing.Amount != remote.Amount && (!refunded || existing.Amount == "")) ||
		(remote.ReceiverName != "" && existing.ReceiverName != remote.ReceiverName) ||
		(remote.ReceiverPhone != "" && existing.ReceiverPhone != remote.ReceiverPhone) ||
		(remote.ReceiverAddr != "" && existing.ReceiverAddress != remote.ReceiverAddr) ||
		(remote.ReceiverCity != "" && existing.ReceiverCity != remote.ReceiverCity) ||
		(remote.IsBargain && existing.IsBargain == 0) ||
		(remote.HasRefund && !existing.HasRefund)
}

// sameRefreshOrderTime 比较数据库和平台可能使用的 UTC 文本、RFC3339 文本及带偏移时间。
func sameRefreshOrderTime(existing, remote string) bool {
	existing = strings.TrimSpace(existing)
	remote = strings.TrimSpace(remote)
	if existing == remote {
		return true
	}
	// existingTime、remoteTime 保存统一到 UTC 后的两个时间值。
	// existingTime、existingOK 保存本地订单时间及其可解析状态。
	existingTime, existingOK := parseRefreshOrderTime(existing)
	// remoteTime、remoteOK 保存平台订单时间及其可解析状态。
	remoteTime, remoteOK := parseRefreshOrderTime(remote)
	return existingOK && remoteOK && existingTime.Equal(remoteTime)
}

// parseRefreshOrderTime 解析订单刷新链路支持的有时区和无时区时间格式。
func parseRefreshOrderTime(raw string) (time.Time, bool) {
	for /* layout 表示当前尝试的订单时间布局。 */ _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		// parsed、err 保存当前布局的解析结果。
		parsed, err := time.ParseInLocation(layout, raw, time.UTC)
		if err == nil {
			return parsed.UTC(), true
		}
	}
	return time.Time{}, false
}

// isStableRefreshStatus 判断订单是否处于无需重复详情抓取的稳定状态。
func isStableRefreshStatus(status string) bool {
	switch status {
	case "shipped", "completed", "cancelled":
		return true
	default:
		return false
	}
}

// splitRefreshTargets 按固定大小切分订单刷新目标。
func splitRefreshTargets(targets []refreshTarget, size int) [][]refreshTarget {
	if size <= 0 {
		size = 100
	}
	// chunks 保存切分后的详情目标分片。
	chunks := make([][]refreshTarget, 0, (len(targets)+size-1)/size)
	// start 是当前分片起始下标。
	for start := 0; start < len(targets); start += size {
		// end 是当前分片结束下标。
		end := start + size
		if end > len(targets) {
			end = len(targets)
		}
		chunks = append(chunks, targets[start:end])
	}
	return chunks
}
