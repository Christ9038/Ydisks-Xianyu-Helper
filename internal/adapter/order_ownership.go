package adapter

import (
	"context"
	"errors"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/db"
)

// FindOrderOwnership 为 userID 查询 orderID 的非敏感归属，包括软删除记录；跨用户结果不会暴露旧账号身份。
func (r OrderRepository) FindOrderOwnership(ctx context.Context, userID int64, orderID string) (orderapp.RefreshOwnership, error) {
	// snapshot、err 保存数据库的最小归属视图与错误，不读取凭证或地址。
	snapshot, err := r.store.Orders.FindOwnership(ctx, userID, orderID)
	if err != nil {
		return orderapp.RefreshOwnership{}, NormalizeOrderError(err)
	}
	return orderapp.RefreshOwnership{OrderID: snapshot.OrderID, CookieID: snapshot.CookieID, ItemID: snapshot.ItemID, BuyerID: snapshot.BuyerID,
		Version: snapshot.Version, Deleted: snapshot.Deleted, Owned: snapshot.Owned}, nil
}

// RecoverSoldOwnership 将应用层已授权的 expected 归属修正转换为数据库原子事务；options 只包含已售平台事实。
// userID 与 cookieID 必须在事务内再次复核，已知副作用与并发冲突转换为可展示的恢复拒绝，其他错误原样返回。
func (r OrderRepository) RecoverSoldOwnership(ctx context.Context, userID int64, cookieID string, expected orderapp.RefreshOwnership, options orderapp.UpsertOptions) error {
	// err 保存数据库原子修复结果，数据库错误不会被伪装为普通成功。
	err := r.store.Orders.RecoverSoldOwnership(ctx, userID, cookieID, dbOwnership(expected), dbSoldUpsertOptions(cookieID, options))
	if errors.Is(err, db.ErrOrderRecoveryUnsafe) || errors.Is(err, db.ErrOrderConflict) {
		return orderapp.ErrSoldRecoveryUnsafe
	}
	return NormalizeOrderError(err)
}

// orderOwnershipApproval 把数据库确认转换为应用层模型，不暴露旧归属与版本等内部校验字段。
func orderOwnershipApproval(approval db.OwnershipApproval) orderapp.OwnershipApproval {
	return orderapp.OwnershipApproval{OrderID: approval.OrderID, TargetCookieID: approval.TargetCookieID, ApprovedAt: approval.ApprovedAt}
}

// SaveOwnershipApproval 记录 userID 对 orderID 改挂到 targetCookieID 的确认；数据库哨兵错误转换为应用层错误。
func (r OrderRepository) SaveOwnershipApproval(ctx context.Context, userID int64, orderID, targetCookieID string) (orderapp.OwnershipApproval, error) {
	// approval、err 保存写入后的确认与错误。
	approval, err := r.store.Orders.SaveOwnershipApproval(ctx, userID, orderID, targetCookieID)
	switch {
	case errors.Is(err, db.ErrOwnershipApprovalSameAccount):
		return orderapp.OwnershipApproval{}, orderapp.ErrOwnershipApprovalSameAccount
	case errors.Is(err, db.ErrForbidden):
		return orderapp.OwnershipApproval{}, orderapp.ErrOwnershipApprovalTargetForbidden
	case err != nil:
		return orderapp.OwnershipApproval{}, NormalizeOrderError(err)
	}
	return orderOwnershipApproval(approval), nil
}

// FindOwnershipApproval 读取 userID 名下 orderID 的确认；不存在时 found 为假。
func (r OrderRepository) FindOwnershipApproval(ctx context.Context, userID int64, orderID string) (orderapp.OwnershipApproval, bool, error) {
	// approval、found、err 保存数据库确认、存在标记与错误。
	approval, found, err := r.store.Orders.GetOwnershipApproval(ctx, userID, orderID)
	if err != nil || !found {
		return orderapp.OwnershipApproval{}, false, err
	}
	return orderOwnershipApproval(approval), true, nil
}

// DeleteOwnershipApproval 撤销 userID 名下 orderID 的确认，不存在时幂等成功。
func (r OrderRepository) DeleteOwnershipApproval(ctx context.Context, userID int64, orderID string) error {
	return r.store.Orders.DeleteOwnershipApproval(ctx, userID, orderID)
}

// RecoverApprovedOwnership 按人工确认把 expected 订单改挂到 cookieID；确认失效转换为 ErrOwnershipApprovalStale，
// 仍不可迁移（补偿未完成、目标账号已有痕迹或快照冲突）转换为 ErrSoldRecoveryUnsafe，其他错误原样返回。
func (r OrderRepository) RecoverApprovedOwnership(ctx context.Context, userID int64, cookieID string, expected orderapp.RefreshOwnership, options orderapp.UpsertOptions) error {
	// err 保存数据库原子迁移结果。
	err := r.store.Orders.RecoverApprovedOwnership(ctx, userID, cookieID, dbOwnership(expected), dbSoldUpsertOptions(cookieID, options))
	switch {
	case errors.Is(err, db.ErrOwnershipApprovalStale):
		return orderapp.ErrOwnershipApprovalStale
	case errors.Is(err, db.ErrOrderRecoveryUnsafe) || errors.Is(err, db.ErrOrderConflict):
		return orderapp.ErrSoldRecoveryUnsafe
	}
	return NormalizeOrderError(err)
}

// CountOrderSaleRecords 统计 userID 名下 orderID 已发出的卡密台账条数，不限发出账号。
func (r OrderRepository) CountOrderSaleRecords(ctx context.Context, userID int64, orderID string) (int, error) {
	return r.store.Cards.CountSaleRecordsByOrder(ctx, userID, orderID)
}

// dbOwnership 把应用层归属快照转换为数据库模型。
func dbOwnership(expected orderapp.RefreshOwnership) db.OrderOwnership {
	return db.OrderOwnership{OrderID: expected.OrderID, CookieID: expected.CookieID, ItemID: expected.ItemID, BuyerID: expected.BuyerID,
		Version: expected.Version, Deleted: expected.Deleted, Owned: expected.Owned}
}

// dbSoldUpsertOptions 把应用层已售事实转换为写入 cookieID 的数据库选项，不携带会话或发货状态。
func dbSoldUpsertOptions(cookieID string, options orderapp.UpsertOptions) db.OrderUpsertOpts {
	return db.OrderUpsertOpts{CookieID: cookieID, ItemID: options.ItemID, BuyerID: options.BuyerID, CreatedAt: options.CreatedAt, CompletedAt: options.CompletedAt,
		OrderStatus: options.OrderStatus, Quantity: options.Quantity, Amount: options.Amount, ReceiverName: options.ReceiverName,
		ReceiverPhone: options.ReceiverPhone, ReceiverAddr: options.ReceiverAddress, ReceiverCity: options.ReceiverCity, IsBargain: options.IsBargain,
		PlatformSnapshot: options.PlatformSnapshot, HasRefund: options.HasRefund, RefundedCents: options.RefundedCents, RefundAmountRead: options.RefundAmountRead}
}
