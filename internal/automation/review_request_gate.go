package automation

import (
	"context"
	"fmt"
	"strings"

	"xianyu-go/internal/db"
)

// validateReviewRequestOrder 仅为求评价任务读取最新本地订单；ctx 控制读取取消，task 提供订单和收件身份。
// 缺失、关闭、未知状态或身份不一致返回明确未执行错误，不触发平台查询，也不改变退款中和部分处理状态的既有语义。
func (r automationRunCoordinator) validateReviewRequestOrder(ctx context.Context, task Task) error {
	if task.TriggerType != TriggerReviewMissingTimeout {
		return nil
	}
	// order、readErr 是发送前的权威持久化事实及读取错误，不使用任务中的历史状态。
	order, readErr := r.store.Orders.Get(ctx, task.OrderID)
	if readErr != nil {
		return fmt.Errorf("%w: 求评价订单读取失败: %w", errActionNotPerformed, readErr)
	}
	if order.CookieID != task.AccountID || order.BuyerID != task.BuyerID || order.ChatID != task.ChatID {
		return fmt.Errorf("%w: 求评价订单账号或收件身份已变化", errActionNotPerformed)
	}
	if strings.TrimSpace(order.BuyerReviewedAt) != "" {
		return fmt.Errorf("%w: 买家已经评价，不再求评价", errActionNotPerformed)
	}
	// status 复用数字状态码归一化；已关闭包含退款成功，不得因历史发货标记继续索评。
	status := db.NormalizeOrderStatus(strings.TrimSpace(order.OrderStatus))
	switch status {
	case "processing", "pending_ship", "shipped", "completed", "refunding", "partial_success", "partial_pending_finalize":
		return nil
	default:
		return fmt.Errorf("%w: 求评价订单已关闭或状态无法确认", errActionNotPerformed)
	}
}
