package orders

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrReassignConflict 表示改挂因版本冲突、目标相同、商品不属于目标账号或并发竞争而拒绝。
	ErrReassignConflict = errors.New("订单无法改挂到目标账号")
	// ErrReassignNotConfirmed 表示请求未携带二次确认标记。
	ErrReassignNotConfirmed = errors.New("请确认后再改挂订单")
)

// ReassignRequest 描述人工改挂订单归属的输入。
type ReassignRequest struct {
	// UserID 是当前登录用户。
	UserID int64
	// OrderID 是待改挂的订单标识。
	OrderID string
	// TargetCookieID 是目标卖家账号标识（通常为当前筛选的本账号）。
	TargetCookieID string
	// ExpectedVersion 是前端看到的订单版本；为 0 时使用服务端刚读取的当前版本。
	ExpectedVersion int
	// Confirm 必须为 true，防止误触。
	Confirm bool
}

// ReassignResult 描述改挂成功后的结果。
type ReassignResult struct {
	// OrderID 是已改挂的订单标识。
	OrderID string
	// OldCookieID 是改挂前账号。
	OldCookieID string
	// NewCookieID 是改挂后账号。
	NewCookieID string
	// CardsAlreadyDelivered 表示改挂前已发卡，完整发货应禁用。
	CardsAlreadyDelivered bool
	// Message 是面向用户的说明。
	Message string
}

// ReassignRepository 定义人工改挂所需的最小持久化能力。
type ReassignRepository interface {
	// ListOwnedIDs 返回用户拥有的账号标识。
	ListOwnedIDs(ctx context.Context, userID int64) ([]string, error)
	// GetOrder 读取待改挂订单。
	GetOrder(ctx context.Context, orderID string) (*Order, error)
	// ItemExistsOnCookie 判断商品是否属于目标账号（含软删除）。
	ItemExistsOnCookie(ctx context.Context, cookieID, itemID string) (bool, error)
	// ManualReassignOwnership 执行改挂事务；expectedVersion 由服务层保证为正。
	ManualReassignOwnership(ctx context.Context, userID int64, orderID, targetCookieID string, expectedVersion int) (ReassignPersistenceResult, error)
}

// ReassignPersistenceResult 是仓储返回的改挂摘要。
type ReassignPersistenceResult struct {
	// OldCookieID 是改挂前账号。
	OldCookieID string
	// NewCookieID 是改挂后账号。
	NewCookieID string
	// CardsAlreadyDelivered 表示已有发卡痕迹。
	CardsAlreadyDelivered bool
}

// ReassignService 承载人工改挂的所有权与商品归属校验。
type ReassignService struct {
	// repository 保存改挂用例 Port。
	repository ReassignRepository
}

// NewReassignService 创建人工改挂应用服务。
func NewReassignService(repository ReassignRepository) *ReassignService {
	return &ReassignService{repository: repository}
}

// Reassign 在用户确认后把错绑订单改挂到目标账号；不发起任何平台请求。
func (s *ReassignService) Reassign(ctx context.Context, request ReassignRequest) (ReassignResult, error) {
	if s == nil || s.repository == nil {
		return ReassignResult{}, errors.New("订单改挂依赖未初始化")
	}
	if !request.Confirm {
		return ReassignResult{}, ErrReassignNotConfirmed
	}
	// orderID 是规范化后的订单标识。
	orderID := strings.TrimSpace(request.OrderID)
	// targetCookieID 是规范化后的目标卖家账号。
	targetCookieID := strings.TrimSpace(request.TargetCookieID)
	if orderID == "" || targetCookieID == "" {
		return ReassignResult{}, ErrReassignConflict
	}
	// ownedCookieIDs、listErr 保存用户账号集合。
	ownedCookieIDs, listErr := s.repository.ListOwnedIDs(ctx, request.UserID)
	if listErr != nil {
		return ReassignResult{}, listErr
	}
	if !containsOwnedCookieID(ownedCookieIDs, targetCookieID) {
		return ReassignResult{}, ErrForbidden
	}
	// order、getErr 保存待改挂订单。
	order, getErr := s.repository.GetOrder(ctx, orderID)
	if getErr != nil || order == nil {
		return ReassignResult{}, ErrNotFound
	}
	if !containsOwnedCookieID(ownedCookieIDs, order.CookieID) {
		return ReassignResult{}, ErrForbidden
	}
	if order.CookieID == targetCookieID {
		return ReassignResult{}, ErrReassignConflict
	}
	// expectedVersion 优先使用客户端版本；未提供时用刚读到的当前版本做 CAS。
	expectedVersion := request.ExpectedVersion
	if expectedVersion <= 0 {
		expectedVersion = order.Version
	}
	if expectedVersion <= 0 || order.Version != expectedVersion {
		return ReassignResult{}, ErrReassignConflict
	}
	if strings.TrimSpace(order.ItemID) == "" {
		return ReassignResult{}, ErrReassignConflict
	}
	// itemOwned、itemErr 保存商品是否属于目标账号。
	itemOwned, itemErr := s.repository.ItemExistsOnCookie(ctx, targetCookieID, order.ItemID)
	if itemErr != nil {
		return ReassignResult{}, itemErr
	}
	if !itemOwned {
		return ReassignResult{}, fmt.Errorf("%w: 目标账号下找不到该商品，请确认改挂到真正的卖家账号", ErrReassignConflict)
	}
	// persisted、persistErr 保存改挂事务结果。
	persisted, persistErr := s.repository.ManualReassignOwnership(ctx, request.UserID, orderID, targetCookieID, expectedVersion)
	if persistErr != nil {
		if errors.Is(persistErr, ErrForbidden) {
			return ReassignResult{}, ErrForbidden
		}
		if errors.Is(persistErr, ErrNotFound) {
			return ReassignResult{}, ErrNotFound
		}
		if errors.Is(persistErr, ErrReassignConflict) {
			return ReassignResult{}, ErrReassignConflict
		}
		return ReassignResult{}, fmt.Errorf("%w: %v", ErrReassignConflict, persistErr)
	}
	// message 是面向用户的结果说明。
	message := "订单已改挂到目标账号"
	if persisted.CardsAlreadyDelivered {
		message = "订单已改挂；该订单此前已发卡，完整发货已禁用，请仅确认平台发货状态"
	}
	return ReassignResult{
		OrderID:               orderID,
		OldCookieID:           persisted.OldCookieID,
		NewCookieID:           persisted.NewCookieID,
		CardsAlreadyDelivered: persisted.CardsAlreadyDelivered,
		Message:               message,
	}, nil
}
