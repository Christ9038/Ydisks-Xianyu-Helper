package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// shipmentConfirmScanLimit 是单次查询买家待发货订单时最多读取的候选行数，避免异常数据造成大范围扫描。
const shipmentConfirmScanLimit = 20

// buyerItemOrderFilter 构造“账号 + 商品 + 买家身份”的订单筛选条件，供订单阶段与待发货订单查询共用。
// 买家标识同时匹配裸值与 @goofish 后缀，订单缺少买家标识时才退回按会话匹配；
// itemID 为空，或 buyerID 与 chatID 同时为空时 ok 为 false，调用方必须返回空结果，避免跨商品或跨买家串单。
func buyerItemOrderFilter(cookieID, chatID, buyerID, itemID string) (where string, args []any, ok bool) {
	// accountID 是经过空白清理的账号标识，限制订单归属范围。
	accountID := strings.TrimSpace(cookieID)
	// productID 是必需的商品约束，防止把买家其他商品的订单当成当前咨询商品的订单。
	productID := strings.TrimSpace(itemID)
	// sessionID 是去除协议后缀的会话标识，兼容订单表历史存储格式。
	sessionID := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(chatID), "@goofish"))
	// normalizedBuyerID 是去除协议后缀的买家标识，用于兼容裸值和带后缀值。
	normalizedBuyerID := strings.TrimSuffix(strings.TrimSpace(buyerID), "@goofish")
	if accountID == "" || productID == "" || (normalizedBuyerID == "" && sessionID == "") {
		return "", nil, false
	}
	// identity 保存买家身份条件的各个分支，分支之间为“或”关系。
	var identity []string
	args = []any{accountID, productID}
	if normalizedBuyerID != "" {
		identity = append(identity, "buyer_id IN (?,?)")
		args = append(args, normalizedBuyerID, normalizedBuyerID+"@goofish")
	}
	if sessionID != "" {
		identity = append(identity, "(COALESCE(buyer_id,'')='' AND chat_id IN (?,?))")
		args = append(args, sessionID, sessionID+"@goofish")
	}
	return "cookie_id=? AND item_id=? AND deleted_at IS NULL AND (" + strings.Join(identity, " OR ") + ")", args, true
}

// OrderAwaitingShipment 判断订单是否已付款且尚未发货，是“交付后确认发货”唯一的待发货判定。
// 付款 WebSocket 事件只写 paid_at 而不写状态列，因此状态仍为 unknown 或 processing 时以付款时间为准；
// 退款、取消、部分发货、已发货和已完成一律不算待发货。
func OrderAwaitingShipment(order *Order) bool {
	if order == nil || order.SystemShipped || strings.TrimSpace(order.ShippedAt) != "" || strings.TrimSpace(order.CompletedAt) != "" {
		return false
	}
	// status 是去除空白后的原始状态，供待发货取值集合与归一状态判断共用。
	status := strings.TrimSpace(order.OrderStatus)
	if IsPendingShipStatus(status) {
		return true
	}
	switch NormalizeOrderStatus(status) {
	case "unknown", "processing":
		return strings.TrimSpace(order.PaidAt) != ""
	default:
		return false
	}
}

// AwaitingShipmentForBuyer 只读地返回买家在指定账号、指定商品下已付款待发货的订单号，按创建时间从新到旧排列。
// 身份条件与 RecentStageFactsForBuyer 相同；无法安全匹配时返回空结果。
func (o *Orders) AwaitingShipmentForBuyer(ctx context.Context, cookieID, chatID, buyerID, itemID string) ([]string, error) {
	// where、args、ok 是共用身份条件、绑定参数以及是否足以安全匹配。
	where, args, ok := buyerItemOrderFilter(cookieID, chatID, buyerID, itemID)
	if !ok {
		return nil, nil
	}
	// query 先排除系统已发货订单，其余状态判定统一交给 OrderAwaitingShipment。
	query := fmt.Sprintf(`SELECT order_id, COALESCE(order_status,''), COALESCE(paid_at,''), COALESCE(shipped_at,''), COALESCE(completed_at,'')
		FROM orders WHERE %s AND COALESCE(system_shipped,0)=0
		  AND COALESCE(order_status,'') NOT IN ('shipped','completed','cancelled','refunding')
		ORDER BY created_at DESC, order_id DESC LIMIT %d`, where, shipmentConfirmScanLimit)
	// rows、err 保存候选订单游标及查询错误。
	rows, err := o.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// orderIDs 保存通过待发货判定的订单号。
	var orderIDs []string
	for rows.Next() {
		// order 只填充待发货判定所需的字段，不含金额和收货信息。
		var order Order
		// scanErr 表示当前订单行的扫描错误。
		if scanErr := rows.Scan(&order.OrderID, &order.OrderStatus, &order.PaidAt, &order.ShippedAt, &order.CompletedAt); scanErr != nil {
			return nil, scanErr
		}
		if OrderAwaitingShipment(&order) {
			orderIDs = append(orderIDs, order.OrderID)
		}
	}
	return orderIDs, rows.Err()
}

// BargainStage 只读地返回订单的砍价阶段状态；没有阶段记录时返回空串。它不领取免拼执行权，也不改变阶段。
func (a *AutomationRules) BargainStage(ctx context.Context, orderID, cookieID string) (string, error) {
	// status 是阶段表保存的状态：running、succeeded、failed、needs_review 或 ready。
	var status string
	// readErr 是阶段读取错误；没有记录属于正常情况。
	readErr := a.DB.QueryRowContext(ctx, `SELECT status FROM bargain_free_shipping_stages WHERE order_id=? AND cookie_id=?`, orderID, cookieID).Scan(&status)
	if errors.Is(readErr, sql.ErrNoRows) {
		return "", nil
	}
	return status, readErr
}

// DeferTaskOnce 仅在同键任务不处于等待或执行中时写入延期队列；queued 为 false 表示已有未完成的同键任务。
// 重复请求因此不会重置正在执行的租约或重试次数；已转人工（dead_letter）的任务允许由新的请求重新开始。
// 归属校验与 DeferTask 相同，账号行锁保证并发请求按顺序判断。
func (a *AutomationRules) DeferTaskOnce(ctx context.Context, task DeferredAutomationTask, orderID string) (queued bool, err error) {
	// transaction、beginErr 保存按账号、订单顺序锁定的写入事务。
	transaction, beginErr := a.beginOwnershipWrite(ctx, task.CookieID, orderID)
	if beginErr != nil {
		return false, beginErr
	}
	defer transaction.Rollback()
	// status 是同键任务的当前状态，没有记录时为空串。
	var status string
	// readErr 保存同键任务读取错误。
	readErr := transaction.QueryRowContext(ctx, `SELECT status FROM automation_pending_tasks WHERE task_key=?`, task.TaskKey).Scan(&status)
	if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
		return false, readErr
	}
	if status == "pending" || status == "running" {
		return false, nil
	}
	// writeErr 保存延期任务写入错误，失败时整个事务回滚。
	if writeErr := a.deferTask(ctx, transaction, task); writeErr != nil {
		return false, writeErr
	}
	// commitErr 保存事务提交错误；提交失败表示任务没有入队。
	if commitErr := transaction.Commit(); commitErr != nil {
		return false, commitErr
	}
	return true, nil
}
