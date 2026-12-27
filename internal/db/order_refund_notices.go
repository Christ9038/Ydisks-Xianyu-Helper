package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	// PendingAt 是收到退款消息但暂时无法确认为卖出订单的时间。
	PendingAt int64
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
	// keys 是消息 ID 的 JSON 文本。
	var keys string
	// err 是查询错误。
	err := r.DB.QueryRowContext(ctx, `SELECT message_keys,notified_at,status_merge_until,card_merge_until,pending_at FROM order_refund_notices WHERE cookie_id=? AND order_id=?`, cookieID, orderID).
		Scan(&keys, &notice.NotifiedAt, &notice.StatusMergeUntil, &notice.CardMergeUntil, &notice.PendingAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OrderRefundNotice{}, ErrNotFound
	}
	if err != nil {
		return OrderRefundNotice{}, err
	}
	if err := json.Unmarshal([]byte(keys), &notice.MessageKeys); err != nil { // err 是登记内容损坏时的解析错误。
		return OrderRefundNotice{}, fmt.Errorf("解析退款提醒登记: %w", err)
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
	_, err = r.DB.ExecContext(ctx, `INSERT INTO order_refund_notices (cookie_id,order_id,message_keys,notified_at,status_merge_until,card_merge_until,pending_at) VALUES (?,?,?,?,?,?,?)`+
		dialectUpsert(r.Dialect, []string{"cookie_id", "order_id"}, map[string]string{
			"message_keys": "EXCLUDED.message_keys", "notified_at": "EXCLUDED.notified_at", "status_merge_until": "EXCLUDED.status_merge_until",
			"card_merge_until": "EXCLUDED.card_merge_until", "pending_at": "EXCLUDED.pending_at",
		}), notice.CookieID, notice.OrderID, string(keys), notice.NotifiedAt, notice.StatusMergeUntil, notice.CardMergeUntil, notice.PendingAt)
	return err
}
