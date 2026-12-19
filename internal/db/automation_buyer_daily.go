package db

import (
	"context"
	"database/sql"
	"errors"
)

// BuyerDailyClaim 标识“同一买家每日限一次”的一个占位名额。
type BuyerDailyClaim struct {
	// CookieID 是发送方账号标识。
	CookieID string
	// BuyerID 是买家平台标识。
	BuyerID string
	// TriggerType 是触发类型，评价赠品与求评价分别计数。
	TriggerType string
	// Day 是北京时间自然日，格式 YYYY-MM-DD。
	Day string
	// OrderID 是占用名额的订单号；同一订单重试时可重复取得。
	OrderID string
}

// ClaimBuyerDaily 原子占用 claim 名额；返回 true 表示名额由本订单持有（首次占用或本订单此前已占用）。
func (a *AutomationRules) ClaimBuyerDaily(ctx context.Context, claim BuyerDailyClaim) (bool, error) {
	// query 依赖联合主键忽略并发重复插入。
	query := dialectInsertIgnorePrefix(a.Dialect) + ` INTO automation_buyer_daily_claims(cookie_id,buyer_id,trigger_type,claim_day,order_id)
		VALUES (?,?,?,?,?)` + dialectInsertIgnore(a.Dialect, []string{"cookie_id", "buyer_id", "trigger_type", "claim_day"})
	// err 保存占位写入错误。
	if _, err := a.DB.ExecContext(ctx, query, claim.CookieID, claim.BuyerID, claim.TriggerType, claim.Day, claim.OrderID); err != nil {
		return false, err
	}
	// holder、found、err 是当前名额持有订单、是否存在及读取错误。
	holder, found, err := a.buyerDailyHolder(ctx, claim)
	return found && holder == claim.OrderID, err
}

// HasBuyerDailyClaimByOther 只读判断 claim 名额是否已被其他订单占用，供调度扫描提前跳过。
func (a *AutomationRules) HasBuyerDailyClaimByOther(ctx context.Context, claim BuyerDailyClaim) (bool, error) {
	// holder、found、err 是当前名额持有订单、是否存在及读取错误。
	holder, found, err := a.buyerDailyHolder(ctx, claim)
	return found && holder != claim.OrderID, err
}

// buyerDailyHolder 返回持有 claim 名额的订单号；found 为 false 表示名额空闲。
func (a *AutomationRules) buyerDailyHolder(ctx context.Context, claim BuyerDailyClaim) (holder string, found bool, err error) {
	err = a.DB.QueryRowContext(ctx, `SELECT order_id FROM automation_buyer_daily_claims
		WHERE cookie_id=? AND buyer_id=? AND trigger_type=? AND claim_day=?`,
		claim.CookieID, claim.BuyerID, claim.TriggerType, claim.Day).Scan(&holder)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return holder, err == nil, err
}

// PruneBuyerDailyClaims 删除早于 beforeDay（YYYY-MM-DD）的占位记录并返回删除数量。
func (a *AutomationRules) PruneBuyerDailyClaims(ctx context.Context, beforeDay string) (int64, error) {
	// result、err 是删除结果及错误。
	result, err := a.DB.ExecContext(ctx, `DELETE FROM automation_buyer_daily_claims WHERE claim_day<?`, beforeDay)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
