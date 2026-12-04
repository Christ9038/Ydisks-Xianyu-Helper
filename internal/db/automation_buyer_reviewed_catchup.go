package db

import (
	"context"
	"database/sql"
	"strings"
)

// DueBuyerReviewedCatchupOrdersAfter 分页扫描「可能漏掉评价赠品」的候选订单。
// 条件：未软删、已发货或已完成、尚未记录 buyer_reviewed_at、有会话、账号上存在启用的评价赠品规则。
// 调度器必须再核对本地 BUYER_RATE_SELLER 诊断证据或平台订单详情买家已评状态后才可触发，禁止仅凭 completed_at 自动发卡。
func (a *AutomationRules) DueBuyerReviewedCatchupOrdersAfter(ctx context.Context, afterOrderID string, limit int) ([]Order, error) {
	if limit <= 0 {
		limit = 200
	}
	// cursorSQL 组成按订单号升序的稳定键集游标片段，避免固定 LIMIT 饿死后续订单。
	cursorSQL := ""
	// args 保存游标参数与分页上限。
	args := []any{}
	if afterOrderID != "" {
		cursorSQL = " AND o.order_id>?"
		args = append(args, afterOrderID)
	}
	args = append(args, limit)
	// rows、err 保存候选订单游标及查询错误。
	rows, err := a.DB.QueryContext(ctx, `
SELECT order_id,item_id,buyer_id,spec_name,spec_value,quantity,amount,order_status,cookie_id,is_bargain,
       receiver_name,receiver_phone,receiver_address,receiver_city,version,chat_id,system_shipped,
       COALESCE(paid_at,''),COALESCE(shipped_at,''),COALESCE(completed_at,''),
       COALESCE(buyer_reviewed_at,''),COALESCE(last_review_request_at,''),review_request_count,
       created_at,updated_at
  FROM orders o
WHERE (o.system_shipped=1 OR COALESCE(o.completed_at,'')<>'')
   AND o.deleted_at IS NULL
   AND COALESCE(o.buyer_reviewed_at,'')=''
   AND COALESCE(o.chat_id,'')<>''
   AND EXISTS (SELECT 1 FROM automation_rules r
                WHERE r.cookie_id=o.cookie_id AND r.trigger_type='buyer_reviewed'
                  AND r.deleted_at IS NULL AND r.enabled=1
                  AND (r.item_id=o.item_id OR r.item_id=''))`+cursorSQL+`
 ORDER BY o.order_id ASC
	 LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// out 保存本页候选订单。
	out := []Order{}
	for rows.Next() {
		// ord 是当前扫描到的订单行。
		var ord Order
		// isBargain、version、sysShipped 保存砍价标记、乐观锁版本与系统发货标记。
		var isBargain, version, sysShipped int
		// itemID 至 chatID 以可空字符串扫描，兼容旧库 NULL 列。
		var itemID, buyerID, specName, specValue, qty, amount, status, cookieID,
			receiverName, receiverPhone, receiverAddr, receiverCity, chatID sql.NullString
		// scanErr 保存当前订单行扫描错误。
		scanErr := rows.Scan(&ord.OrderID, &itemID, &buyerID, &specName, &specValue, &qty, &amount,
			&status, &cookieID, &isBargain, &receiverName, &receiverPhone, &receiverAddr,
			&receiverCity, &version, &chatID, &sysShipped, &ord.PaidAt,
			&ord.ShippedAt, &ord.CompletedAt, &ord.BuyerReviewedAt, &ord.LastReviewRequestAt,
			&ord.ReviewRequestCount, &ord.CreatedAt, &ord.UpdatedAt)
		if scanErr != nil {
			return nil, scanErr
		}
		ord.ItemID = itemID.String
		ord.BuyerID = buyerID.String
		ord.SpecName = specName.String
		ord.SpecValue = specValue.String
		ord.Quantity = qty.String
		ord.Amount = amount.String
		ord.OrderStatus = status.String
		ord.CookieID = cookieID.String
		ord.ReceiverName = receiverName.String
		ord.ReceiverPhone = receiverPhone.String
		ord.ReceiverAddr = receiverAddr.String
		ord.ReceiverCity = receiverCity.String
		ord.ChatID = chatID.String
		ord.IsBargain = isBargain
		ord.Version = version
		ord.SystemShipped = sysShipped != 0
		out = append(out, ord)
	}
	return out, rows.Err()
}

// HasBuyerReviewWSEvidence 判断账号诊断帧中是否留有该订单的买家评卖家业务键。
// 仅查本地 ws_messages，不发起平台请求；fragment 必须同时匹配订单号与 BUYER_RATE_SELLER。
func (w *WSMessageStore) HasBuyerReviewWSEvidence(ctx context.Context, cookieID, orderID string) (bool, error) {
	// normalizedOrderID 去除空白后的订单号，空值不得用模糊查询以免误匹配。
	normalizedOrderID := strings.TrimSpace(orderID)
	if w == nil || w.DB == nil || strings.TrimSpace(cookieID) == "" || normalizedOrderID == "" {
		return false, nil
	}
	// marker 保存是否存在匹配诊断帧。
	var marker int
	// err 保存诊断证据查询错误。
	err := w.DB.QueryRowContext(ctx, `SELECT 1 FROM ws_messages
		WHERE cookie_id=? AND direction='in' AND parse_status='decrypted'
		  AND parsed_json LIKE ?
		  AND (parsed_json LIKE '%BUYER_RATE_SELLER%' OR parsed_json LIKE '%buyer_rate_seller%')
		LIMIT 1`, cookieID, "%"+normalizedOrderID+"%").Scan(&marker)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return marker != 0, nil
}

// HasBuyerReviewChatEvidence 判断会话本地消息是否留下买家已评价的展示痕迹。
// 系统评价卡通常不进聊天落库，此查询仅作兼容历史路径的辅助证据，不能单独作为强证明。
func (s *ChatStore) HasBuyerReviewChatEvidence(ctx context.Context, cookieID, chatID string) (bool, error) {
	// normalizedCookieID 是规范化后的账号标识。
	normalizedCookieID := strings.TrimSpace(cookieID)
	// normalizedChatID 是规范化后的会话标识。
	normalizedChatID := strings.TrimSpace(chatID)
	if s == nil || s.DB == nil || normalizedCookieID == "" || normalizedChatID == "" {
		return false, nil
	}
	// marker 保存是否命中评价相关本地消息。
	var marker int
	// err 保存聊天证据查询错误。
	err := s.DB.QueryRowContext(ctx, `SELECT 1 FROM chat_messages
		WHERE cookie_id=? AND chat_id=?
		  AND (
		    sender_name IN ('我完成了评价','对方完成了评价')
		    OR content LIKE '%BUYER_RATE_SELLER%'
		    OR content LIKE '%buyer_rate_seller%'
		    OR content LIKE '%我完成了评价%'
		    OR content LIKE '%对方完成了评价%'
		  )
		LIMIT 1`, normalizedCookieID, normalizedChatID).Scan(&marker)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return marker != 0, nil
}
