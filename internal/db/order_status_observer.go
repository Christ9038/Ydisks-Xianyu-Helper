// order_status_observer.go 提供订单状态迁移观察者能力。
// 订单同步、实时推送与对账写入统一汇总到 upsertOrder，上层可在事务提交成功后
// 接收进入「退款中 / 已取消」的状态变更并投递通知。
package db

import "strings"

// OrderStatusChange 描述一次已成功写入的订单状态迁移事实。
type OrderStatusChange struct {
	// OrderID 是发生迁移的订单业务标识。
	OrderID string
	// CookieID 是订单归属账号；写入方未携带账号时来自库内已有归属。
	CookieID string
	// OldStatus 是迁移前库内状态，可能为原始数字码。
	OldStatus string
	// NewStatus 是迁移后的新状态，可能为原始数字码。
	NewStatus string
	// ItemID 保存本次写入携带的商品标识，供通知正文使用。
	ItemID string
	// BuyerID 保存本次写入携带的买家标识，供通知正文使用。
	BuyerID string
	// Amount 保存本次写入携带的订单金额，供通知正文使用。
	Amount string
	// Quantity 保存本次写入携带的购买数量，供通知正文使用。
	Quantity string
	// Version 是本次写入后的订单版本；同一订单每次写入都不同，用于区分先后两次进入同一状态。
	Version int
	// RefundRecorded 表示本次写入首次得知该订单交易成功后有退款；状态可能没有变化。
	RefundRecorded bool
}

// OrderStatusObserver 接收订单状态迁移回调。
// 实现必须非阻塞、不干扰订单写入结果，且自行处理内部错误与异常。
type OrderStatusObserver func(change OrderStatusChange)

// SetStatusObserver 注册订单状态迁移观察者；建议在运行时启动前由组合根调用一次。
// 重复调用时以后写入者为准，传 nil 可清除已注册观察者。
func (o *Orders) SetStatusObserver(observer OrderStatusObserver) {
	if o == nil {
		return
	}
	o.statusObserverMu.Lock()
	defer o.statusObserverMu.Unlock()
	o.statusObserver = observer
}

// notifyOrderStatusChange 在订单写入并提交成功后判断是否进入退款或取消态、或首次得知交易成功后有退款，并触发观察者。
// 旧状态已知时，进入退款中或已取消（含退款中变为已取消）都会回调；
// 首次同步的订单没有已知旧状态，可能是历史退款，不回调。
func (o *Orders) notifyOrderStatusChange(change OrderStatusChange) {
	if o == nil {
		return
	}
	if !orderEnteredRefundOrCancel(change.OldStatus, change.NewStatus) && !orderRefundCompleted(change) {
		return
	}
	o.statusObserverMu.Lock()
	// observer 保存当前观察者快照；持锁期间不执行外部回调。
	observer := o.statusObserver
	o.statusObserverMu.Unlock()
	if observer == nil {
		return
	}
	observer(change)
}

// orderEnteredRefundOrCancel 判断状态迁移是否构成进入退款中或已取消状态。
// 旧状态必须已知且未取消；退款中只有变为已取消才算新的进展。
func orderEnteredRefundOrCancel(oldStatus, newStatus string) bool {
	if strings.TrimSpace(oldStatus) == "" {
		return false
	}
	// from 保存归一化后的迁移前状态语义。
	from := NormalizeOrderStatus(oldStatus)
	if from == "unknown" || from == "cancelled" {
		return false
	}
	// to 保存归一化后的迁移后状态语义。
	to := NormalizeOrderStatus(newStatus)
	return to == "cancelled" || (to == "refunding" && from != "refunding")
}

// RefundOrCancelStatusLabel 返回退款中或已取消状态的中文展示名；其他状态返回空串。
func RefundOrCancelStatusLabel(status string) string {
	switch NormalizeOrderStatus(status) {
	case "refunding":
		return "退款中"
	case "cancelled":
		return "已取消"
	default:
		return ""
	}
}

// cookieIDOf 优先返回写入方携带的账号标识，缺失时回退库内已有归属。
func cookieIDOf(fromWrite, existing string) string {
	if strings.TrimSpace(fromWrite) != "" {
		return strings.TrimSpace(fromWrite)
	}
	return strings.TrimSpace(existing)
}
