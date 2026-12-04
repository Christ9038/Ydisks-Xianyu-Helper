package server

// reassignOrderRequestDTO 是人工改挂订单归属接口的具名请求 DTO。
type reassignOrderRequestDTO struct {
	// TargetCookieID 是目标卖家账号标识。
	TargetCookieID string `json:"target_cookie_id"`
	// Confirm 必须为 true，表示用户已二次确认。
	Confirm bool `json:"confirm"`
}

// reassignOrderResponseDTO 是人工改挂订单归属接口的具名响应 DTO。
type reassignOrderResponseDTO struct {
	// Success 表示改挂已完成。
	Success bool `json:"success"`
	// OrderID 是已改挂的订单标识。
	OrderID string `json:"order_id"`
	// OldCookieID 是改挂前账号。
	OldCookieID string `json:"old_cookie_id"`
	// NewCookieID 是改挂后账号。
	NewCookieID string `json:"new_cookie_id"`
	// CardsAlreadyDelivered 表示改挂前已有发卡痕迹。
	CardsAlreadyDelivered bool `json:"cards_already_delivered"`
	// Message 是面向用户的结果说明。
	Message string `json:"message"`
}
