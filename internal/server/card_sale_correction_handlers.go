package server

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	cardsapp "xianyu-go/internal/application/cards"
	"xianyu-go/internal/auth"
)

// manualCardSaleRequest 是手动补录已售卡密接口的具名请求 DTO；content 为卡密明文，不得写入日志。
type manualCardSaleRequest struct {
	// Content 是已发出的一条卡密。
	Content string `json:"content"`
	// OrderID 是可选的关联订单号，账号、商品和买家由服务端从订单读取。
	OrderID string `json:"order_id"`
	// SoldAt 是售出时刻（Unix 秒），省略或 0 表示当前时间。
	SoldAt int64 `json:"sold_at"`
	// UnitCost 是成本（元）；省略时取卡密组当前单位成本，空字符串表示 0。
	UnitCost *string `json:"unit_cost"`
	// AllowMissingStock 表示用户已确认卡密不在库存时只补录记录。
	AllowMissingStock bool `json:"allow_missing_stock"`
}

// manualCardSaleResponse 是手动补录接口的具名响应 DTO，不回显卡密。
type manualCardSaleResponse struct {
	// Success 表示补录成功。
	Success bool `json:"success"`
	// ID 是新售出记录标识。
	ID int64 `json:"id"`
	// RemovedFromStock 表示是否从未售库存移除了该卡密。
	RemovedFromStock bool `json:"removed_from_stock"`
}

// cardSaleCostRequest 是单条售出记录成本修改接口的具名请求 DTO。
type cardSaleCostRequest struct {
	// UnitCost 是新的成本（元），必填；空字符串表示 0。
	UnitCost *string `json:"unit_cost"`
}

// cardSaleCostBackfillRequest 是批量成本修正预览与提交共用的具名请求 DTO；preview_token 仅提交时使用。
type cardSaleCostBackfillRequest struct {
	// SoldFrom、SoldBefore 是售出时间左闭右开范围（Unix 秒），省略或 0 表示不限。
	SoldFrom   int64 `json:"sold_from"`
	SoldBefore int64 `json:"sold_before"`
	// IncludeCosted 为 true 时连同已有成本的记录一起修正；省略时只处理成本为 0 的记录。
	IncludeCosted bool `json:"include_costed"`
	// UnitCost 是目标成本（元）；预览时省略表示取卡密组当前单位成本，提交时必填。
	UnitCost *string `json:"unit_cost"`
	// PreviewToken 是预览返回的范围指纹，记录在预览后变化时提交会被拒绝。
	PreviewToken string `json:"preview_token"`
}

// input 把请求转换为应用层的修正条件。
func (request cardSaleCostBackfillRequest) input() cardsapp.SaleCostInput {
	return cardsapp.SaleCostInput{SoldFrom: request.SoldFrom, SoldBefore: request.SoldBefore, OnlyZero: !request.IncludeCosted, UnitCost: request.UnitCost}
}

// cardSaleCostPreviewResponse 是批量成本修正预览的具名响应 DTO，金额均为两位小数的元。
type cardSaleCostPreviewResponse struct {
	// Success 表示预览成功。
	Success bool `json:"success"`
	// Records、Orders 是会影响的记录数与订单数。
	Records int `json:"records"`
	Orders  int `json:"orders"`
	// UnitCost 是将写入每条记录的成本，OldCost、NewCost 是修正前后的成本合计。
	UnitCost string `json:"unit_cost"`
	OldCost  string `json:"old_cost"`
	NewCost  string `json:"new_cost"`
	// PreviewToken 是范围指纹，提交时原样带回。
	PreviewToken string `json:"preview_token"`
}

// cardSaleCostApplyResponse 是批量成本修正提交的具名响应 DTO。
type cardSaleCostApplyResponse struct {
	// Success 表示提交成功。
	Success bool `json:"success"`
	// Updated 是范围内已设为目标成本的记录数。
	Updated int `json:"updated"`
}

// cardSaleRequest 解析路径中的卡密组标识和 JSON 请求体；失败时已写出错误响应并返回 false。
func cardSaleRequest(w http.ResponseWriter, r *http.Request, body any) (int64, bool) {
	// cardID、parseErr 保存卡密组标识及数字解析错误。
	cardID, parseErr := strconv.ParseInt(chi.URLParam(r, "card_id"), 10, 64)
	if parseErr != nil {
		writeErr(w, http.StatusBadRequest, "无效卡券ID")
		return 0, false
	}
	// decodeErr 保存请求体解码错误；不回显原文，避免带出卡密。
	if decodeErr := decodeJSON(r, body); decodeErr != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return 0, false
	}
	return cardID, true
}

// createManualCardSale 手动补录一条已售卡密，仅登录会话可用；不发送消息，也不改变订单状态。
func (s *Server) createManualCardSale(w http.ResponseWriter, r *http.Request) {
	// request 保存解码后的补录请求。
	var request manualCardSaleRequest
	// cardID、ok 保存卡密组标识及请求是否有效。
	cardID, ok := cardSaleRequest(w, r, &request)
	if !ok {
		return
	}
	// result、err 保存应用服务的补录结果。
	result, err := s.cardsApplication().RecordManualSale(r.Context(), auth.SessionFromContext(r.Context()).UserID, cardID, cardsapp.ManualSaleInput{
		Content: request.Content, OrderID: request.OrderID, SoldAt: request.SoldAt, UnitCost: request.UnitCost, AllowMissingStock: request.AllowMissingStock,
	})
	if err != nil {
		writeCardSaleError(w, r, err, "补录售出记录失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, manualCardSaleResponse{Success: true, ID: result.RecordID, RemovedFromStock: result.RemovedFromStock})
}

// updateCardSaleCost 修改单条售出记录的成本并留痕。
func (s *Server) updateCardSaleCost(w http.ResponseWriter, r *http.Request) {
	// request 保存解码后的成本请求。
	var request cardSaleCostRequest
	// cardID、ok 保存卡密组标识及请求是否有效。
	cardID, ok := cardSaleRequest(w, r, &request)
	if !ok {
		return
	}
	// recordID、parseErr 保存售出记录标识及数字解析错误。
	recordID, parseErr := strconv.ParseInt(chi.URLParam(r, "record_id"), 10, 64)
	if parseErr != nil || request.UnitCost == nil {
		writeErr(w, http.StatusBadRequest, "售出记录标识无效或缺少成本单价")
		return
	}
	// err 保存应用服务的修改错误。
	if err := s.cardsApplication().UpdateSaleCost(r.Context(), auth.SessionFromContext(r.Context()).UserID, cardID, recordID, *request.UnitCost); err != nil {
		writeCardSaleError(w, r, err, "修改售出成本失败")
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// previewCardSaleCosts 预览批量成本修正会影响的记录与金额，不做修改。
func (s *Server) previewCardSaleCosts(w http.ResponseWriter, r *http.Request) {
	// request 保存解码后的修正条件。
	var request cardSaleCostBackfillRequest
	// cardID、ok 保存卡密组标识及请求是否有效。
	cardID, ok := cardSaleRequest(w, r, &request)
	if !ok {
		return
	}
	// preview、err 保存应用服务的预览结果。
	preview, err := s.cardsApplication().PreviewSaleCosts(r.Context(), auth.SessionFromContext(r.Context()).UserID, cardID, request.input())
	if err != nil {
		writeCardSaleError(w, r, err, "预览成本修正失败")
		return
	}
	writeJSON(w, http.StatusOK, cardSaleCostPreviewResponse{Success: true, Records: preview.Records, Orders: preview.Orders,
		UnitCost: formatCents(preview.UnitCostCents), OldCost: formatCents(preview.OldCostCents), NewCost: formatCents(preview.NewCostCents), PreviewToken: preview.Fingerprint})
}

// applyCardSaleCosts 按用户确认的预览提交批量成本修正；记录已变化时返回 409 且不修改。
func (s *Server) applyCardSaleCosts(w http.ResponseWriter, r *http.Request) {
	// request 保存解码后的修正条件与预览指纹。
	var request cardSaleCostBackfillRequest
	// cardID、ok 保存卡密组标识及请求是否有效。
	cardID, ok := cardSaleRequest(w, r, &request)
	if !ok {
		return
	}
	// updated、err 保存已修正记录数及错误。
	updated, err := s.cardsApplication().ApplySaleCosts(r.Context(), auth.SessionFromContext(r.Context()).UserID, cardID, request.input(), request.PreviewToken)
	if err != nil {
		writeCardSaleError(w, r, err, "修正售出成本失败")
		return
	}
	writeJSON(w, http.StatusOK, cardSaleCostApplyResponse{Success: true, Updated: updated})
}
