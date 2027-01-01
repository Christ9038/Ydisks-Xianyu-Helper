package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedItems 挂载商品列表、详情、发布、更新和删除的 `/api/v1` 兼容入口。
func (s *Server) mountVersionedItems(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)
		r.Get("/api/v1/items", s.listItems)
		r.Get("/api/v1/items/export", s.exportItems)
		r.Get("/api/v1/items/cookie/{cookie_id}", s.listItemsByCookie)
		r.Get("/api/v1/items/{cookie_id}/{item_id}", s.getItem)
		r.Post("/api/v1/items/{cookie_id}/{item_id}/unpublish", s.unpublishItem)
		r.Get("/api/v1/items/{cookie_id}/{item_id}/stock", s.getItemStock)
		r.Put("/api/v1/items/{cookie_id}/{item_id}/stock", s.updateItemStock)
		r.Put("/api/v1/items/{cookie_id}/{item_id}/images", s.replaceItemImages)
		r.Get("/api/v1/items/{cookie_id}/{item_id}/ai-settings", s.getItemAISettings)
		r.Post("/api/v1/items/{cookie_id}", s.createItem)
		r.Post("/api/v1/items/publish", s.publishItem)
		r.Put("/api/v1/items/{cookie_id}/{item_id}", s.updateItem)
		r.Put("/api/v1/items/{cookie_id}/{item_id}/ai-settings", s.updateItemAISettings)
		r.Put("/api/v1/items/{cookie_id}/{item_id}/group", s.assignItemGroup)
		r.Put("/api/v1/items/group/batch", s.assignItemsGroupBatch)
		r.Delete("/api/v1/items/{cookie_id}/{item_id}", s.deleteItem)
		r.Put("/api/v1/items/{cookie_id}/{item_id}/multi-spec", s.setItemMultiSpec)
		r.Put("/api/v1/items/{cookie_id}/{item_id}/multi-quantity-delivery", s.setItemMultiQuantity)
	})
}
