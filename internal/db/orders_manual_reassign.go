package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// ManualReassignResult 是人工改挂事务的结果摘要，不含凭证或卡密明文。
type ManualReassignResult struct {
	// OldCookieID 是改挂前的账号标识。
	OldCookieID string
	// NewCookieID 是改挂后的账号标识。
	NewCookieID string
	// CardsAlreadyDelivered 表示改挂前已存在发卡/发货运行痕迹，完整发货必须禁用。
	CardsAlreadyDelivered bool
	// NewVersion 是改挂成功后的订单乐观锁版本。
	NewVersion int
}

// HasOrderDeliveryTrace 判断订单是否在任意账号下留有发卡/发货执行痕迹。
// 按 order_id 全局检查守卫、运行与售出台账，避免改挂后因 cookie_id 变化漏判。
func (o *Orders) HasOrderDeliveryTrace(ctx context.Context, orderID string) (bool, error) {
	// normalizedOrderID 是规范化后的订单号。
	normalizedOrderID := strings.TrimSpace(orderID)
	if o == nil || o.DB == nil || normalizedOrderID == "" {
		return false, nil
	}
	// marker 保存是否存在履约痕迹。
	var marker int
	// err 保存痕迹查询错误。
	err := o.DB.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM order_automation_guards WHERE order_id=?) OR
		EXISTS(SELECT 1 FROM automation_runs WHERE order_id=?) OR
		EXISTS(SELECT 1 FROM card_sale_records WHERE order_id=?)`,
		normalizedOrderID, normalizedOrderID, normalizedOrderID).Scan(&marker)
	if err != nil {
		return false, err
	}
	return marker != 0, nil
}

// ManualReassignOwnership 在用户确认后把订单归属从旧账号改挂到同管理员的目标账号。
// 与自动 RecoverSoldOwnership 不同：不要求 buyer_id==旧 cookie，也不因已有运行痕迹拒绝；
// 若已有发卡痕迹，会把运行/台账迁到目标账号并写入守卫，阻止再次完整发货。
func (o *Orders) ManualReassignOwnership(ctx context.Context, userID int64, orderID, targetCookieID string, expectedVersion int) (ManualReassignResult, error) {
	// result 保存改挂摘要。
	var result ManualReassignResult
	if o == nil || o.DB == nil || userID <= 0 {
		return result, ErrForbidden
	}
	// normalizedOrderID 是规范化后的订单号。
	normalizedOrderID := strings.TrimSpace(orderID)
	// normalizedTarget 是规范化后的目标卖家账号。
	normalizedTarget := strings.TrimSpace(targetCookieID)
	if normalizedOrderID == "" || normalizedTarget == "" || expectedVersion <= 0 {
		return result, ErrOrderConflict
	}
	// ownership、findErr 保存含软删除行的归属快照。
	ownership, findErr := o.FindOwnership(ctx, userID, normalizedOrderID)
	if findErr != nil {
		return result, findErr
	}
	if !ownership.Owned {
		return result, ErrForbidden
	}
	if ownership.CookieID == "" || ownership.CookieID == normalizedTarget {
		return result, ErrOrderConflict
	}
	if ownership.Version != expectedVersion {
		return result, ErrOrderConflict
	}
	result.OldCookieID = ownership.CookieID
	result.NewCookieID = normalizedTarget

	// transaction、beginErr 开启串行化事务，事务内只做数据库 I/O。
	transaction, beginErr := o.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if beginErr != nil {
		return result, beginErr
	}
	defer transaction.Rollback()
	// lockErr 是按 ID 顺序锁定买卖账号时的错误。
	if lockErr := o.lockRecoveryAccounts(ctx, transaction, userID, ownership.CookieID, normalizedTarget); lockErr != nil {
		return result, lockErr
	}

	// delivered 保存改挂前是否已有履约痕迹。
	var delivered int
	// traceErr 是履约痕迹查询错误。
	if traceErr := transaction.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM order_automation_guards WHERE order_id=?) OR
		EXISTS(SELECT 1 FROM automation_runs WHERE order_id=?) OR
		EXISTS(SELECT 1 FROM card_sale_records WHERE order_id=?)`,
		normalizedOrderID, normalizedOrderID, normalizedOrderID).Scan(&delivered); traceErr != nil {
		return result, traceErr
	}
	result.CardsAlreadyDelivered = delivered != 0

	// casResult、casErr 以旧归属与版本占有订单行。
	casResult, casErr := transaction.ExecContext(ctx, `UPDATE orders SET version=version+1
		WHERE order_id=? AND cookie_id=? AND version=? AND (CASE WHEN deleted_at IS NOT NULL THEN 1 ELSE 0 END)=?`,
		normalizedOrderID, ownership.CookieID, expectedVersion, boolToInt(ownership.Deleted))
	if casErr != nil {
		return result, casErr
	}
	// affected、affectedErr 保存 CAS 影响行数。
	affected, affectedErr := casResult.RowsAffected()
	if affectedErr != nil {
		return result, affectedErr
	}
	if affected != 1 {
		return result, ErrOrderConflict
	}

	// audit 保存改挂前非敏感上下文。
	audit := orderOwnershipAudit{Ownership: ownership}
	// deletedAt、createdAt、updatedAt 以可空时间扫描三方言列。
	var deletedAt, createdAt, updatedAt sql.NullString
	// shipped、reviewCount 仅用于审计，不阻断人工改挂。
	var shipped, reviewCount int
	// reviewAt 是上次求评价时间的审计字段。
	var reviewAt string
	// scanErr 是改挂前订单审计字段扫描错误。
	if scanErr := transaction.QueryRowContext(ctx, `SELECT COALESCE(order_status,''),COALESCE(chat_id,''),
		COALESCE(paid_at,''),COALESCE(shipped_at,''),COALESCE(completed_at,''),COALESCE(buyer_reviewed_at,''),
		deleted_at,COALESCE(system_shipped,0),review_request_count,COALESCE(last_review_request_at,''),
		COALESCE(amount,''),COALESCE(quantity,''),COALESCE(spec_name,''),COALESCE(spec_value,''),COALESCE(is_bargain,0),created_at,updated_at
		FROM orders WHERE order_id=?`, normalizedOrderID).Scan(&audit.Status, &audit.ChatID, &audit.PaidAt, &audit.ShippedAt,
		&audit.CompletedAt, &audit.BuyerReviewedAt, &deletedAt, &shipped, &reviewCount, &reviewAt,
		&audit.Amount, &audit.Quantity, &audit.SpecName, &audit.SpecValue, &audit.IsBargain, &createdAt, &updatedAt); scanErr != nil {
		return result, scanErr
	}
	audit.DeletedAt = deletedAt.String
	audit.CreatedAt, audit.UpdatedAt = createdAt.String, updatedAt.String
	// oldFields、marshalErr 序列化审计 JSON。
	oldFields, marshalErr := json.Marshal(audit)
	if marshalErr != nil {
		return result, marshalErr
	}
	// auditErr 是写入归属修复审计失败原因。
	if _, auditErr := transaction.ExecContext(ctx, `INSERT INTO order_ownership_repairs
		(order_id,user_id,old_cookie_id,new_cookie_id,old_version,old_fields_json) VALUES(?,?,?,?,?,?)`,
		normalizedOrderID, userID, ownership.CookieID, normalizedTarget, expectedVersion, string(oldFields)); auditErr != nil {
		return result, auditErr
	}

	// 切换归属并清空买家侧会话标识；保留金额、规格与阶段事实，避免误清已发货状态。
	// switchErr 是归属切换更新失败原因。
	if _, switchErr := transaction.ExecContext(ctx, `UPDATE orders SET cookie_id=?,chat_id=''
		WHERE order_id=? AND cookie_id=? AND version=?`,
		normalizedTarget, normalizedOrderID, ownership.CookieID, expectedVersion+1); switchErr != nil {
		return result, switchErr
	}

	// 把旧账号上的运行与台账迁到目标账号，避免改挂后“已发卡密”查不到、完整发货误判为未发。
	// runMoveErr 是自动化运行迁移失败原因。
	if _, runMoveErr := transaction.ExecContext(ctx, `UPDATE automation_runs SET cookie_id=? WHERE order_id=? AND cookie_id=?`,
		normalizedTarget, normalizedOrderID, ownership.CookieID); runMoveErr != nil {
		return result, runMoveErr
	}
	// saleMoveErr 是卡密售出台账迁移失败原因。
	if _, saleMoveErr := transaction.ExecContext(ctx, `UPDATE card_sale_records SET cookie_id=? WHERE order_id=? AND cookie_id=?`,
		normalizedTarget, normalizedOrderID, ownership.CookieID); saleMoveErr != nil {
		return result, saleMoveErr
	}
	// 仅在已有发卡痕迹时写入守卫，防止改挂后完整发货再次领卡；未发货订单不得因此被误拦。
	if result.CardsAlreadyDelivered {
		// guardSQL 按 order_id+cookie_id 幂等写入执行守卫。
		guardSQL := dialectInsertIgnorePrefix(o.Dialect) + ` INTO order_automation_guards(order_id,cookie_id) VALUES(?,?)` +
			dialectInsertIgnore(o.Dialect, []string{"order_id", "cookie_id"})
		// guardErr 是目标账号守卫写入失败原因。
		if _, guardErr := transaction.ExecContext(ctx, guardSQL, normalizedOrderID, normalizedTarget); guardErr != nil {
			return result, guardErr
		}
		// oldGuardErr 是旧账号守卫写入失败原因。
		if _, oldGuardErr := transaction.ExecContext(ctx, guardSQL, normalizedOrderID, ownership.CookieID); oldGuardErr != nil {
			return result, oldGuardErr
		}
	}

	// commitErr 是改挂事务提交失败原因。
	if commitErr := transaction.Commit(); commitErr != nil {
		return result, commitErr
	}
	result.NewVersion = expectedVersion + 1
	return result, nil
}
