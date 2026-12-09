package orders

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrReviewGiftAlreadySent 表示订单的评价赠品已由评价卡片或此前的人工补发处理过（含执行中、转人工核对或已取消），本次未执行。
	ErrReviewGiftAlreadySent = errors.New("该订单的评价赠品已发送、正在发送或已被取消，不会重复发送")
	// ErrReviewGiftRetryPending 表示上次评价赠品确定未发送，系统会按退避自动重试，人工补发不抢先执行。
	ErrReviewGiftRetryPending = errors.New("上次评价赠品发送失败，系统会自动重试")
	// ErrReviewGiftNoRule 表示订单账号和商品没有启用的“评价后发送赠品”规则。
	ErrReviewGiftNoRule = errors.New("未匹配到启用的评价后发送赠品规则")
	// ErrReviewGiftNotEligible 表示订单或账号当前不满足补发前提；错误信息说明具体原因。
	ErrReviewGiftNotEligible = errors.New("订单不满足补发评价赠品的条件")
)

// ReviewGiftOutcome 描述一次人工补发评价赠品的执行结果。
type ReviewGiftOutcome struct {
	// Started 是本次新建或重新领取运行的规则数量。
	Started int
	// Queued 表示至少一个规则的动作带延迟，已进入延迟队列稍后发送。
	Queued bool
}

// ReviewGiftRepository 定义补发评价赠品所需的最小订单读取能力。
type ReviewGiftRepository interface {
	// ListOwnedIDs 返回用户拥有的账号标识。
	ListOwnedIDs(ctx context.Context, userID int64) ([]string, error)
	// GetOrder 读取订单。
	GetOrder(ctx context.Context, orderID string) (*Order, error)
}

// ReviewGiftRuntime 定义补发评价赠品所需的自动化与账号运行时能力，由基础设施适配器实现。
type ReviewGiftRuntime interface {
	// AutomationReady 判断自动化中心是否已装配。
	AutomationReady() bool
	// AccountRunning 判断订单所属账号是否在线，赠品需要通过该账号的聊天连接发送。
	AccountRunning(cookieID string) bool
	// ManualReviewGift 按订单执行评价后发送赠品规则；与评价卡片共用幂等键，同一订单同一规则最多发送一次。
	ManualReviewGift(ctx context.Context, order *Order) (ReviewGiftOutcome, error)
}

// ReviewGiftService 负责评价卡片漏收时的人工补发评价赠品：校验归属与账号在线状态后交给自动化中心执行。
// 不请求 MTOP，赠品经既有聊天发送动作发出。
type ReviewGiftService struct {
	// repository 提供订单与账号归属读取。
	repository ReviewGiftRepository
	// runtime 提供自动化执行与账号在线判断。
	runtime ReviewGiftRuntime
}

// NewReviewGiftService 创建人工补发评价赠品服务。
func NewReviewGiftService(repository ReviewGiftRepository, runtime ReviewGiftRuntime) *ReviewGiftService {
	return &ReviewGiftService{repository: repository, runtime: runtime}
}

// SendReviewGift 为 userID 名下的 orderID 补发一次评价赠品；订单不存在或越权返回 ErrNotFound。
func (s *ReviewGiftService) SendReviewGift(ctx context.Context, userID int64, orderID string) (ReviewGiftOutcome, error) {
	if s == nil || s.repository == nil || s.runtime == nil {
		return ReviewGiftOutcome{}, errors.New("补发评价赠品依赖未初始化")
	}
	orderID = strings.TrimSpace(orderID)
	if userID <= 0 || orderID == "" {
		return ReviewGiftOutcome{}, ErrNotFound
	}
	// order、err 保存订单读取结果；读取失败一律按不存在处理，避免泄露其他用户订单。
	order, err := s.repository.GetOrder(ctx, orderID)
	if err != nil || order == nil {
		return ReviewGiftOutcome{}, ErrNotFound
	}
	// owned、ownedErr 保存当前用户的账号标识与读取错误。
	owned, ownedErr := s.repository.ListOwnedIDs(ctx, userID)
	if ownedErr != nil {
		return ReviewGiftOutcome{}, ownedErr
	}
	if !containsOwnedCookieID(owned, order.CookieID) {
		return ReviewGiftOutcome{}, ErrNotFound
	}
	if !s.runtime.AutomationReady() {
		return ReviewGiftOutcome{}, errors.New("自动化中心未初始化")
	}
	if !s.runtime.AccountRunning(order.CookieID) {
		return ReviewGiftOutcome{}, fmt.Errorf("%w：订单所属账号未在线运行，无法发送赠品", ErrReviewGiftNotEligible)
	}
	return s.runtime.ManualReviewGift(ctx, order)
}
