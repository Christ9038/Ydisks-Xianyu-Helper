package adapter

import (
	"context"
	"errors"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/automation"
)

// RequestShipmentConfirm 登记交付后的确认发货。
func (r *OrderRuntime) RequestShipmentConfirm(ctx context.Context, cookieID, orderID string) error {
	if r == nil || r.hooks.RequestShipmentConfirm == nil {
		return errors.New("自动化中心未初始化")
	}
	return r.hooks.RequestShipmentConfirm(ctx, cookieID, orderID)
}

// shipmentConfirmHook 返回绑定自动化中心的登记回调；center 为空时回调返回未初始化错误。
func shipmentConfirmHook(center OrderAutomation) func(context.Context, string, string) error {
	return func(ctx context.Context, cookieID, orderID string) error {
		if center == nil {
			return errors.New("自动化中心未初始化")
		}
		return requestShipmentConfirm(ctx, center, cookieID, orderID)
	}
}

// requestShipmentConfirm 以 API 来源登记确认发货，并把自动化拒绝原因翻译为带稳定错误码的订单应用层错误。
func requestShipmentConfirm(ctx context.Context, center OrderAutomation, cookieID, orderID string) error {
	// err 是自动化中心的登记结果。
	err := center.RequestShipmentConfirm(ctx, automation.ShipmentConfirmRequest{AccountID: cookieID, OrderID: orderID, Source: automation.ShipmentSourceAPI})
	if errors.Is(err, automation.ErrShipmentOrderNotFound) {
		return orderapp.ErrNotFound
	}
	// mapping 是自动化拒绝原因到稳定错误码的对应关系。
	mapping := []struct {
		// from 是自动化拒绝原因；code 是对外错误码。
		from error
		code string
	}{
		{automation.ErrShipmentAlreadyShipped, orderapp.ConfirmShipmentCodeAlreadyShipped},
		{automation.ErrShipmentNotPending, orderapp.ConfirmShipmentCodeNotPending},
		{automation.ErrShipmentAmountInvalid, orderapp.ConfirmShipmentCodeAmountInvalid},
		{automation.ErrShipmentBargainNotReady, orderapp.ConfirmShipmentCodeBargainNotReady},
		{automation.ErrShipmentConsignDisabled, orderapp.ConfirmShipmentCodeConsignDisabled},
		{automation.ErrShipmentAccountDisabled, orderapp.ConfirmShipmentCodeAccountDisabled},
		{automation.ErrShipmentNeedsReview, orderapp.ConfirmShipmentCodeNeedsReview},
	}
	// pair 是当前核对的映射。
	for _, pair := range mapping {
		if errors.Is(err, pair.from) {
			return &orderapp.ConfirmShipmentRejection{Code: pair.code, Reason: pair.from.Error()}
		}
	}
	return err
}
