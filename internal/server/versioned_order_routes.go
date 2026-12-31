package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedOrders 挂载订单列表、详情和更新的 `/api/v1` 兼容入口。
func (s *Server) mountVersionedOrders(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)
		r.Get("/api/v1/orders", s.listOrders)
		r.Get("/api/v1/orders/{order_id}", s.getOrder)
		r.Get("/api/v1/orders/{order_id}/delivered-cards", s.getOrderDeliveredCards)
		r.Put("/api/v1/orders/{order_id}", s.updateOrder)
		r.Delete("/api/v1/orders/{order_id}", s.deleteOrder)
		s.mountOrderRefreshJobRoutes(r, "/api/v1")
		r.Post("/api/v1/orders/manual-ship", s.manualShipOrders)
		r.Post("/api/v1/orders/import", s.importOrders)
		r.Post("/api/v1/orders/{order_id}/refresh", s.refreshSingleOrder)
		r.Post("/api/v1/orders/{order_id}/adjust-price", s.adjustOrderPrice)
		r.Post("/api/v1/orders/{order_id}/ownership-approval", s.approveOrderOwnership)
		r.Delete("/api/v1/orders/{order_id}/ownership-approval", s.revokeOrderOwnership)
		r.Post("/api/v1/orders/{order_id}/confirm-shipment", s.confirmOrderShipment)
		r.Post("/api/v1/orders/{order_id}/review-gift", s.sendOrderReviewGift)
	})
}
