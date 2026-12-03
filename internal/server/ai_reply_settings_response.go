package server

// aiReplySettingsResponse 是账号 AI 回复设置接口的具名响应 DTO。
type aiReplySettingsResponse struct {
	// CookieID 是账号稳定标识；默认配置响应省略该字段。
	CookieID string `json:"cookie_id,omitempty"`
	// AIEnabled 表示账号 AI 回复是否启用。
	AIEnabled bool `json:"ai_enabled"`
	// AutoAdjustPriceEnabled 表示有效 AI 报价是否会触发真实订单改价。
	AutoAdjustPriceEnabled bool `json:"auto_adjust_price_enabled"`
	// MaxDiscountPercent 是允许的最大折扣比例。
	MaxDiscountPercent int `json:"max_discount_percent"`
	// MaxDiscountAmount 是允许的最大折扣金额。
	MaxDiscountAmount int `json:"max_discount_amount"`
	// MaxBargainRounds 是允许的最大砍价轮次。
	MaxBargainRounds int `json:"max_bargain_rounds"`
	// CustomPrompts 是账号自定义提示词或客服规则。
	CustomPrompts string `json:"custom_prompts"`
	// AIMode 是 AI 工作模式。
	AIMode string `json:"ai_mode"`
	// OrderContextEnabled 表示是否向 AI 提供买家在当前商品下的本地订单阶段。
	OrderContextEnabled bool `json:"order_context_enabled"`
	// HandoffEnabled 表示 AI 判断需要人工时是否通知人工客服并暂停 AI。
	HandoffEnabled bool `json:"handoff_enabled"`
}
