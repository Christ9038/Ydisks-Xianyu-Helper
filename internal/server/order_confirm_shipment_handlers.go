package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/auth"
)

// orderFulfillmentPort 是订单应用端口中按订单补做履约动作的部分：交付后确认发货与补发评价赠品。
type orderFulfillmentPort interface {
	// ConfirmShipment 在外部系统交付内容后登记一次确认发货，不在请求内调用平台。
	ConfirmShipment(ctx context.Context, userID int64, orderID string) error
	// SendReviewGift 在评价卡片漏收时为订单补发一次评价赠品，与评价卡片共用防重。
	SendReviewGift(ctx context.Context, userID int64, orderID string) (orderapp.ReviewGiftOutcome, error)
}

// orderConfirmShipmentResponseDTO 是交付后确认发货接口的具名响应 DTO。
type orderConfirmShipmentResponseDTO struct {
	// OrderID 是已登记的平台订单号。
	OrderID string `json:"order_id"`
	// Status 固定为 queued：只表示已登记，确认结果需要稍后查询订单状态。
	Status string `json:"status"`
}

// confirmOrderShipment 为外部系统已交付内容的订单登记一次确认发货；登记不请求平台，重复请求不会重复确认。
func (s *Server) confirmOrderShipment(w http.ResponseWriter, r *http.Request) {
	// orderID 是路径中的平台订单号。
	orderID := chi.URLParam(r, "order_id")
	// err 是登记用例结果。
	err := s.orders().ConfirmShipment(r.Context(), auth.SessionFromContext(r.Context()).UserID, orderID)
	// rejection 是订单或账号条件不满足时带稳定错误码的原因。
	var rejection *orderapp.ConfirmShipmentRejection
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, orderConfirmShipmentResponseDTO{OrderID: orderID, Status: "queued"})
	case errors.Is(err, orderapp.ErrNotFound), errors.Is(err, orderapp.ErrForbidden):
		writeErrRequest(w, r, http.StatusNotFound, "订单不存在")
	case errors.As(err, &rejection):
		writeErrCode(w, http.StatusConflict, rejection.Code, rejection.Reason, middleware.GetReqID(r.Context()))
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "登记确认发货失败", err)
	}
}
