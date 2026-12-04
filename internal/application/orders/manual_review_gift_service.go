package orders

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrReviewGiftUnavailable 表示自动化中心未装配，无法补发评价赠品。
	ErrReviewGiftUnavailable = errors.New("自动化中心未初始化，无法补发评价赠品")
	// ErrReviewGiftRejected 表示评价赠品补发被业务规则拒绝；错误文本携带不含凭证的原因。
	ErrReviewGiftRejected = errors.New("评价赠品补发失败")
)

// ManualReviewGiftRequest 描述单个订单评价赠品补发用例的输入。
type ManualReviewGiftRequest struct {
	// UserID 是当前登录用户标识，用于订单所属账号的所有权校验。
	UserID int64
	// OrderID 是待补发评价赠品的闲鱼订单标识。
	OrderID string
}

// ManualReviewGiftResult 描述评价赠品补发成功后的结果。
type ManualReviewGiftResult struct {
	// OrderID 是已处理的订单标识。
	OrderID string
	// SentCount 是本次实际发送给买家的消息数量。
	SentCount int
	// Status 是结果状态：succeeded 表示补发完成。
	Status string
	// Message 是面向用户的结果说明。
	Message string
}

// ManualReviewGiftRepository 定义评价赠品补发用例所需的最小订单持久化能力。
type ManualReviewGiftRepository interface {
	// ListOwnedIDs 返回用户拥有的账号标识。
	ListOwnedIDs(ctx context.Context, userID int64) ([]string, error)
	// GetOrder 读取待补发订单。
	GetOrder(ctx context.Context, orderID string) (*Order, error)
}

// ManualReviewGiftRuntime 定义评价赠品补发访问自动化运行时的最小 Port。
type ManualReviewGiftRuntime interface {
	// AutomationReady 判断完整发货与评价赠品自动化依赖是否已装配。
	AutomationReady() bool
	// ManualReviewGift 执行评价赠品补发并返回实际发送数量。
	ManualReviewGift(ctx context.Context, order *Order) (int, error)
}

// ManualReviewGiftService 承载评价赠品补发的所有权和自动化编排规则。
type ManualReviewGiftService struct {
	// repository 保存补发用例所需的订单 Port。
	repository ManualReviewGiftRepository
	// runtime 保存补发用例所需的自动化运行时 Port。
	runtime ManualReviewGiftRuntime
}

// NewManualReviewGiftService 创建评价赠品补发应用服务；依赖在调用时校验，缺失时返回错误而不是 panic。
func NewManualReviewGiftService(repository ManualReviewGiftRepository, runtime ManualReviewGiftRuntime) *ManualReviewGiftService {
	return &ManualReviewGiftService{repository: repository, runtime: runtime}
}

// ManualReviewGift 校验订单归属后调用自动化中心补发评价赠品；不发起平台评价接口，仅按本地规则发卡或发模板。
func (s *ManualReviewGiftService) ManualReviewGift(ctx context.Context, request ManualReviewGiftRequest) (ManualReviewGiftResult, error) {
	if s == nil || s.repository == nil || s.runtime == nil {
		return ManualReviewGiftResult{}, errors.New("评价赠品补发依赖未初始化")
	}
	// orderID 是去除空白后的订单标识。
	orderID := strings.TrimSpace(request.OrderID)
	if orderID == "" {
		return ManualReviewGiftResult{}, ErrNotFound
	}
	// ownedCookieIDs 是当前用户可操作的账号标识集合。
	ownedCookieIDs, err := s.repository.ListOwnedIDs(ctx, request.UserID)
	if err != nil {
		return ManualReviewGiftResult{}, err
	}
	// order、getErr 是订单读取结果；读取失败与不存在统一视为不存在，避免暴露存储细节。
	order, getErr := s.repository.GetOrder(ctx, orderID)
	if getErr != nil || order == nil {
		return ManualReviewGiftResult{}, ErrNotFound
	}
	if !containsOwnedCookieID(ownedCookieIDs, order.CookieID) {
		return ManualReviewGiftResult{}, ErrForbidden
	}
	if !s.runtime.AutomationReady() {
		return ManualReviewGiftResult{}, ErrReviewGiftUnavailable
	}
	// sent、giftErr 保存自动化中心返回的发送数量和失败原因。
	sent, giftErr := s.runtime.ManualReviewGift(ctx, order)
	if giftErr != nil {
		return ManualReviewGiftResult{}, fmt.Errorf("%w: %s", ErrReviewGiftRejected, giftErr.Error())
	}
	return ManualReviewGiftResult{
		OrderID:   orderID,
		SentCount: sent,
		Status:    "succeeded",
		Message:   fmt.Sprintf("评价赠品补发成功，已发送%d条消息给买家", sent),
	}, nil
}
