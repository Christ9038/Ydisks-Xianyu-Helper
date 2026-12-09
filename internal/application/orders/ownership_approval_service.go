package orders

import (
	"context"
	"errors"
	"strings"
)

var (
	// ErrOwnershipApprovalSameAccount 表示确认的目标账号就是订单当前归属账号，无需改挂。
	ErrOwnershipApprovalSameAccount = errors.New("目标账号已是订单当前归属账号")
	// ErrOwnershipApprovalTargetForbidden 表示目标账号不存在或不属于当前用户。
	ErrOwnershipApprovalTargetForbidden = errors.New("目标账号不存在或无权操作")
)

// OwnershipApproval 是用户对错绑订单“改挂到真实卖家账号”的确认；不含凭证、收货信息或卡密。
type OwnershipApproval struct {
	// OrderID 是被确认改挂的平台订单号。
	OrderID string
	// TargetCookieID 是用户确认的真实卖家账号；只有该账号的一键同步会执行迁移。
	TargetCookieID string
	// ApprovedAt 是确认时间，Unix 秒。
	ApprovedAt int64
}

// OwnershipApprovalRepository 定义改挂确认用例所需的最小持久化能力，由基础设施适配器实现。
type OwnershipApprovalRepository interface {
	// SaveOwnershipApproval 记录 userID 对 orderID 改挂到 targetCookieID 的确认并覆盖旧确认；
	// 订单不存在或越权返回 ErrNotFound，目标账号越权返回 ErrOwnershipApprovalTargetForbidden，同账号返回 ErrOwnershipApprovalSameAccount。
	SaveOwnershipApproval(ctx context.Context, userID int64, orderID, targetCookieID string) (OwnershipApproval, error)
	// FindOwnershipApproval 读取 userID 名下 orderID 的确认，不存在时 found 为假。
	FindOwnershipApproval(ctx context.Context, userID int64, orderID string) (approval OwnershipApproval, found bool, err error)
	// DeleteOwnershipApproval 撤销 userID 名下 orderID 的确认，不存在时幂等成功。
	DeleteOwnershipApproval(ctx context.Context, userID int64, orderID string) error
	// FindOrderOwnership 读取含软删除行的非敏感归属；越权时 Owned 为假。
	FindOrderOwnership(ctx context.Context, userID int64, orderID string) (RefreshOwnership, error)
}

// OwnershipApprovalService 负责记录与撤销错绑订单的人工改挂确认；只写数据库，不请求平台。
// 实际迁移由目标账号的一键同步在平台已售列表确认归属后执行（见 RefreshService.persistSoldSnapshot）。
type OwnershipApprovalService struct {
	// repository 保存确认读写与订单归属查询能力。
	repository OwnershipApprovalRepository
}

// NewOwnershipApprovalService 使用 repository 创建改挂确认服务。
func NewOwnershipApprovalService(repository OwnershipApprovalRepository) *OwnershipApprovalService {
	return &OwnershipApprovalService{repository: repository}
}

// Approve 记录 userID 对 orderID 改挂到 targetCookieID 的确认；参数为空返回 ErrNotFound，返回保存后的确认。
func (s *OwnershipApprovalService) Approve(ctx context.Context, userID int64, orderID, targetCookieID string) (OwnershipApproval, error) {
	if s == nil || s.repository == nil {
		return OwnershipApproval{}, errors.New("改挂确认依赖未初始化")
	}
	orderID, targetCookieID = strings.TrimSpace(orderID), strings.TrimSpace(targetCookieID)
	if userID <= 0 || orderID == "" {
		return OwnershipApproval{}, ErrNotFound
	}
	if targetCookieID == "" {
		return OwnershipApproval{}, ErrOwnershipApprovalTargetForbidden
	}
	return s.repository.SaveOwnershipApproval(ctx, userID, orderID, targetCookieID)
}

// Revoke 撤销 userID 对 orderID 的改挂确认；订单不存在或不属于 userID 返回 ErrNotFound，没有确认时幂等成功。
func (s *OwnershipApprovalService) Revoke(ctx context.Context, userID int64, orderID string) error {
	if s == nil || s.repository == nil {
		return errors.New("改挂确认依赖未初始化")
	}
	orderID = strings.TrimSpace(orderID)
	if userID <= 0 || orderID == "" {
		return ErrNotFound
	}
	// ownership、err 保存订单归属，用于区分不存在的订单与无确认的订单。
	ownership, err := s.repository.FindOrderOwnership(ctx, userID, orderID)
	if err != nil {
		return err
	}
	if !ownership.Owned {
		return ErrNotFound
	}
	return s.repository.DeleteOwnershipApproval(ctx, userID, orderID)
}

// Get 读取 userID 名下 orderID 的确认，供订单详情展示；不存在时 found 为假。
func (s *OwnershipApprovalService) Get(ctx context.Context, userID int64, orderID string) (OwnershipApproval, bool, error) {
	if s == nil || s.repository == nil {
		return OwnershipApproval{}, false, errors.New("改挂确认依赖未初始化")
	}
	return s.repository.FindOwnershipApproval(ctx, userID, strings.TrimSpace(orderID))
}
