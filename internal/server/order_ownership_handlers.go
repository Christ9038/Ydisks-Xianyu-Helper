package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/auth"
)

// orderOwnershipApprovalDTO 是错绑订单改挂确认的具名响应模型，不含旧归属、版本或任何凭证。
type orderOwnershipApprovalDTO struct {
	// OrderID 是被确认改挂的订单号。
	OrderID string `json:"order_id"`
	// TargetCookieID 是用户确认的真实卖家账号。
	TargetCookieID string `json:"target_cookie_id"`
	// ApprovedAt 是确认时间，Unix 秒。
	ApprovedAt int64 `json:"approved_at"`
}

// orderOwnershipApprovalRequestDTO 是改挂确认接口的具名请求 DTO。
type orderOwnershipApprovalRequestDTO struct {
	// TargetCookieID 是用户确认的真实卖家账号，必须属于当前用户且不是订单当前账号。
	TargetCookieID string `json:"target_cookie_id"`
}

// orderOwnershipApprovalResponseDTO 是改挂确认接口的具名响应 DTO。
type orderOwnershipApprovalResponseDTO struct {
	// Success 表示确认已保存。
	Success bool `json:"success"`
	// Data 是保存后的确认。
	Data orderOwnershipApprovalDTO `json:"data"`
}

// newOrderOwnershipApprovalDTO 把应用层确认转换为响应模型。
func newOrderOwnershipApprovalDTO(approval orderapp.OwnershipApproval) *orderOwnershipApprovalDTO {
	return &orderOwnershipApprovalDTO{OrderID: approval.OrderID, TargetCookieID: approval.TargetCookieID, ApprovedAt: approval.ApprovedAt}
}

// approveOrderOwnership 记录当前用户把错绑订单改挂到目标账号的确认；只写数据库，不请求平台。
// 实际迁移在目标账号下次一键同步、平台已售列表确认归属后执行。
func (s *Server) approveOrderOwnership(w http.ResponseWriter, r *http.Request) {
	// req 保存具名确认请求。
	var req orderOwnershipApprovalRequestDTO
	if // err 是请求体解码错误。
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// sess 是当前登录会话。
	sess := auth.SessionFromContext(r.Context())
	// approval、err 是确认用例结果。
	approval, err := s.orders().ApproveOwnership(r.Context(), sess.UserID, chi.URLParam(r, "order_id"), req.TargetCookieID)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, orderOwnershipApprovalResponseDTO{Success: true, Data: *newOrderOwnershipApprovalDTO(approval)})
	case errors.Is(err, orderapp.ErrNotFound), errors.Is(err, orderapp.ErrForbidden):
		writeErr(w, http.StatusNotFound, "订单不存在")
	case errors.Is(err, orderapp.ErrOwnershipApprovalTargetForbidden):
		writeErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, orderapp.ErrOwnershipApprovalSameAccount):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "保存改挂确认失败", err)
	}
}

// revokeOrderOwnership 撤销当前用户对订单的改挂确认，没有确认时幂等成功。
func (s *Server) revokeOrderOwnership(w http.ResponseWriter, r *http.Request) {
	// sess 是当前登录会话。
	sess := auth.SessionFromContext(r.Context())
	// err 是撤销用例结果。
	err := s.orders().RevokeOwnership(r.Context(), sess.UserID, chi.URLParam(r, "order_id"))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, operationResponse{Success: true})
	case errors.Is(err, orderapp.ErrNotFound), errors.Is(err, orderapp.ErrForbidden):
		writeErr(w, http.StatusNotFound, "订单不存在")
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "撤销改挂确认失败", err)
	}
}
