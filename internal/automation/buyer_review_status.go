package automation

import "context"

// BuyerReviewStatus 是平台核对买家是否已评价卖家的结果。
// Known 为假时不得推断已评；Rated 仅在 Known 为真时有效。
type BuyerReviewStatus struct {
	// Known 表示平台详情是否明确给出了买家评价状态。
	Known bool
	// Rated 表示买家是否已评价卖家；仅 Known 为真时可读。
	Rated bool
}

// BuyerReviewStatusChecker 强制走平台订单详情核对买家评价状态。
// 不得回落到本地订单字段短路：本地规格/金额齐全不代表买家已评。
type BuyerReviewStatusChecker interface {
	// CheckBuyerReviewStatus 对 cookieID 账号下的 orderID 发起一次平台详情核对并返回评价状态。
	CheckBuyerReviewStatus(ctx context.Context, cookieID, orderID string) (BuyerReviewStatus, error)
}
