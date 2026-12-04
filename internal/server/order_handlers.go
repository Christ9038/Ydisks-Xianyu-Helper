package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/auth"
)

// refreshOrderChunkSize 用于本次流程后续判断的refresh订单Chunk数量
const refreshOrderChunkSize = 100

// refreshTarget 用于本次流程后续判断的refreshTarget
type refreshTarget struct {
	OrderID       string
	CurrentStatus string
}

// mountOrders 订单端点（真实实现）。
func (s *Server) mountOrdersReal(r chi.Router) {
	r.Get("/api/orders", s.listOrders)
	r.Get("/api/orders/{order_id}", s.getOrder)
	s.mountOrderRefreshJobRoutes(r, "/api")
	r.Post("/api/orders/{order_id}/refresh", s.refreshSingleOrder)
	r.Post("/api/orders/manual-ship", s.manualShipOrders)
	r.Post("/api/orders/import", s.importOrders)
	r.Delete("/api/orders/{order_id}", s.deleteOrder)
	r.Put("/api/orders/{order_id}", s.updateOrder)
}

// listOrders 分页查询当前用户订单。
func (s *Server) listOrders(w http.ResponseWriter, r *http.Request) {
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	// result、err 用于本次流程后续判断的result、err
	result, err := s.orders().List(r.Context(), orderListQuery{
		UserID: sess.UserID, CookieID: r.URL.Query().Get("cookie_id"),
		Status: r.URL.Query().Get("status"), Search: r.URL.Query().Get("search"),
		Page: atoiDefault(r.URL.Query().Get("page"), 1), PageSize: atoiDefault(r.URL.Query().Get("page_size"), 20),
	})
	if errors.Is(err, orderapp.ErrForbidden) {
		writeErr(w, http.StatusForbidden, "无权限操作该账号")
		return
	}
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	writeJSON(w, http.StatusOK, orderListResponse{
		Success:    true,
		Data:       result.Orders,
		Total:      result.Total,
		Page:       result.Page,
		PageSize:   result.PageSize,
		TotalPages: result.TotalPages,
	})
}

// getOrder 订单详情。
func (s *Server) getOrder(w http.ResponseWriter, r *http.Request) {
	// orderID 用于本次流程后续判断的订单ID
	orderID := chi.URLParam(r, "order_id")
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	// result、err 用于本次流程后续判断的result、err
	result, err := s.orders().GetView(r.Context(), sess.UserID, orderID)
	if err != nil {
		if errors.Is(err, orderapp.ErrForbidden) {
			writeErr(w, http.StatusForbidden, "无权操作此订单")
		} else {
			writeErr(w, http.StatusNotFound, "订单不存在")
		}
		return
	}
	writeJSON(w, http.StatusOK, orderDetailResponse{
		orderDTO: result.Order, Success: true, Data: result.Order,
	})
}

// chunkRefreshTargets 封装chunkRefreshTargets业务协调。
func chunkRefreshTargets(targets []refreshTarget, size int) [][]refreshTarget {
	if size <= 0 {
		size = refreshOrderChunkSize
	}
	// chunks 用于本次流程后续判断的chunks
	chunks := make([][]refreshTarget, 0, (len(targets)+size-1)/size)
	for // start 用于本次流程后续判断的开始
	start := 0; start < len(targets); start += size {
		// end 用于本次流程后续判断的结束
		end := start + size
		if end > len(targets) {
			end = len(targets)
		}
		chunks = append(chunks, targets[start:end])
	}
	return chunks
}

// missingRefreshTargetIDs 封装missingRefreshTargetIDs业务协调。
func missingRefreshTargetIDs(targets []refreshTarget, seen map[string]struct{}) []string {
	// missing 用于本次流程后续判断的missing
	missing := make([]string, 0)
	// target 表示当前遍历过程中的target
	for _, target := range targets {
		if // ok 用于本次流程后续判断的ok
		_, ok := seen[target.OrderID]; !ok {
			missing = append(missing, target.OrderID)
		}
	}
	return missing
}

// refreshSingleOrder 处理仍需访问订单详情接口的单订单刷新；批量刷新只返回已售列表同步统计。
func (s *Server) refreshSingleOrder(w http.ResponseWriter, r *http.Request) {
	// orderID 是需要通过详情接口刷新的订单标识。
	orderID := chi.URLParam(r, "order_id")
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	// result、err 用于本次流程后续判断的result、err
	result, err := s.orders().RefreshSingle(r.Context(), sess.UserID, orderID)
	if errors.Is(err, orderapp.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "订单不存在")
		return
	}
	if errors.Is(err, orderapp.ErrForbidden) {
		writeErr(w, http.StatusForbidden, "无权操作此订单")
		return
	}
	if errors.Is(err, errOrderDetailUnsupported) {
		writeInternalErr(w, r, http.StatusServiceUnavailable, err.Error(), err)
		return
	}
	if errors.Is(err, errOrderCredentialChanged) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeInternalErr(w, r, http.StatusBadGateway, err.Error(), err)
		return
	}
	if !result.Success {
		writeErr(w, http.StatusInternalServerError, "更新订单失败")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// deleteOrder 逻辑删除订单，保留订单历史，避免破坏自动化审计数据。
func (s *Server) deleteOrder(w http.ResponseWriter, r *http.Request) {
	// orderID 用于本次流程后续判断的订单ID
	orderID := chi.URLParam(r, "order_id")
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	if // err 用于本次流程后续判断的err
	err := s.orders().Delete(r.Context(), sess.UserID, orderID); err != nil {
		if errors.Is(err, orderapp.ErrForbidden) {
			writeErr(w, http.StatusForbidden, "无权操作此订单")
		} else {
			writeErr(w, http.StatusNotFound, "订单不存在")
		}
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// updateOrder 更新订单（手动发货等）。
func (s *Server) updateOrder(w http.ResponseWriter, r *http.Request) {
	// orderID 用于本次流程后续判断的订单ID
	orderID := chi.URLParam(r, "order_id")
	// req 保存具名订单更新请求，兼容旧客户端的状态别名和数值字段。
	var req orderUpdateRequestDTO
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// status 保存兼容字段 order_status/status 合并后的状态值。
	status := req.OrderStatus
	if status == nil {
		status = req.Status
	}
	// stringPtrFromAny 用于本次流程后续判断的stringPtrFromAny
	stringPtrFromAny := func(value *any) *string {
		if value == nil {
			return nil
		}
		// v 用于本次流程后续判断的v
		v := stringFromAny(*value)
		return &v
	}
	// amount 保存兼容 JSON 数值转换后的订单金额。
	amount := stringPtrFromAny(req.Amount)
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	if // err 用于本次流程后续判断的err
	err := s.orders().Update(r.Context(), sess.UserID, orderID, orderUpdateRequest{
		OrderStatus: status, ItemID: req.ItemID, BuyerID: req.BuyerID, SpecName: req.SpecName,
		SpecValue: req.SpecValue, Quantity: stringPtrFromAny(req.Quantity), Amount: amount,
		ReceiverName: req.ReceiverName, ReceiverPhone: req.ReceiverPhone, ReceiverAddress: req.ReceiverAddress,
		ReceiverCity: req.ReceiverCity, ChatID: req.ChatID, SystemShipped: req.SystemShipped, ItemTitle: req.ItemTitle,
	}); err != nil {
		if // kind、classified 用于本次流程后续判断的kind、classified
		kind, classified := orderErrorKindOf(err); classified && kind == orderErrorBadRequest {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else if errors.Is(err, orderapp.ErrForbidden) {
			writeErr(w, http.StatusForbidden, "无权操作此订单")
		} else if errors.Is(err, orderapp.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "订单不存在")
		} else {
			writeInternalErr(w, r, http.StatusInternalServerError, "更新失败", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// validOrderAmount 封装有效订单Amount业务协调。
func validOrderAmount(raw string) bool {
	// ok 用于本次流程后续判断的ok
	_, ok := normalizeOrderAmount(raw)
	return ok
}

// normalizeOrderAmount 封装normalize订单Amount业务协调。
func normalizeOrderAmount(raw string) (string, bool) {
	return orderapp.NormalizeOrderAmount(raw)
}

// manualShipOrders 封装manualShip订单列表业务协调。
func (s *Server) manualShipOrders(w http.ResponseWriter, r *http.Request) {
	// req 保存具名批量发货请求。
	var req manualShipRequestDTO
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if len(req.OrderIDs) == 0 {
		writeErr(w, http.StatusBadRequest, "缺少订单ID")
		return
	}
	if req.ShipMode == "" {
		req.ShipMode = "status_only"
	}
	if req.ShipMode != "status_only" && req.ShipMode != "full_delivery" {
		writeErr(w, http.StatusBadRequest, "发货模式必须是 status_only 或 full_delivery")
		return
	}
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	// result、err 用于本次流程后续判断的result、err
	result, err := s.orders().ManualShip(r.Context(), manualShipRequest{
		UserID: sess.UserID, OrderIDs: req.OrderIDs, ShipMode: req.ShipMode,
	})
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询账号失败", err)
		return
	}
	writeJSON(w, http.StatusOK, manualShipResponse{
		PartialFailure: result.FailedCount > 0,
		Message:        fmt.Sprintf("手动发货完成: 成功%d个, 失败%d个", result.SuccessCount, result.FailedCount),
		// Results 保留逐订单兼容字段，便于旧客户端展示失败原因。
		SuccessCount: result.SuccessCount, FailedCount: result.FailedCount, Results: result.Results,
	})
}

// manualReviewGift 处理单个订单评价赠品手动补发；无请求体，业务规则全部在应用层。
func (s *Server) manualReviewGift(w http.ResponseWriter, r *http.Request) {
	// sess 是当前登录会话，用于订单归属校验。
	sess := auth.SessionFromContext(r.Context())
	// result、err 是评价赠品补发用例结果和错误。
	result, err := s.orders().ManualReviewGift(r.Context(), orderapp.ManualReviewGiftRequest{UserID: sess.UserID, OrderID: chi.URLParam(r, "order_id")})
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, manualReviewGiftResponseDTO{Success: true, OrderID: result.OrderID, SentCount: result.SentCount, Status: result.Status, Message: result.Message})
	case errors.Is(err, orderapp.ErrNotFound):
		writeErr(w, http.StatusNotFound, "订单不存在")
	case errors.Is(err, orderapp.ErrForbidden):
		writeErr(w, http.StatusForbidden, "无权操作此订单")
	case errors.Is(err, orderapp.ErrReviewGiftUnavailable):
		writeInternalErr(w, r, http.StatusServiceUnavailable, err.Error(), err)
	case errors.Is(err, orderapp.ErrReviewGiftRejected):
		writeInternalErr(w, r, http.StatusConflict, err.Error(), err)
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "评价赠品补发失败", err)
	}
}

// reassignOrder 处理互拍错绑订单的人工改挂；仅改本地归属，不发起平台请求。
func (s *Server) reassignOrder(w http.ResponseWriter, r *http.Request) {
	// req 保存具名改挂请求。
	var req reassignOrderRequestDTO
	// err 是改挂请求体解码错误。
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// sess 是当前登录会话，用于订单与账号归属校验。
	sess := auth.SessionFromContext(r.Context())
	// result、err 是改挂用例结果和错误。
	result, err := s.orders().Reassign(r.Context(), orderapp.ReassignRequest{
		UserID:         sess.UserID,
		OrderID:        chi.URLParam(r, "order_id"),
		TargetCookieID: req.TargetCookieID,
		Confirm:        req.Confirm,
	})
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, reassignOrderResponseDTO{
			Success: true, OrderID: result.OrderID, OldCookieID: result.OldCookieID, NewCookieID: result.NewCookieID,
			CardsAlreadyDelivered: result.CardsAlreadyDelivered, Message: result.Message,
		})
	case errors.Is(err, orderapp.ErrNotFound):
		writeErr(w, http.StatusNotFound, "订单不存在")
	case errors.Is(err, orderapp.ErrForbidden):
		writeErr(w, http.StatusForbidden, "无权操作此订单或目标账号")
	case errors.Is(err, orderapp.ErrReassignNotConfirmed):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, orderapp.ErrReassignConflict):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "订单改挂失败", err)
	}
}

// adjustOrderPrice 处理单个未付款订单改价；请求体 price 为元文本，业务规则全部在应用层。
func (s *Server) adjustOrderPrice(w http.ResponseWriter, r *http.Request) {
	// req 保存具名改价请求。
	var req adjustOrderPriceRequestDTO
	if // err 是请求体解码错误，格式错误统一返回 400。
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// sess 是当前登录会话，用于订单归属校验。
	sess := auth.SessionFromContext(r.Context())
	// result、err 是改价用例结果和错误。
	result, err := s.orders().AdjustPrice(r.Context(), orderapp.AdjustPriceRequest{UserID: sess.UserID, OrderID: chi.URLParam(r, "order_id"), Price: req.Price})
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, adjustOrderPriceResponseDTO{Success: true, OrderID: result.OrderID, Amount: result.Amount, Status: result.Status, Message: result.Message})
	case errors.Is(err, orderapp.ErrNotFound):
		writeErr(w, http.StatusNotFound, "订单不存在")
	case errors.Is(err, orderapp.ErrForbidden):
		writeErr(w, http.StatusForbidden, "无权操作此订单")
	case errors.Is(err, orderapp.ErrInvalidPrice):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, orderapp.ErrOrderNotAwaitingPayment):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, orderapp.ErrPriceAdjustUnavailable):
		writeInternalErr(w, r, http.StatusServiceUnavailable, err.Error(), err)
	case errors.Is(err, orderapp.ErrPriceAdjustRejected):
		writeInternalErr(w, r, http.StatusBadGateway, err.Error(), err)
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "订单改价失败", err)
	}
}

// importOrders 为旧客户端保留明确的退役响应；w 输出统一错误，r 不解析请求正文，也不执行订单写入。
func (s *Server) importOrders(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusNotImplemented, "人工插入订单功能已移除，请使用一键同步订单")
}

// atoiDefault 封装atoiDefault业务协调。
func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	// n、err 用于本次流程后续判断的n、err
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// isStableOrderStatus 封装isStable订单状态业务协调。
func isStableOrderStatus(status string) bool {
	switch status {
	case "shipped", "completed", "cancelled":
		return true
	default:
		return false
	}
}
