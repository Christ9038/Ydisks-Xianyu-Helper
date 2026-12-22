package db

import (
	"context"
	"errors"
	"strings"
)

// ConversationOrderLimit 是聊天页读取同一买家订单的硬上限，避免长期老客户的订单把单次请求放大。
const ConversationOrderLimit = 20

// ListByCookieBuyer 读取 cookieID 账号下买家 buyerID 的未删除订单，按创建时间倒序，最多 limit 条（不超过 ConversationOrderLimit）。
// 只读本地数据库，不访问平台；cookieID 或 buyerID 为空时返回空切片，避免退化为全表扫描。
func (o *Orders) ListByCookieBuyer(ctx context.Context, cookieID, buyerID string, limit int) ([]Order, error) {
	// 订单表历史上同时存在裸买家 ID 和带 @goofish 后缀的写法，两种都要匹配。
	cookieID, buyerID = strings.TrimSpace(cookieID), strings.TrimSuffix(strings.TrimSpace(buyerID), "@goofish")
	if cookieID == "" || buyerID == "" {
		return []Order{}, nil
	}
	if limit <= 0 || limit > ConversationOrderLimit {
		limit = ConversationOrderLimit
	}
	// rows 是订单号游标；完整字段随后复用 Get 的扫描逻辑读取，保证字段口径一致。
	rows, err := o.DB.QueryContext(ctx, `SELECT order_id FROM orders
		WHERE cookie_id=? AND buyer_id IN (?,?) AND deleted_at IS NULL
		ORDER BY created_at DESC, order_id DESC LIMIT ?`, cookieID, buyerID, buyerID+"@goofish", limit)
	if err != nil {
		return nil, err
	}
	// orderIDs 收集排序后的订单号；先关闭游标再逐条读取，避免 SQLite 单连接下嵌套查询阻塞。
	orderIDs := make([]string, 0, limit)
	for rows.Next() {
		// orderID 是当前行的订单号。
		var orderID string
		// scanErr 是当前行的扫描错误。
		if scanErr := rows.Scan(&orderID); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		orderIDs = append(orderIDs, orderID)
	}
	// iterErr 是游标遍历结束时的错误，关闭后再检查。
	iterErr := rows.Err()
	_ = rows.Close()
	if iterErr != nil {
		return nil, iterErr
	}
	// orders 按游标顺序收集完整订单；读取期间被删除的订单直接跳过。
	orders := make([]Order, 0, len(orderIDs))
	// orderID 是当前需要读取完整字段的订单号。
	for _, orderID := range orderIDs {
		// order、getErr 是完整订单及读取错误。
		order, getErr := o.Get(ctx, orderID)
		if errors.Is(getErr, ErrNotFound) {
			continue
		}
		if getErr != nil {
			return nil, getErr
		}
		orders = append(orders, *order)
	}
	return orders, nil
}
