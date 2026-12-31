package orders

import (
	"context"
	"errors"
	"strings"
)

// 以下常量是确认发货被拒绝时返回给调用方的稳定机器可读错误码。
const (
	// ConfirmShipmentCodeAlreadyShipped 表示订单已发货或已完成。
	ConfirmShipmentCodeAlreadyShipped = "order_already_shipped"
	// ConfirmShipmentCodeNotPending 表示订单不是已付款待发货状态。
	ConfirmShipmentCodeNotPending = "order_not_pending_shipment"
	// ConfirmShipmentCodeAmountInvalid 表示订单成交金额缺失或不是正数。
	ConfirmShipmentCodeAmountInvalid = "order_amount_invalid"
	// ConfirmShipmentCodeBargainNotReady 表示砍价订单尚未到达待发货阶段。
	ConfirmShipmentCodeBargainNotReady = "bargain_not_ready"
	// ConfirmShipmentCodeConsignDisabled 表示账号未开启自动确认发货。
	ConfirmShipmentCodeConsignDisabled = "auto_consign_disabled"
	// ConfirmShipmentCodeAccountDisabled 表示账号已停用。
	ConfirmShipmentCodeAccountDisabled = "account_disabled"
	// ConfirmShipmentCodeNeedsReview 表示上次确认结果无法确定，需要先人工核对。
	ConfirmShipmentCodeNeedsReview = "shipment_needs_review"
)

// ConfirmShipmentRejection 表示订单或账号条件不满足，确认发货没有登记。
type ConfirmShipmentRejection struct {
	// Code 是稳定的机器可读原因，取 ConfirmShipmentCode* 常量。
	Code string
	// Reason 是可直接展示给用户的中文说明。
	Reason string
}

// Error 返回可直接展示的中文原因。
func (e *ConfirmShipmentRejection) Error() string { return e.Reason }

// ConfirmShipmentRepository 定义确认发货所需的最小订单读取能力。
type ConfirmShipmentRepository interface {
	// ListOwnedIDs 返回用户拥有的账号标识。
	ListOwnedIDs(ctx context.Context, userID int64) ([]string, error)
	// GetOrder 读取订单。
	GetOrder(ctx context.Context, orderID string) (*Order, error)
}

// ConfirmShipmentRuntime 定义登记确认发货所需的自动化能力，由基础设施适配器实现。
type ConfirmShipmentRuntime interface {
	// AutomationReady 判断自动化中心是否已装配。
	AutomationReady() bool
	// RequestShipmentConfirm 校验并登记一次确认发货，不在调用内请求平台；条件不满足时返回 *ConfirmShipmentRejection。
	RequestShipmentConfirm(ctx context.Context, cookieID, orderID string) error
}

// ConfirmShipmentService 负责外部系统交付内容后的确认发货登记：校验订单归属后交给自动化中心排队执行。
type ConfirmShipmentService struct {
	// repository 提供订单与账号归属读取。
	repository ConfirmShipmentRepository
	// runtime 提供确认发货登记能力。
	runtime ConfirmShipmentRuntime
}

// NewConfirmShipmentService 创建交付后确认发货服务。
func NewConfirmShipmentService(repository ConfirmShipmentRepository, runtime ConfirmShipmentRuntime) *ConfirmShipmentService {
	return &ConfirmShipmentService{repository: repository, runtime: runtime}
}

// ConfirmShipment 为 userID 名下的 orderID 登记一次确认发货；订单不存在或越权返回 ErrNotFound。
// 返回 nil 只表示已登记，平台确认结果需要稍后查询订单状态。
func (s *ConfirmShipmentService) ConfirmShipment(ctx context.Context, userID int64, orderID string) error {
	if s == nil || s.repository == nil || s.runtime == nil {
		return errors.New("确认发货依赖未初始化")
	}
	orderID = strings.TrimSpace(orderID)
	if userID <= 0 || orderID == "" {
		return ErrNotFound
	}
	// order、err 保存订单读取结果；读取失败一律按不存在处理，避免泄露其他用户订单。
	order, err := s.repository.GetOrder(ctx, orderID)
	if err != nil || order == nil {
		return ErrNotFound
	}
	// owned、ownedErr 保存当前用户的账号标识与读取错误。
	owned, ownedErr := s.repository.ListOwnedIDs(ctx, userID)
	if ownedErr != nil {
		return ownedErr
	}
	if !containsOwnedCookieID(owned, order.CookieID) {
		return ErrNotFound
	}
	if !s.runtime.AutomationReady() {
		return errors.New("自动化中心未初始化")
	}
	return s.runtime.RequestShipmentConfirm(ctx, order.CookieID, orderID)
}
