package server

import (
	"context"

	cardsapp "xianyu-go/internal/application/cards"
)

// CardSalesPort 定义售出台账的读取、导出、手动补录与成本修正能力；参数依次为用户与卡密组标识。
type CardSalesPort interface {
	// ListSaleRecords 分页读取所属卡密组的售出记录。
	ListSaleRecords(context.Context, int64, int64, cardsapp.SaleListInput) (cardsapp.SalePage, error)
	// ExportUnsold 导出 data 卡密组当前未售库存。
	ExportUnsold(context.Context, int64, int64) (cardsapp.Export, error)
	// ExportSold 导出卡密组的售出记录 CSV。
	ExportSold(context.Context, int64, int64) (cardsapp.Export, error)
	// SaleRecordsByOrder 读取用户名下某订单已发出的卡密（不限发出账号）；调用方必须先确认订单归属。
	SaleRecordsByOrder(context.Context, int64, string) ([]cardsapp.SaleRecord, error)
	// RecordManualSale 手动补录一条已售卡密，并在卡密仍在库存时移除。
	RecordManualSale(context.Context, int64, int64, cardsapp.ManualSaleInput) (cardsapp.ManualSaleResult, error)
	// UpdateSaleCost 修改单条售出记录的成本。
	UpdateSaleCost(context.Context, int64, int64, int64, string) error
	// PreviewSaleCosts 预览批量成本修正。
	PreviewSaleCosts(context.Context, int64, int64, cardsapp.SaleCostInput) (cardsapp.SaleCostPreview, error)
	// ApplySaleCosts 按预览结果提交批量成本修正。
	ApplySaleCosts(context.Context, int64, int64, cardsapp.SaleCostInput, string) (int, error)
}
