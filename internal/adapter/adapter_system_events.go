package adapter

import (
	"context"

	"xianyu-go/internal/automation"
)

// HandleSystemEvent 把系统卡片事件转发到自动化中心，由自动化规则决定是否执行。
func (a *Adapter) HandleSystemEvent(ctx context.Context, task automation.Task) error {
	// 先把卡片写进聊天记录并推送，聊天页立即显示，再执行可能耗时的退款回调或自动化。
	a.recordSystemCard(ctx, task)
	// 退款申请不进入规则匹配，只回调 API 卡退款接口；它不会发卡、改价或确认发货。
	if task.TriggerType == automation.TriggerRefundRequested {
		a.logger.Info("收到买家退款申请系统事件", "account", task.AccountID, "order_id", task.OrderID)
		// 通知在独立协程中准备，先于退款回调触发，避免用户接口缓慢时拖延提醒。
		a.orderRefunds.ObserveRequest(task)
		a.refundChecker.Handle(ctx, task)
		a.chat.PublishOrdersChanged(ctx, task.AccountID, task.ChatID)
		return nil
	}
	if a.automation == nil {
		return nil
	}
	// 入口日志只表示收到平台卡片，不代表已经匹配规则或执行动作；一般使用 DEBUG 避免半成品和重复推送污染业务 INFO 日志。
	// 买家评价卡片低频且漏收时无从补救，使用 INFO 让默认日志级别也能区分“收到了评价卡片”与“完全没收到”。
	if task.TriggerType == automation.TriggerBuyerReviewed {
		contentType, keyShape := automation.ReviewEventShape(task) // contentType、keyShape 是卡片类型和脱敏业务键形状。
		a.logger.Info("收到买家评价系统事件", "account", task.AccountID, "trigger", task.TriggerType, "order_id", task.OrderID, "content_type", contentType, "update_key_shape", keyShape, "order_role", task.OrderRole)
	} else {
		a.logger.Debug("收到系统自动化事件", "account", task.AccountID, "trigger", task.TriggerType, "order_id", task.OrderID)
	}
	// err 保存自动化中心处理结果；自动上架在其后执行，不改变也不延迟自动发货的判定。
	err := a.automation.HandleTask(ctx, task)
	// 卡片推送时订单事实可能尚未落库，处理结束后再通知聊天页重读；失败时也可能已写入部分事实。
	a.chat.PublishOrdersChanged(ctx, task.AccountID, task.ChatID)
	a.relistAfterPaid(ctx, task)
	return err
}
