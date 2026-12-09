package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/auth"
)

// orderReviewGiftDTO 是人工补发评价赠品的具名结果，不含赠品内容或任何凭证。
type orderReviewGiftDTO struct {
	// Status 是补发结果：sent 表示已发送，queued 表示动作带延迟、已进入延迟队列。
	Status string `json:"status"`
	// StartedRules 是本次开始执行的评价赠品规则数量。
	StartedRules int `json:"started_rules"`
}

// orderReviewGiftResponseDTO 是人工补发评价赠品接口的具名响应 DTO。
type orderReviewGiftResponseDTO struct {
	// Success 表示补发已执行或已入队。
	Success bool `json:"success"`
	// Data 是补发结果。
	Data orderReviewGiftDTO `json:"data"`
}

// sendOrderReviewGift 在评价卡片漏收时为订单补发一次评价赠品；与评价卡片共用防重，同一订单同一规则最多发送一次，不请求 MTOP。
func (s *Server) sendOrderReviewGift(w http.ResponseWriter, r *http.Request) {
	// sess 是当前登录会话。
	sess := auth.SessionFromContext(r.Context())
	// outcome、err 是补发用例结果。
	outcome, err := s.orders().SendReviewGift(r.Context(), sess.UserID, chi.URLParam(r, "order_id"))
	switch {
	case err == nil:
		// status 区分立即发送与延迟入队。
		status := "sent"
		if outcome.Queued {
			status = "queued"
		}
		writeJSON(w, http.StatusOK, orderReviewGiftResponseDTO{Success: true, Data: orderReviewGiftDTO{Status: status, StartedRules: outcome.Started}})
	case errors.Is(err, orderapp.ErrNotFound), errors.Is(err, orderapp.ErrForbidden):
		writeErr(w, http.StatusNotFound, "订单不存在")
	case errors.Is(err, orderapp.ErrReviewGiftAlreadySent), errors.Is(err, orderapp.ErrReviewGiftRetryPending), errors.Is(err, orderapp.ErrReviewGiftNotEligible):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, orderapp.ErrReviewGiftNoRule):
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "补发评价赠品失败", err)
	}
}
