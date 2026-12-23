package orders

import (
	"context"
	"errors"
	"strings"
)

// ConversationOrderLimit 是聊天页一次读取同一买家订单的上限，与数据库查询上限保持一致。
const ConversationOrderLimit = 20

// 订单与当前会话的关联方式，按优先级从高到低排列。
const (
	// ConversationMatchChat 表示订单记录的会话标识与当前会话一致。
	ConversationMatchChat = "chat"
	// ConversationMatchItem 表示订单商品与当前会话商品一致。
	ConversationMatchItem = "item"
	// ConversationMatchBuyer 表示只按卖家账号和买家匹配。
	ConversationMatchBuyer = "buyer"
)

// ConversationQuery 描述聊天页读取会话订单的条件；AccountID 必须属于 UserID。
type ConversationQuery struct {
	// UserID 是当前登录用户。
	UserID int64
	// AccountID 是会话所属卖家账号。
	AccountID string
	// BuyerID 是会话对端买家；为空时不返回任何订单。
	BuyerID string
	// ChatID 是当前会话标识，用于优先排序。
	ChatID string
	// ItemID 是会话关联商品，用于优先排序和商品卡片。
	ItemID string
}

// RefundCheck 是一次 API 卡退款回调的结论视图，不包含请求模板或响应正文。
type RefundCheck struct {
	// CardID 是回调所属的 API 卡密组。
	CardID int64
	// EventKey 是触发回调的退款卡片平台消息 ID，聊天页用它把结论对应到具体的退款消息。
	EventKey string
	// Status 取 pending、refundable、not_refundable、failed。
	Status string
	// Message 是退款 API 返回给买家的文案。
	Message string
	// MessageStatus 取空、sent、failed。
	MessageStatus string
	// HTTPStatus 是远端状态码。
	HTTPStatus int
	// ErrorReason 是固定失败类别。
	ErrorReason string
	// Attempts 是已执行回调次数。
	Attempts int
	// UpdatedAt 是最近更新的 Unix 秒。
	UpdatedAt int64
}

// RefundAPIStatus 描述订单是否经由 API 卡发货以及是否配置了退款 API。
type RefundAPIStatus struct {
	// APIDelivered 表示订单存在当前账号以 API 卡发出的售出记录。
	APIDelivered bool
	// RefundConfigured 表示其中至少一个 API 卡密组启用了退款 API。
	RefundConfigured bool
	// APIGroups 是订单中由当前账号以 API 方式发货的卡密组数量。
	APIGroups int
	// RefundConfiguredGroups 是其中启用了退款 API 的卡密组数量；小于 APIGroups 时界面不得给出“可以退款”。
	RefundConfiguredGroups int
}

// ConversationOrder 是聊天页展示的一笔订单及其关联信息；缺失字段保持空值，由界面显示“待同步”或“未知”，不做默认填充。
type ConversationOrder struct {
	// Order 是本地已同步的订单实体。
	Order Order
	// Item 是订单商品的本地信息，未同步时为空。
	Item *ItemInfo
	// Match 是订单与当前会话的关联方式。
	Match string
	// RefundAPI 是 API 发货与退款配置状态。
	RefundAPI RefundAPIStatus
	// RefundChecks 是该订单的退款回调结论。
	RefundChecks []RefundCheck
}

// ConversationResult 是会话订单查询结果。
type ConversationResult struct {
	// Item 是会话关联商品的本地信息，用于商品卡片；未同步时为空。
	Item *ItemInfo
	// Orders 按会话关联优先、创建时间倒序排列。
	Orders []ConversationOrder
}

// ConversationRepository 定义会话订单查询所需的最小只读能力。
type ConversationRepository interface {
	// ExistsOwned 判断账号是否归属于用户。
	ExistsOwned(ctx context.Context, userID int64, cookieID string) (bool, error)
	// ListConversationOrders 读取账号下指定买家的订单，按创建时间倒序，最多 limit 条。
	ListConversationOrders(ctx context.Context, cookieID, buyerID string, limit int) ([]Order, error)
	// GetItem 读取账号下的商品信息，不存在时返回 nil 和 nil 错误。
	GetItem(ctx context.Context, cookieID, itemID string) (*ItemInfo, error)
	// ListRefundChecks 读取用户名下多个订单的退款回调结论，按订单号分组。
	ListRefundChecks(ctx context.Context, userID int64, orderIDs []string) (map[string][]RefundCheck, error)
	// OrderRefundAPIStatus 读取订单是否经 API 卡发货及是否配置了退款 API。
	OrderRefundAPIStatus(ctx context.Context, userID int64, cookieID, orderID string) (RefundAPIStatus, error)
}

// ConversationService 读取聊天会话关联的订单，只读本地数据，不访问平台。
type ConversationService struct {
	// repository 是会话订单只读 Port。
	repository ConversationRepository
}

// NewConversationService 创建会话订单查询服务。
func NewConversationService(repository ConversationRepository) *ConversationService {
	return &ConversationService{repository: repository}
}

// List 校验账号归属后读取会话订单；同一买家的多笔订单分别返回，不合并金额或份数。
func (s *ConversationService) List(ctx context.Context, query ConversationQuery) (ConversationResult, error) {
	if s == nil || s.repository == nil {
		return ConversationResult{}, errors.New("会话订单 repository 未初始化")
	}
	// accountID、buyerID、chatID、itemID 是去除空白后的查询条件。
	accountID, buyerID := strings.TrimSpace(query.AccountID), strings.TrimSpace(query.BuyerID)
	// chatID、itemID 是用于排序的会话与商品标识。
	chatID, itemID := strings.TrimSpace(query.ChatID), strings.TrimSpace(query.ItemID)
	if accountID == "" {
		return ConversationResult{}, ErrForbidden
	}
	// owned、err 是账号归属校验结果。
	owned, err := s.repository.ExistsOwned(ctx, query.UserID, accountID)
	if err != nil {
		return ConversationResult{}, err
	}
	if !owned {
		return ConversationResult{}, ErrForbidden
	}
	// result 是待返回的结果；Orders 始终为非 nil 切片。
	result := ConversationResult{Orders: []ConversationOrder{}}
	// items 缓存本次请求已读取的商品，避免同一商品重复查询。
	items := map[string]*ItemInfo{}
	result.Item = s.cachedItem(ctx, items, accountID, itemID)
	if buyerID == "" {
		return result, nil
	}
	// orders 是同账号同买家的本地订单。
	orders, err := s.repository.ListConversationOrders(ctx, accountID, buyerID, ConversationOrderLimit)
	if err != nil {
		return ConversationResult{}, err
	}
	// orderIDs 收集订单号以批量读取退款结论。
	orderIDs := make([]string, 0, len(orders))
	// order 是当前收集订单号的订单。
	for _, order := range orders {
		orderIDs = append(orderIDs, order.OrderID)
	}
	// checks 是按订单号分组的退款结论。
	checks, err := s.repository.ListRefundChecks(ctx, query.UserID, orderIDs)
	if err != nil {
		return ConversationResult{}, err
	}
	// order 是当前组装的订单。
	for _, order := range orders {
		// item 是订单商品；未同步或读取失败时为空，界面显示“待同步”。
		item := s.cachedItem(ctx, items, accountID, order.ItemID)
		// refundAPI、statusErr 是 API 发货与退款配置状态及读取错误。
		refundAPI, statusErr := s.repository.OrderRefundAPIStatus(ctx, query.UserID, accountID, order.OrderID)
		if statusErr != nil {
			return ConversationResult{}, statusErr
		}
		// orderChecks 是该订单的退款结论，缺失时为空切片。
		orderChecks := checks[order.OrderID]
		if orderChecks == nil {
			orderChecks = []RefundCheck{}
		}
		result.Orders = append(result.Orders, ConversationOrder{Order: order, Item: item, Match: conversationMatch(order, chatID, itemID),
			RefundAPI: refundAPI, RefundChecks: orderChecks})
	}
	sortConversationOrders(result.Orders)
	return result, nil
}

// cachedItem 读取并缓存商品信息；itemID 为空、商品未同步或读取失败时返回 nil，商品只用于展示，不阻断订单读取。
func (s *ConversationService) cachedItem(ctx context.Context, cache map[string]*ItemInfo, accountID, itemID string) *ItemInfo {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return nil
	}
	// cached、found 是缓存命中结果；nil 值同样表示已查询过但商品不可用。
	if cached, found := cache[itemID]; found {
		return cached
	}
	// item、err 是商品读取结果；错误按商品不可用处理。
	item, err := s.repository.GetItem(ctx, accountID, itemID)
	if err != nil {
		item = nil
	}
	cache[itemID] = item
	return item
}

// conversationMatch 判断订单与当前会话的关联方式：会话一致优先，其次商品一致，否则只按买家匹配。
func conversationMatch(order Order, chatID, itemID string) string {
	// 会话 ID 历史上有带 @goofish 后缀和裸值两种写法，比较前统一去掉后缀。
	if chatID != "" && strings.TrimSuffix(strings.TrimSpace(order.ChatID), "@goofish") == strings.TrimSuffix(chatID, "@goofish") {
		return ConversationMatchChat
	}
	if itemID != "" && strings.TrimSpace(order.ItemID) == itemID {
		return ConversationMatchItem
	}
	return ConversationMatchBuyer
}

// conversationMatchRank 把关联方式映射为排序优先级，数值越小越靠前。
func conversationMatchRank(match string) int {
	switch match {
	case ConversationMatchChat:
		return 0
	case ConversationMatchItem:
		return 1
	default:
		return 2
	}
}

// sortConversationOrders 按关联优先级稳定排序；同优先级保持仓储返回的创建时间倒序。
func sortConversationOrders(orders []ConversationOrder) {
	// i 是插入排序当前待放置元素的下标；订单数量有上限，稳定插入排序足够。
	for i := 1; i < len(orders); i++ {
		// current 是待放置的订单。
		current := orders[i]
		// j 是向前比较的位置。
		j := i - 1
		for j >= 0 && conversationMatchRank(orders[j].Match) > conversationMatchRank(current.Match) {
			orders[j+1] = orders[j]
			j--
		}
		orders[j+1] = current
	}
}
