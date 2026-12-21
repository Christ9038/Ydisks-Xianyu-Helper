package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrOwnershipApprovalStale 表示人工改挂确认已不再匹配订单当前归属或版本，必须重新确认，不能沿用旧确认迁移。
var ErrOwnershipApprovalStale = errors.New("改挂确认已失效，请在订单详情重新确认")

// ErrOwnershipApprovalSameAccount 表示确认的目标账号就是订单当前归属账号，无需改挂。
var ErrOwnershipApprovalSameAccount = errors.New("目标账号已是订单当前归属账号")

// manualRepairCanceledReason 是人工确认改挂后旧归属账号残留运行被停用时记录的原因。
const manualRepairCanceledReason = "订单已人工确认改挂到卖家账号，原账号的运行已停用"

// OwnershipApproval 是用户对错绑订单“改挂到目标账号”的确认，不包含凭证、收货信息或发货卡密。
type OwnershipApproval struct {
	// OrderID 是被确认改挂的平台订单号。
	OrderID string
	// TargetCookieID 是确认的真实卖家账号；只有该账号的已售同步才会消费这条确认。
	TargetCookieID string
	// ExpectedCookieID 是确认时订单的旧归属账号，迁移时必须仍然一致。
	ExpectedCookieID string
	// ExpectedVersion 是确认时订单的乐观锁版本，订单之后被改写过则确认失效。
	ExpectedVersion int
	// ApprovedAt 是确认时间，Unix 秒。
	ApprovedAt int64
}

// SaveOwnershipApproval 为 userID 记录 orderID 应改挂到 targetCookieID 的确认，重复确认覆盖旧记录；只写数据库，不请求平台。
// ctx 控制读写；订单不存在或不属于 userID 返回 ErrNotFound，目标账号不属于 userID 返回 ErrForbidden，
// 目标就是当前归属账号返回 ErrOwnershipApprovalSameAccount。返回保存后的确认快照。
func (o *Orders) SaveOwnershipApproval(ctx context.Context, userID int64, orderID, targetCookieID string) (OwnershipApproval, error) {
	orderID, targetCookieID = strings.TrimSpace(orderID), strings.TrimSpace(targetCookieID)
	if userID <= 0 || orderID == "" || targetCookieID == "" {
		return OwnershipApproval{}, ErrNotFound
	}
	// ownership、err 保存按用户权限投影的订单归属快照，越权时 Owned 为假。
	ownership, err := o.FindOwnership(ctx, userID, orderID)
	if err != nil {
		return OwnershipApproval{}, err
	}
	if !ownership.Owned {
		return OwnershipApproval{}, ErrNotFound
	}
	if ownership.CookieID == targetCookieID {
		return OwnershipApproval{}, ErrOwnershipApprovalSameAccount
	}
	// owned 统计目标账号是否属于当前用户，不读取 Cookie 或元数据。
	var owned int
	if // err 保存目标账号归属查询错误。
	err := o.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM cookies WHERE id=? AND user_id=?`, targetCookieID, userID).Scan(&owned); err != nil {
		return OwnershipApproval{}, err
	}
	if owned != 1 {
		return OwnershipApproval{}, ErrForbidden
	}
	// approval 是本次写入的确认，绑定确认时的旧归属与版本。
	approval := OwnershipApproval{OrderID: orderID, TargetCookieID: targetCookieID, ExpectedCookieID: ownership.CookieID,
		ExpectedVersion: ownership.Version, ApprovedAt: time.Now().Unix()}
	// transaction、err 保存覆盖写入事务；先删后插在三种方言下语义一致。
	transaction, err := o.DB.BeginTx(ctx, nil)
	if err != nil {
		return OwnershipApproval{}, err
	}
	defer transaction.Rollback()
	if // err 保存旧确认删除错误。
	_, err := transaction.ExecContext(ctx, `DELETE FROM order_ownership_approvals WHERE order_id=?`, orderID); err != nil {
		return OwnershipApproval{}, err
	}
	if // err 保存新确认写入错误。
	_, err := transaction.ExecContext(ctx, `INSERT INTO order_ownership_approvals
		(order_id,user_id,target_cookie_id,expected_cookie_id,expected_version,approved_at) VALUES(?,?,?,?,?,?)`,
		approval.OrderID, userID, approval.TargetCookieID, approval.ExpectedCookieID, approval.ExpectedVersion, approval.ApprovedAt); err != nil {
		return OwnershipApproval{}, err
	}
	return approval, transaction.Commit()
}

// GetOwnershipApproval 读取 userID 名下 orderID 的改挂确认；ctx 控制读取。
// 返回确认快照、是否存在与查询错误；其他用户的确认对调用方不可见。
func (o *Orders) GetOwnershipApproval(ctx context.Context, userID int64, orderID string) (OwnershipApproval, bool, error) {
	// approval 保存查询到的确认。
	approval := OwnershipApproval{OrderID: orderID}
	// err 保存单行查询错误，缺失行转换为 found=false。
	err := o.DB.QueryRowContext(ctx, `SELECT target_cookie_id,expected_cookie_id,expected_version,approved_at
		FROM order_ownership_approvals WHERE order_id=? AND user_id=?`, orderID, userID).
		Scan(&approval.TargetCookieID, &approval.ExpectedCookieID, &approval.ExpectedVersion, &approval.ApprovedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OwnershipApproval{}, false, nil
	}
	if err != nil {
		return OwnershipApproval{}, false, err
	}
	return approval, true, nil
}

// DeleteOwnershipApproval 撤销 userID 名下 orderID 的改挂确认；ctx 控制写入，不存在时幂等成功。
func (o *Orders) DeleteOwnershipApproval(ctx context.Context, userID int64, orderID string) error {
	// err 保存删除错误。
	_, err := o.DB.ExecContext(ctx, `DELETE FROM order_ownership_approvals WHERE order_id=? AND user_id=?`, orderID, userID)
	return err
}

// RecoverApprovedOwnership 在 o 中按用户确认把 expected 订单原子改挂到 cookieID；options 必须来自 cookieID 实际已售会话。
// 与 RecoverSoldOwnership 不同，旧账号不必是平台买家，旧账号的运行、守卫、system_shipped 与求评价计数作为历史保留：
// system_shipped 继续阻止新账号重复自动发货，chat_id 清空避免新账号在旧会话发消息。仍然拒绝：未解决的补偿记录，
// 以及新账号自己对该订单的运行、守卫或待执行任务。确认缺失、目标不符或旧归属/版本已变化返回 ErrOwnershipApprovalStale。
// 不执行任何网络或外部动作；任一错误全部回滚。
func (o *Orders) RecoverApprovedOwnership(ctx context.Context, userID int64, cookieID string, expected OrderOwnership, options OrderUpsertOpts) error {
	if !expected.Owned || userID <= 0 {
		return ErrForbidden
	}
	// itemID 是卖家已售列表给出的商品号。
	itemID := strings.TrimSpace(options.ItemID)
	if expected.OrderID == "" || expected.CookieID == "" || itemID == "" || expected.Version <= 0 ||
		strings.TrimSpace(cookieID) == "" || cookieID == expected.CookieID ||
		(options.CookieID != "" && options.CookieID != cookieID) {
		return ErrOrderConflict
	}
	if options.ChatID != "" || options.SystemShipped != nil {
		return ErrOrderRecoveryUnsafe
	}
	options.CookieID = cookieID
	// transaction、err 保存串行化事务和开启失败；事务内只进行数据库 I/O。
	transaction, err := o.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if // err 保存两个账号归属复核及行锁错误。
	err := o.lockRecoveryAccounts(ctx, transaction, userID, expected.CookieID, cookieID); err != nil {
		return err
	}
	// approval、err 保存事务内读取的确认；必须与本次目标账号及旧快照完全一致。
	approval, err := readApprovalForUpdate(ctx, transaction, o.Dialect, userID, expected.OrderID)
	if err != nil {
		return err
	}
	if approval.TargetCookieID != cookieID || approval.ExpectedCookieID != expected.CookieID || approval.ExpectedVersion != expected.Version {
		return ErrOwnershipApprovalStale
	}
	// result、err 保存旧归属与版本匹配时的 CAS 占有结果。
	result, err := transaction.ExecContext(ctx, `UPDATE orders SET version=version+1 WHERE order_id=? AND cookie_id=? AND version=?`,
		expected.OrderID, expected.CookieID, expected.Version)
	if err != nil {
		return err
	}
	// affected、err 保存 CAS 行数；零行表示确认后订单已被改写。
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return ErrOwnershipApprovalStale
	}
	// audit、err 保存行锁保护下的旧上下文；发送痕迹在人工确认路径中保留，不作为拒绝条件。
	audit, _, err := readOwnershipAudit(ctx, transaction, expected)
	if err != nil {
		return err
	}
	audit.ApprovedAt = approval.ApprovedAt
	if // err 保存补偿记录与新账号痕迹检查结果。
	err := checkApprovedRecoveryConflicts(ctx, transaction, o.Dialect, expected.OrderID, cookieID); err != nil {
		return err
	}
	if // err 保存旧账号残留运行的停用错误。
	err := o.cancelOldOwnerRuns(ctx, transaction, expected.OrderID, expected.CookieID, manualRepairCanceledReason); err != nil {
		return err
	}
	// oldFields、err 序列化具名审计模型；此模型没有账号秘密或任务载荷字段。
	oldFields, err := json.Marshal(audit)
	if err != nil {
		return err
	}
	if // err 保存审计写入失败。
	_, err := transaction.ExecContext(ctx, `INSERT INTO order_ownership_repairs
		(order_id,user_id,old_cookie_id,new_cookie_id,old_version,old_fields_json,repair_kind) VALUES(?,?,?,?,?,?,'manual_approved')`,
		expected.OrderID, userID, expected.CookieID, cookieID, expected.Version, string(oldFields)); err != nil {
		return err
	}
	if // err 保存归属切换错误；保留 system_shipped、时间戳与求评价计数，只清空旧账号会话。
	_, err := transaction.ExecContext(ctx, `UPDATE orders SET cookie_id=?,chat_id='' WHERE order_id=? AND cookie_id=? AND version=?`,
		cookieID, expected.OrderID, expected.CookieID, expected.Version+1); err != nil {
		return err
	}
	if // err 保存卖家事实合并错误。
	_, err := upsertOrder(ctx, transaction, o.Dialect, expected.OrderID, options); err != nil {
		return err
	}
	if // err 保存确认消费错误；确认只能使用一次。
	_, err := transaction.ExecContext(ctx, `DELETE FROM order_ownership_approvals WHERE order_id=?`, expected.OrderID); err != nil {
		return err
	}
	return transaction.Commit()
}

// readApprovalForUpdate 在 transaction 中读取并锁定 userID 名下 orderID 的确认；dialect 决定是否加行锁，ctx 控制读取。
// 不存在返回 ErrOwnershipApprovalStale（确认已被撤销或消费）。
func readApprovalForUpdate(ctx context.Context, transaction *sql.Tx, dialect Dialect, userID int64, orderID string) (OwnershipApproval, error) {
	// query 读取确认；行锁方言锁定到提交，防止并发撤销后仍被消费。
	query := `SELECT target_cookie_id,expected_cookie_id,expected_version,approved_at FROM order_ownership_approvals WHERE order_id=? AND user_id=?`
	if dialect != DialectSQLite {
		query += ` FOR UPDATE`
	}
	// approval 保存读取到的确认。
	approval := OwnershipApproval{OrderID: orderID}
	// err 保存查询错误，缺失行视为确认已失效。
	err := transaction.QueryRowContext(ctx, query, orderID, userID).
		Scan(&approval.TargetCookieID, &approval.ExpectedCookieID, &approval.ExpectedVersion, &approval.ApprovedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return OwnershipApproval{}, ErrOwnershipApprovalStale
	}
	return approval, err
}

// checkApprovedRecoveryConflicts 在 transaction 中检查人工确认迁移仍不能放行的情况；ctx 控制读取，dialect 决定行锁。
// 未解决的补偿记录、新账号 newCookieID 自己对 orderID 的运行或守卫、以及引用该订单的新账号待执行任务均返回 ErrOrderRecoveryUnsafe。
func checkApprovedRecoveryConflicts(ctx context.Context, transaction *sql.Tx, dialect Dialect, orderID, newCookieID string) error {
	// unsafe 表示存在必须人工处理的补偿或新账号已有执行痕迹。
	var unsafe bool
	if // err 保存存在性检查错误，不读取发货凭据或外部动作载荷。
	err := transaction.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM order_reconciliations WHERE order_id=? AND status<>'resolved') OR
		EXISTS(SELECT 1 FROM automation_runs WHERE order_id=? AND cookie_id=?) OR
		EXISTS(SELECT 1 FROM order_automation_guards WHERE order_id=? AND cookie_id=?)`,
		orderID, orderID, newCookieID, orderID, newCookieID).Scan(&unsafe); err != nil {
		return err
	}
	if unsafe {
		return ErrOrderRecoveryUnsafe
	}
	return checkSellerPendingTasks(ctx, transaction, dialect, orderID, newCookieID)
}
