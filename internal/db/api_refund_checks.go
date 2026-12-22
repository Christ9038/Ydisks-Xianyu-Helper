package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// API 退款回调结果状态。pending 表示已领取正在回调；refundable/not_refundable 是退款 API 给出的明确结论；
// failed 表示超时、网络错误、非 2xx 或响应格式不符，只能当作“无法判断”展示，绝不能视为可退款。
const (
	// RefundCheckPending 表示已领取、回调尚未结束。
	RefundCheckPending = "pending"
	// RefundCheckRefundable 表示退款 API 明确返回可以退款。
	RefundCheckRefundable = "refundable"
	// RefundCheckNotRefundable 表示退款 API 明确返回不可退款。
	RefundCheckNotRefundable = "not_refundable"
	// RefundCheckFailed 表示回调失败，结论未知。
	RefundCheckFailed = "failed"
)

// 退款 API 返回文案的买家回复状态。
const (
	// RefundMessageSent 表示文案已通过聊天发给买家。
	RefundMessageSent = "sent"
	// RefundMessageFailed 表示文案发送失败，不会自动重发，留给卖家人工处理。
	RefundMessageFailed = "failed"
)

// RefundCheckMaxAttempts 是同一退款卡片在 (订单, 卡密组) 上允许的最多回调次数；同一卡片只有失败结果会被重领。
const RefundCheckMaxAttempts = 3

// RefundCheckStaleSeconds 是 pending 记录被视为进程中断遗留、允许重新领取的最短秒数；需大于退款 API 最长超时 60 秒。
const RefundCheckStaleSeconds = 300

// APIRefundCheck 是一条退款 API 回调记录；不包含请求模板、密钥或响应正文。
type APIRefundCheck struct {
	// OrderID 是平台订单号。
	OrderID string
	// CardID 是发货时使用的 API 卡密组标识。
	CardID int64
	// UserID 是卡密组所有者，所有读取都按它隔离。
	UserID int64
	// CookieID 是发货与退款所属账号。
	CookieID string
	// EventKey 是触发本次回调的退款卡片消息 ID；为空表示平台帧没有可用 ID。
	EventKey string
	// Status 取 RefundCheck* 常量。
	Status string
	// Message 是退款 API 返回、准备回复买家的文案，可能为空。
	Message string
	// MessageStatus 取空字符串、RefundMessageSent 或 RefundMessageFailed。
	MessageStatus string
	// HTTPStatus 是退款 API 返回的 HTTP 状态码；网络错误时为 0。
	HTTPStatus int
	// ErrorReason 是固定失败类别（timeout、network、http_status、invalid_response、config_invalid），成功时为空。
	ErrorReason string
	// Attempts 是已经执行的回调次数。
	Attempts int
	// CreatedAt 与 UpdatedAt 分别是首次领取和最近更新的 Unix 秒。
	CreatedAt int64
	// UpdatedAt 是最近一次状态写入的 Unix 秒。
	UpdatedAt int64
}

// APIRefundChecks 读写 api_refund_checks 表；同一 (订单, 卡密组) 的回调通过 Claim 的条件写入串行化。
type APIRefundChecks struct {
	// DB 是与其他仓储共享的数据库连接池，生命周期由 Store 拥有。
	DB *sql.DB
	// Dialect 决定插入忽略子句的方言写法。
	Dialect Dialect
}

// Claim 尝试领取 (orderID, cardID) 的一次回调；now 是当前 Unix 秒。
// 首次出现时插入 pending 记录并返回 true。已存在时分两种情况：
//   - 同一退款卡片（EventKey 相同）只有失败且未达次数上限、或 pending 已超过遗留阈值才会重领，保证同一退款不重复回调、不重复回复买家；
//   - 新的退款卡片（EventKey 非空且不同）表示买家再次发起退款，已结束或遗留的记录会重置为 pending 并把次数归 1，
//     让卖家看到这次申请的最新结论；仍在进行中的回调不被打断。
func (r *APIRefundChecks) Claim(ctx context.Context, check APIRefundCheck, now int64) (bool, error) {
	if strings.TrimSpace(check.OrderID) == "" || check.CardID <= 0 || check.UserID <= 0 || strings.TrimSpace(check.CookieID) == "" {
		return false, errors.New("退款回调记录缺少订单、卡密组、用户或账号")
	}
	// eventKey 是去除首尾空白的退款卡片消息 ID。
	eventKey := strings.TrimSpace(check.EventKey)
	// inserted 保存首次插入结果；冲突时影响行数为 0。
	inserted, err := r.DB.ExecContext(ctx, dialectInsertIgnorePrefix(r.Dialect)+` INTO api_refund_checks
		(order_id, card_id, user_id, cookie_id, event_key, status, message, message_status, http_status, error_reason, attempts, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'pending', '', '', 0, '', 1, ?, ?)`+dialectInsertIgnore(r.Dialect, []string{"order_id", "card_id"}),
		check.OrderID, check.CardID, check.UserID, check.CookieID, eventKey, now, now)
	if err != nil {
		return false, err
	}
	// affected 是插入语句真正写入的行数；驱动不支持时按未插入处理并走条件重领。
	if affected, affectedErr := inserted.RowsAffected(); affectedErr == nil && affected == 1 {
		return true, nil
	}
	// stale 是 pending 记录被视为遗留的时间上限。
	stale := now - RefundCheckStaleSeconds
	// condition、args 是条件重领的 WHERE 子句与参数：同一卡片只重领失败或遗留记录。
	condition := `(event_key=? AND attempts < ? AND (status='failed' OR (status='pending' AND updated_at <= ?)))`
	// args 依次对应 SET 与 WHERE 中的占位符。
	args := []any{eventKey, eventKey, now, check.OrderID, check.CardID, check.UserID, check.CookieID, eventKey, RefundCheckMaxAttempts, stale}
	if eventKey != "" {
		// 新的退款卡片可以重领任何非进行中的记录；空 ID 无法区分新旧申请，不走这一分支。
		condition += ` OR (event_key<>? AND (status<>'pending' OR updated_at <= ?))`
		args = append(args, eventKey, stale)
	}
	// reclaimed 是条件重领的执行结果；attempts 在 SET 中先于 event_key 求值，MySQL 按从左到右赋值时仍读取旧 event_key。
	reclaimed, err := r.DB.ExecContext(ctx, `UPDATE api_refund_checks
		SET status='pending', message='', message_status='', http_status=0, error_reason='',
		    attempts=CASE WHEN event_key=? THEN attempts+1 ELSE 1 END, event_key=?, updated_at=?
		WHERE order_id=? AND card_id=? AND user_id=? AND cookie_id=? AND (`+condition+`)`, args...)
	if err != nil {
		return false, err
	}
	// affected 是条件重领影响的行数；1 表示当前调用拥有这次回调。
	affected, err := reclaimed.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

// Finish 写入一次回调的结论；只更新仍为 pending 的记录，避免迟到的旧调用覆盖新结果。
func (r *APIRefundChecks) Finish(ctx context.Context, check APIRefundCheck, now int64) error {
	switch check.Status {
	case RefundCheckRefundable, RefundCheckNotRefundable, RefundCheckFailed:
	default:
		return errors.New("退款回调结论状态无效")
	}
	// err 保存条件更新错误；记录已被其他调用收口时不视为错误。
	_, err := r.DB.ExecContext(ctx, `UPDATE api_refund_checks
		SET status=?, message=?, http_status=?, error_reason=?, updated_at=?
		WHERE order_id=? AND card_id=? AND status='pending'`,
		check.Status, check.Message, check.HTTPStatus, check.ErrorReason, now, check.OrderID, check.CardID)
	return err
}

// SetMessageStatus 记录买家回复文案的发送结果；status 只接受 RefundMessageSent 或 RefundMessageFailed。
func (r *APIRefundChecks) SetMessageStatus(ctx context.Context, orderID string, cardID int64, status string, now int64) error {
	if status != RefundMessageSent && status != RefundMessageFailed {
		return errors.New("退款回复发送状态无效")
	}
	// err 保存更新错误；只写尚未记录过发送结果的行，保证发送状态只落一次。
	_, err := r.DB.ExecContext(ctx, `UPDATE api_refund_checks SET message_status=?, updated_at=?
		WHERE order_id=? AND card_id=? AND message_status=''`, status, now, orderID, cardID)
	return err
}

// ListByOrders 读取 userID 名下 orderIDs 的全部回调记录，按订单号和卡密组排序；orderIDs 为空时返回空切片。
func (r *APIRefundChecks) ListByOrders(ctx context.Context, userID int64, orderIDs []string) ([]APIRefundCheck, error) {
	if userID <= 0 || len(orderIDs) == 0 {
		return []APIRefundCheck{}, nil
	}
	// placeholders、args 是 IN 子句的占位符和参数；调用方保证订单数量有上限。
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(orderIDs)), ",")
	// args 依次保存用户标识和订单号参数。
	args := make([]any, 0, len(orderIDs)+1)
	args = append(args, userID)
	// orderID 是当前追加为查询参数的订单号。
	for _, orderID := range orderIDs {
		args = append(args, orderID)
	}
	// rows 是查询游标，函数返回前关闭。
	rows, err := r.DB.QueryContext(ctx, `SELECT order_id, card_id, user_id, cookie_id, event_key, status, message, message_status,
		http_status, error_reason, attempts, created_at, updated_at
		FROM api_refund_checks WHERE user_id=? AND order_id IN (`+placeholders+`) ORDER BY order_id, card_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// checks 收集扫描后的记录。
	checks := []APIRefundCheck{}
	for rows.Next() {
		// check 保存当前行。
		var check APIRefundCheck
		// scanErr 是当前行的扫描错误。
		if scanErr := rows.Scan(&check.OrderID, &check.CardID, &check.UserID, &check.CookieID, &check.EventKey, &check.Status, &check.Message,
			&check.MessageStatus, &check.HTTPStatus, &check.ErrorReason, &check.Attempts, &check.CreatedAt, &check.UpdatedAt); scanErr != nil {
			return nil, scanErr
		}
		checks = append(checks, check)
	}
	return checks, rows.Err()
}
