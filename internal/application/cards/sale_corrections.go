package cards

import (
	"context"
	"errors"
	"strings"
	"time"

	"xianyu-go/internal/textenc"
)

const (
	// SaleSourceAuto 表示记录由自动发货写入。
	SaleSourceAuto = "auto"
	// SaleSourceManual 表示记录由用户手动补录。
	SaleSourceManual = "manual"
)

var (
	// ErrManualSaleNotData 表示卡密组没有本地库存，不支持补录售出。
	ErrManualSaleNotData = errors.New("只有 data（批量卡密）类型支持手动标记已售")
	// ErrSaleAlreadyRecorded 表示该卡密已有售出或待核对记录。
	ErrSaleAlreadyRecorded = errors.New("该卡密已有售出或待核对记录，不能重复补录")
	// ErrSaleNotInStock 表示卡密不在当前库存中，需要用户确认只补录记录。
	ErrSaleNotInStock = errors.New("该卡密不在当前库存中，请确认是否只补录售出记录")
	// ErrSaleOrderNotFound 表示关联订单不存在或不属于当前用户。
	ErrSaleOrderNotFound = errors.New("关联订单不存在，请先同步订单或留空订单号")
	// ErrSaleOrderStatus 表示关联订单不是已发货或已完成。
	ErrSaleOrderStatus = errors.New("只能关联已发货或已完成的订单；待发货订单仍可能自动发货，请先处理订单状态")
	// ErrSaleRecordNotFound 表示售出记录不存在或不属于该卡密组。
	ErrSaleRecordNotFound = errors.New("售出记录不存在")
	// ErrSaleCostChanged 表示预览后记录发生变化，需要重新预览。
	ErrSaleCostChanged = errors.New("售出记录已变化，请重新预览后再提交")
)

// countedOrderStatuses 是计入销售额的订单状态原始值（已发货、已完成及其历史数字码），与销售统计口径一致。
var countedOrderStatuses = []string{"shipped", "3", "completed", "4", "11"}

// ManualSale 是传给仓储的已校验补录内容。
type ManualSale struct {
	// UserID、CardID 是所有者与卡密组标识。
	UserID, CardID int64
	// Content 是单行卡密明文，不得写入日志。
	Content string
	// OrderID 是可选的关联订单号。
	OrderID string
	// OrderStatuses 是允许关联的订单状态原始值。
	OrderStatuses []string
	// SoldAt 是售出时刻（Unix 秒）。
	SoldAt int64
	// CostCents 是成本（分）；nil 表示取卡密组当前单位成本。
	CostCents *int64
	// AllowMissingStock 表示用户已确认卡密不在库存时只补录记录。
	AllowMissingStock bool
}

// ManualSaleInput 是调用方提交的补录内容。
type ManualSaleInput struct {
	// Content 是已发出的一条卡密。
	Content string
	// OrderID 可为空，为空时不计入销售统计。
	OrderID string
	// SoldAt 是售出时刻（Unix 秒），零表示当前时间。
	SoldAt int64
	// UnitCost 是成本（元）；nil 表示取卡密组当前单位成本，空字符串表示 0。
	UnitCost *string
	// AllowMissingStock 表示用户已确认只补录记录。
	AllowMissingStock bool
}

// ManualSaleResult 是补录结果。
type ManualSaleResult struct {
	// RecordID 是新台账标识。
	RecordID int64
	// RemovedFromStock 表示是否从库存移除了该卡密。
	RemovedFromStock bool
}

// SaleCostScope 是传给仓储的批量修正范围。
type SaleCostScope struct {
	// UserID、CardID 是所有者与卡密组标识。
	UserID, CardID int64
	// SoldFrom、SoldBefore 是售出时间左闭右开范围（Unix 秒），零表示不限。
	SoldFrom, SoldBefore int64
	// OnlyZero 表示只处理成本为 0 的记录。
	OnlyZero bool
	// OrderStatuses 是计入销售额的订单状态原始值。
	OrderStatuses []string
}

// SaleCostSummary 是批量修正范围的当前汇总。
type SaleCostSummary struct {
	// Records、Orders 是命中的记录数与订单数。
	Records, Orders int
	// OldCostCents 是当前成本合计（分）。
	OldCostCents int64
	// Fingerprint 是命中记录及其成本的摘要，提交时原样带回以发现预览后的变化。
	Fingerprint string
}

// SaleCostInput 是调用方提交的批量修正条件。
type SaleCostInput struct {
	// SoldFrom、SoldBefore 是售出时间左闭右开范围（Unix 秒），零表示不限。
	SoldFrom, SoldBefore int64
	// OnlyZero 表示只处理成本为 0 的记录。
	OnlyZero bool
	// UnitCost 是目标成本（元）；nil 表示取卡密组当前单位成本，提交时不得为 nil。
	UnitCost *string
}

// SaleCostPreview 是批量修正预览。
type SaleCostPreview struct {
	// SaleCostSummary 是命中范围的当前汇总。
	SaleCostSummary
	// UnitCostCents 是将写入的单条成本（分），NewCostCents 是修正后的合计（分）。
	UnitCostCents, NewCostCents int64
}

// RecordManualSale 校验并补录一条已售卡密；只修改本地库存与台账，不发送消息，也不改变订单。
func (s *Service) RecordManualSale(ctx context.Context, userID, cardID int64, input ManualSaleInput) (ManualSaleResult, error) {
	// card、err 保存通过归属校验的卡密组。
	card, err := s.saleCard(ctx, userID, cardID)
	if err != nil {
		return ManualSaleResult{}, err
	}
	if card.Type != "data" {
		return ManualSaleResult{}, ErrManualSaleNotData
	}
	// content 是去除首尾空白与 BOM 的卡密。
	content := textenc.TrimLine(input.Content)
	if content == "" || strings.ContainsAny(content, "\r\n") {
		return ManualSaleResult{}, &ValidationError{Message: "请填写一条卡密，不能为空或包含换行"}
	}
	// now 是服务端当前时间（Unix 秒），售出时间不得晚于它。
	now := time.Now().UTC().Unix()
	// soldAt 是最终写入的售出时间。
	soldAt := input.SoldAt
	if soldAt == 0 {
		soldAt = now
	}
	if soldAt < 0 || soldAt > now {
		return ManualSaleResult{}, &ValidationError{Message: "售出时间不能晚于当前时间"}
	}
	// cost 是用户指定的成本（分），未指定时保持 nil。
	var cost *int64
	if input.UnitCost != nil {
		// cents、costErr 是换算后的成本及校验错误。
		cents, costErr := parseUnitCost(*input.UnitCost)
		if costErr != nil {
			return ManualSaleResult{}, costErr
		}
		cost = &cents
	}
	// recordID、removed、saleErr 保存仓储写入结果。
	recordID, removed, saleErr := s.repository.RecordManualSale(ctx, ManualSale{
		UserID: userID, CardID: cardID, Content: content, OrderID: strings.TrimSpace(input.OrderID),
		OrderStatuses: append([]string(nil), countedOrderStatuses...), SoldAt: soldAt, CostCents: cost, AllowMissingStock: input.AllowMissingStock,
	})
	return ManualSaleResult{RecordID: recordID, RemovedFromStock: removed}, saleErr
}

// UpdateSaleCost 修改 cardID 下某条售出记录的成本；unitCost 为空表示 0。
func (s *Service) UpdateSaleCost(ctx context.Context, userID, cardID, recordID int64, unitCost string) error {
	// err 保存归属校验错误。
	if _, err := s.saleCard(ctx, userID, cardID); err != nil {
		return err
	}
	if recordID <= 0 {
		return ErrSaleRecordNotFound
	}
	// cents、costErr 是换算后的成本及校验错误。
	cents, costErr := parseUnitCost(unitCost)
	if costErr != nil {
		return costErr
	}
	return s.repository.UpdateSaleCost(ctx, userID, cardID, recordID, cents)
}

// PreviewSaleCosts 计算批量修正会影响的记录与金额，不做修改。
func (s *Service) PreviewSaleCosts(ctx context.Context, userID, cardID int64, input SaleCostInput) (SaleCostPreview, error) {
	// card、err 保存通过归属校验的卡密组。
	card, err := s.saleCard(ctx, userID, cardID)
	if err != nil {
		return SaleCostPreview{}, err
	}
	// scope、scopeErr 是规范化后的范围及校验错误。
	scope, scopeErr := saleCostScope(userID, cardID, input)
	if scopeErr != nil {
		return SaleCostPreview{}, scopeErr
	}
	// cents 是目标成本，默认取卡密组当前单位成本。
	cents := card.UnitCostCents
	if input.UnitCost != nil {
		// costErr 保存指定成本的校验错误。
		var costErr error
		if cents, costErr = parseUnitCost(*input.UnitCost); costErr != nil {
			return SaleCostPreview{}, costErr
		}
	}
	// summary、summaryErr 保存范围汇总。
	summary, summaryErr := s.repository.PreviewSaleCosts(ctx, scope)
	if summaryErr != nil {
		return SaleCostPreview{}, summaryErr
	}
	return SaleCostPreview{SaleCostSummary: summary, UnitCostCents: cents, NewCostCents: cents * int64(summary.Records)}, nil
}

// ApplySaleCosts 提交用户已确认的批量修正，返回涉及的记录数；必须带明确成本，避免预览后卡密组成本变化被悄悄采用。
func (s *Service) ApplySaleCosts(ctx context.Context, userID, cardID int64, input SaleCostInput, fingerprint string) (int, error) {
	// err 保存归属校验错误。
	if _, err := s.saleCard(ctx, userID, cardID); err != nil {
		return 0, err
	}
	// scope、scopeErr 是规范化后的范围及校验错误。
	scope, scopeErr := saleCostScope(userID, cardID, input)
	if scopeErr != nil {
		return 0, scopeErr
	}
	if input.UnitCost == nil {
		return 0, &ValidationError{Message: "提交时必须带上预览返回的成本单价"}
	}
	if fingerprint == "" {
		return 0, &ValidationError{Message: "缺少有效的预览结果，请先预览"}
	}
	// cents、costErr 是换算后的成本及校验错误。
	cents, costErr := parseUnitCost(*input.UnitCost)
	if costErr != nil {
		return 0, costErr
	}
	return s.repository.ApplySaleCosts(ctx, scope, cents, fingerprint)
}

// saleCard 校验用户身份与卡密组归属。
func (s *Service) saleCard(ctx context.Context, userID, cardID int64) (Card, error) {
	// err 保存用户身份校验错误。
	if err := s.validateUser(userID); err != nil {
		return Card{}, err
	}
	return s.ownedCard(ctx, userID, cardID)
}

// saleCostScope 校验时间范围并补齐计入销售额的订单状态。
func saleCostScope(userID, cardID int64, input SaleCostInput) (SaleCostScope, error) {
	if input.SoldFrom < 0 || input.SoldBefore < 0 || (input.SoldBefore > 0 && input.SoldFrom >= input.SoldBefore) {
		return SaleCostScope{}, &ValidationError{Message: "售出时间范围无效，开始时间必须早于结束时间"}
	}
	return SaleCostScope{UserID: userID, CardID: cardID, SoldFrom: input.SoldFrom, SoldBefore: input.SoldBefore,
		OnlyZero: input.OnlyZero, OrderStatuses: append([]string(nil), countedOrderStatuses...)}, nil
}
