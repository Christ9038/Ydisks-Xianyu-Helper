package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// OrderRefundNotice 是一笔订单的退款提醒登记，不含凭证或买家资料；时间字段均为 Unix 毫秒，0 表示没有。
type OrderRefundNotice struct {
	// CookieID、OrderID 分别是收到退款消息的账号与平台订单号。
	CookieID, OrderID string
	// MessageKeys 是已处理的退款消息 ID，最新的在末尾。
	MessageKeys []string
	// NotifiedAt 是最近一次提醒的时间。
	NotifiedAt int64
	// StatusMergeUntil 是随后的订单同步视为同一次退款的截止时间。
	StatusMergeUntil int64
	// CardMergeUntil 是随后的退款消息视为同一次退款的截止时间。
	CardMergeUntil int64
	// PendingAt 是提醒待补发的登记时间。
	PendingAt int64
	// PendingKeys 是待补发的退款消息 ID。
	PendingKeys []string
	// CardSentAt 是最近一次提醒所对应退款消息的平台发送时间。
	CardSentAt int64
}

// OrderRefundNotices 读写 order_refund_notices 表；同一订单的读写顺序由调用方串行化。
type OrderRefundNotices struct {
	// DB 是与其他仓储共享的数据库连接池，生命周期由 Store 拥有。
	DB *sql.DB
	// Dialect 决定冲突更新子句的方言写法。
	Dialect Dialect
}

// Get 返回账号 cookieID 下订单 orderID 的登记；没有时返回 ErrNotFound。
func (r *OrderRefundNotices) Get(ctx context.Context, cookieID, orderID string) (OrderRefundNotice, error) {
	// notice 是待填充的登记。
	notice := OrderRefundNotice{CookieID: cookieID, OrderID: orderID}
	// keys、pendingKeys 是已处理与待补发消息 ID 的 JSON 文本。
	var keys, pendingKeys string
	// err 是查询错误。
	err := r.DB.QueryRowContext(ctx, `SELECT message_keys,notified_at,status_merge_until,card_merge_until,pending_at,pending_keys,card_sent_at FROM order_refund_notices WHERE cookie_id=? AND order_id=?`, cookieID, orderID).
		Scan(&keys, &notice.NotifiedAt, &notice.StatusMergeUntil, &notice.CardMergeUntil, &notice.PendingAt, &pendingKeys, &notice.CardSentAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OrderRefundNotice{}, ErrNotFound
	}
	if err != nil {
		return OrderRefundNotice{}, err
	}
	if err := json.Unmarshal([]byte(keys), &notice.MessageKeys); err != nil { // err 是登记内容损坏时的解析错误。
		return OrderRefundNotice{}, fmt.Errorf("解析退款提醒登记: %w", err)
	}
	if err := json.Unmarshal([]byte(pendingKeys), &notice.PendingKeys); err != nil { // err 是登记内容损坏时的解析错误。
		return OrderRefundNotice{}, fmt.Errorf("解析待补发退款消息: %w", err)
	}
	return notice, nil
}

// Save 新增或整行覆盖一笔订单的登记。
func (r *OrderRefundNotices) Save(ctx context.Context, notice OrderRefundNotice) error {
	// keys、err 是消息 ID 的 JSON 文本及编码错误。
	keys, err := json.Marshal(notice.MessageKeys)
	if err != nil {
		return err
	}
	// pendingKeys、err 是待补发消息 ID 的 JSON 文本及编码错误。
	pendingKeys, err := json.Marshal(notice.PendingKeys)
	if err != nil {
		return err
	}
	_, err = r.DB.ExecContext(ctx, `INSERT INTO order_refund_notices (cookie_id,order_id,message_keys,notified_at,status_merge_until,card_merge_until,pending_at,pending_keys,card_sent_at) VALUES (?,?,?,?,?,?,?,?,?)`+
		dialectUpsert(r.Dialect, []string{"cookie_id", "order_id"}, map[string]string{
			"message_keys": "EXCLUDED.message_keys", "notified_at": "EXCLUDED.notified_at", "status_merge_until": "EXCLUDED.status_merge_until",
			"card_merge_until": "EXCLUDED.card_merge_until", "pending_at": "EXCLUDED.pending_at",
			"pending_keys": "EXCLUDED.pending_keys", "card_sent_at": "EXCLUDED.card_sent_at",
		}), notice.CookieID, notice.OrderID, string(keys), notice.NotifiedAt, notice.StatusMergeUntil, notice.CardMergeUntil, notice.PendingAt, string(pendingKeys), notice.CardSentAt)
	return err
}

// ListPendingConfirmed 返回待补发、且订单已同步到同一账号并处于退款中、已取消或已标注退款的登记键，最早的在前，最多 limit 条；
// 只填充 CookieID 与 OrderID。
func (r *OrderRefundNotices) ListPendingConfirmed(ctx context.Context, limit int) ([]OrderRefundNotice, error) {
	// args 是订单状态取值与条数上限。
	var args []any
	// status 是退款中或已取消在库内可能出现的取值。
	for _, status := range append(normalizedStatusCandidates("refunding"), normalizedStatusCandidates("cancelled")...) {
		args = append(args, status)
	}
	// placeholders 是与状态取值数量一致的占位符。
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")
	// rows、err 是查询结果与错误。
	rows, err := r.DB.QueryContext(ctx, `SELECT n.cookie_id,n.order_id FROM order_refund_notices n
		JOIN orders o ON o.order_id=n.order_id AND o.cookie_id=n.cookie_id
		WHERE n.pending_at>0 AND (o.order_status IN (`+placeholders+`) OR o.has_refund=1) ORDER BY n.pending_at,n.order_id LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// notices 是查询到的登记键。
	var notices []OrderRefundNotice
	for rows.Next() {
		// notice 是当前行的登记键。
		var notice OrderRefundNotice
		if err := rows.Scan(&notice.CookieID, &notice.OrderID); err != nil { // err 是当前行读取错误。
			return nil, err
		}
		notices = append(notices, notice)
	}
	return notices, rows.Err()
}
