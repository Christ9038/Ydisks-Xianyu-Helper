package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedChatTaskRoutes 挂载聊天和账号任务的 `/api/v1` 兼容入口。
func (s *Server) mountVersionedChatTaskRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)

		r.Get("/api/v1/chat/sessions", s.listChatSessions)
		r.Put("/api/v1/chat/sessions/handoff", s.transferChatConversation)
		r.Delete("/api/v1/chat/sessions", s.deleteChatSession)
		r.Get("/api/v1/chat/messages", s.listChatMessages)
		r.Post("/api/v1/chat/messages", s.sendChatMessage)
		r.Post("/api/v1/chat/images", s.sendChatImage)
		r.Post("/api/v1/chat/library-images", s.sendChatLibraryImage)
		r.Get("/api/v1/chat/items", s.listChatItems)
		r.Post("/api/v1/chat/item-cards", s.sendChatItemCard)
		r.Post("/api/v1/chat/read", s.markChatRead)
		r.Get("/api/v1/chat/ws", s.chatWebSocket)
		r.Get("/api/v1/chat/quick-replies", s.listChatQuickReplies)
		r.Post("/api/v1/chat/quick-replies", s.createChatQuickReply)
		r.Delete("/api/v1/chat/quick-replies/{quick_reply_id}", s.deleteChatQuickReply)
		r.Get("/api/v1/chat/buyer-notes/{buyer_id}", s.getChatBuyerNote)
		r.Put("/api/v1/chat/manual-takeover/{cookie_id}", s.updateChatManualTakeover)
		r.Put("/api/v1/chat/buyer-notes/{buyer_id}", s.saveChatBuyerNote)
		r.Get("/api/v1/chat/orders", s.listChatOrders)

		r.Get("/api/v1/account-tasks/{cid}", s.getAccountTaskSettings)
		r.Put("/api/v1/account-tasks/{cid}", s.updateAccountTaskSettings)
		r.Get("/api/v1/account-tasks/{cid}/runs", s.listAccountTaskRuns)
		r.Post("/api/v1/account-tasks/{cid}/run", s.runAccountTask)
	})
}
