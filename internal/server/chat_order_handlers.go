package server

import (
	"errors"
	"net/http"
	"strings"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/auth"
)

// chatOrdersResponse 是聊天页会话订单接口的具名响应 DTO；响应含收货人与地址，禁止缓存。
type chatOrdersResponse struct {
	// Success 固定为 true。
	Success bool `json:"success"`
	// Item 是会话关联商品的本地信息；未同步时省略。
	Item *chatOrderItemDTO `json:"item,omitempty"`
	// Orders 是同一卖家账号与买家的订单，按会话关联优先、创建时间倒序。
	Orders []chatOrderDTO `json:"orders"`
}

// chatOrderItemDTO 是商品卡片所需的本地商品信息；Price 是商品标价，与订单实付分开展示。
type chatOrderItemDTO struct {
	// ItemID 是平台商品标识。
	ItemID string `json:"item_id"`
	// Title 是商品标题。
	Title string `json:"title"`
	// Image 是从商品详情提取的主图地址，缺失时为空。
	Image string `json:"image"`
	// Price 是商品标价文本，缺失时为空。
	Price string `json:"price"`
}

// chatOrderRefundCheckDTO 是一次退款 API 回调结论；不包含请求模板或响应正文。
type chatOrderRefundCheckDTO struct {
	// CardID 是回调所属 API 卡密组。
	CardID int64 `json:"card_id"`
	// EventKey 是触发回调的退款卡片平台消息 ID，与聊天消息的 message_key 相同。
	EventKey string `json:"event_key"`
	// Status 取 pending、refundable、not_refundable、failed。
	Status string `json:"status"`
	// Message 是退款 API 返回、回复给买家的文案。
	Message string `json:"message"`
	// MessageStatus 取空字符串、sent、failed。
	MessageStatus string `json:"message_status"`
	// HTTPStatus 是远端状态码，网络失败为 0。
	HTTPStatus int `json:"http_status"`
	// ErrorReason 是固定失败类别。
	ErrorReason string `json:"error_reason"`
	// Attempts 是已执行的回调次数。
	Attempts int `json:"attempts"`
	// UpdatedAt 是最近更新的 Unix 秒。
	UpdatedAt int64 `json:"updated_at"`
}

// chatOrderDTO 是聊天页展示的一笔订单；空字符串表示本地尚未同步该字段，界面不得自行补默认值。
type chatOrderDTO struct {
	// OrderID 是平台订单号。
	OrderID string `json:"order_id"`
	// Match 取 chat、item、buyer，表示订单与当前会话的关联方式。
	Match string `json:"match"`
	// OrderStatus 是归一化订单状态。
	OrderStatus string `json:"order_status"`
	// Amount 是订单实付金额文本。
	Amount string `json:"amount"`
	// Quantity 是购买份数文本。
	Quantity string `json:"quantity"`
	// SpecName、SpecValue 是商品规格。
	SpecName string `json:"spec_name"`
	// SpecValue 是规格值。
	SpecValue string `json:"spec_value"`
	// ItemID 是订单商品标识。
	ItemID string `json:"item_id"`
	// ItemTitle、ItemImage、ItemPrice 是订单商品的本地信息。
	ItemTitle string `json:"item_title"`
	// ItemImage 是商品主图地址。
	ItemImage string `json:"item_image"`
	// ItemPrice 是商品标价文本。
	ItemPrice string `json:"item_price"`
	// ChatID 是订单记录的会话标识。
	ChatID string `json:"chat_id"`
	// CreatedAt 是下单时间。
	CreatedAt string `json:"created_at"`
	// PaidAt 是付款时间。
	PaidAt string `json:"paid_at"`
	// ShippedAt 是发货时间。
	ShippedAt string `json:"shipped_at"`
	// ReceiverName、ReceiverPhone、ReceiverAddress、ReceiverCity 是已同步的收货信息，界面默认收起。
	ReceiverName string `json:"receiver_name"`
	// ReceiverPhone 是收货手机号。
	ReceiverPhone string `json:"receiver_phone"`
	// ReceiverAddress 是收货地址。
	ReceiverAddress string `json:"receiver_address"`
	// ReceiverCity 是收货城市。
	ReceiverCity string `json:"receiver_city"`
	// APIDelivered 表示订单经由 API 卡发货。
	APIDelivered bool `json:"api_delivered"`
	// RefundAPIConfigured 表示发货 API 卡启用了退款 API。
	RefundAPIConfigured bool `json:"refund_api_configured"`
	// APICardGroups 是以 API 方式发货的卡密组数量。
	APICardGroups int `json:"api_card_groups"`
	// RefundConfiguredGroups 是其中启用了退款 API 的卡密组数量。
	RefundConfiguredGroups int `json:"refund_configured_groups"`
	// RefundChecks 是退款 API 回调结论。
	RefundChecks []chatOrderRefundCheckDTO `json:"refund_checks"`
}

// listChatOrders 返回当前会话买家在该卖家账号下的本地订单，只读数据库，不访问平台。
func (s *Server) listChatOrders(w http.ResponseWriter, r *http.Request) {
	// session 是认证中间件注入的当前用户会话。
	session := auth.SessionFromContext(r.Context())
	if session == nil {
		writeErr(w, http.StatusUnauthorized, "请先登录")
		return
	}
	// query 是 URL 查询参数。
	query := r.URL.Query()
	// accountID 是必填的卖家账号。
	accountID := strings.TrimSpace(query.Get("account_id"))
	if accountID == "" {
		writeErr(w, http.StatusBadRequest, "缺少 account_id")
		return
	}
	// result、err 是应用层归属校验后的会话订单及错误。
	result, err := s.orders().services.ConversationOrders(r.Context(), orderapp.ConversationQuery{
		UserID: session.UserID, AccountID: accountID, BuyerID: query.Get("buyer_id"), ChatID: query.Get("chat_id"), ItemID: query.Get("item_id"),
	})
	if errors.Is(err, orderapp.ErrForbidden) {
		writeErr(w, http.StatusForbidden, "无权访问此账号")
		return
	}
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "读取会话订单失败", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, newChatOrdersResponse(result))
}

// newChatOrdersResponse 把应用层会话订单转换为 HTTP DTO。
func newChatOrdersResponse(result orderapp.ConversationResult) chatOrdersResponse {
	// response 是待编码的响应；Orders 始终为数组。
	response := chatOrdersResponse{Success: true, Orders: make([]chatOrderDTO, 0, len(result.Orders))}
	if result.Item != nil {
		response.Item = &chatOrderItemDTO{ItemID: result.Item.ItemID, Title: result.Item.ItemTitle, Image: itemImageFromDetail(result.Item.ItemDetail), Price: result.Item.ItemPrice}
	}
	// entry 是当前转换的会话订单。
	for _, entry := range result.Orders {
		// order 是订单实体。
		order := entry.Order
		// dto 是转换后的订单 DTO；时间统一为 RFC3339 文本，缺失保持空字符串。
		dto := chatOrderDTO{
			OrderID: order.OrderID, Match: entry.Match, OrderStatus: orderapp.NormalizeOrderStatus(order.OrderStatus),
			Amount: order.Amount, Quantity: order.Quantity, SpecName: order.SpecName, SpecValue: order.SpecValue,
			ItemID: order.ItemID, ChatID: order.ChatID,
			CreatedAt: normalizeOrderTimestamp(order.CreatedAt), PaidAt: normalizeOrderTimestamp(order.PaidAt),
			ShippedAt:    normalizeOrderTimestamp(order.ShippedAt),
			ReceiverName: order.ReceiverName, ReceiverPhone: order.ReceiverPhone, ReceiverAddress: order.ReceiverAddress, ReceiverCity: order.ReceiverCity,
			APIDelivered: entry.RefundAPI.APIDelivered, RefundAPIConfigured: entry.RefundAPI.RefundConfigured,
			APICardGroups: entry.RefundAPI.APIGroups, RefundConfiguredGroups: entry.RefundAPI.RefundConfiguredGroups,
			RefundChecks: make([]chatOrderRefundCheckDTO, 0, len(entry.RefundChecks)),
		}
		if entry.Item != nil {
			dto.ItemTitle, dto.ItemImage, dto.ItemPrice = entry.Item.ItemTitle, itemImageFromDetail(entry.Item.ItemDetail), entry.Item.ItemPrice
		}
		// check 是当前转换的退款结论。
		for _, check := range entry.RefundChecks {
			dto.RefundChecks = append(dto.RefundChecks, chatOrderRefundCheckDTO{CardID: check.CardID, EventKey: check.EventKey, Status: check.Status, Message: check.Message,
				MessageStatus: check.MessageStatus, HTTPStatus: check.HTTPStatus, ErrorReason: check.ErrorReason, Attempts: check.Attempts, UpdatedAt: check.UpdatedAt})
		}
		response.Orders = append(response.Orders, dto)
	}
	return response
}
