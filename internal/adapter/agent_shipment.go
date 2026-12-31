package adapter

import (
	"context"
	"errors"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/engine"
)

// ConfirmAgentShipment 把 Agent 的交付完成标记转交自动化中心登记确认发货；订单匹配、校验和执行都在自动化中心完成。
func (a *Adapter) ConfirmAgentShipment(ctx context.Context, request engine.AgentShipmentRequest) error {
	if a == nil || a.automation == nil {
		return errors.New("自动化中心未初始化")
	}
	return a.automation.RequestAgentShipmentConfirm(ctx, automation.AgentShipmentRequest{
		AccountID: request.AccountID, ChatID: request.ChatID, BuyerID: request.BuyerID, ItemID: request.ItemID, OrderID: request.OrderID,
	})
}
