package db

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
)

// SoftDeleteMissingForCookie 将本次完整卖家订单同步中未出现的本地订单逻辑删除。
// 调用方必须在完整分页同步成功后调用，并传入同步开始前的本地存活订单数 localActiveBefore。
// 若平台返回为空快照（len(activeIDs)==0）或返回数量少于 localActiveBefore，说明平台列表快照可能残缺，
// 本轮一律跳过逻辑删除，防止把历史订单误删。
func (o *Orders) SoftDeleteMissingForCookie(ctx context.Context, cookieID string, activeIDs map[string]struct{}, localActiveBefore int) (int, error) {
	if strings.TrimSpace(cookieID) == "" {
		return 0, errors.New("cookie_id 不能为空")
	}
	// 空快照按异常或残缺列表处理，不直接触发批量软删除。
	if len(activeIDs) == 0 {
		return 0, nil
	}
	// 覆盖率校验：平台返回数少于同步前本地存活数时，判定列表快照残缺，本轮跳过清理。
	if len(activeIDs) < localActiveBefore {
		return 0, nil
	}
	// args 保存批量 UPDATE 的参数；前两位是 UTC 墙钟，随后是账号 ID。
	args := []any{}
	// nowUTC 保存批量软删除时刻的统一 UTC 墙钟，避免数据库会话时区差异影响 timestamp 列。
	nowUTC := time.Now().UTC().Format("2006-01-02 15:04:05")
	args = append(args, nowUTC, nowUTC, cookieID)
	// query 保存批量逻辑删除 SQL。
	query := `UPDATE orders SET deleted_at=?, updated_at=?
		WHERE cookie_id=? AND deleted_at IS NULL`
	if len(activeIDs) > 0 {
		// activeOrderIDs 按稳定顺序保存线上仍存在的订单 ID，便于日志和测试复现。
		activeOrderIDs := make([]string, 0, len(activeIDs))
		// orderID 表示当前线上仍存在的订单标识。
		for orderID := range activeIDs {
			activeOrderIDs = append(activeOrderIDs, orderID)
		}
		sort.Strings(activeOrderIDs)
		// placeholders 保存 NOT IN 子句所需的占位符。
		placeholders := make([]string, len(activeOrderIDs))
		// i、orderID 分别表示占位符序号和线上订单标识。
		for i, orderID := range activeOrderIDs {
			placeholders[i] = "?"
			args = append(args, orderID)
		}
		query += ` AND order_id NOT IN (` + strings.Join(placeholders, ",") + `)`
	}
	// result、err 保存批量逻辑删除结果及错误。
	result, err := o.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	// deleted 保存本次批量逻辑删除的订单数量。
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(deleted), nil
}

// CountActiveByCookie 返回账号存活（未软删）订单数，供同步前记录缺失清理的完整性基线。
func (o *Orders) CountActiveByCookie(ctx context.Context, cookieID string) (int, error) {
	// total 保存账号存活订单数。
	var total int
	// err 保存账号存活订单统计查询错误。
	err := o.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM orders WHERE cookie_id=? AND deleted_at IS NULL`, cookieID).Scan(&total)
	return total, err
}
