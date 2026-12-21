package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedReplyRoutes 挂载关键词回复、指定商品回复和默认回复的 `/api/v1` 兼容入口。
func (s *Server) mountVersionedReplyRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)

		// 指定商品回复使用独立资源前缀，避免与账号级关键词规则混淆。
		r.Get("/api/v1/reply-rules/items", s.listItemReplies)
		r.Get("/api/v1/reply-rules/items/{cookie_id}/{item_id}", s.getItemReply)
		r.Put("/api/v1/reply-rules/items/{cookie_id}/{item_id}", s.setItemReply)
		r.Delete("/api/v1/reply-rules/items/{cookie_id}/{item_id}", s.deleteItemReply)

		// 商品首次回复：按规则增删改，发送记录按账号清理。
		r.Get("/api/v1/reply-rules/greetings", s.listItemGreetings)
		r.Post("/api/v1/reply-rules/greetings", s.createItemGreeting)
		r.Put("/api/v1/reply-rules/greetings/{id}", s.updateItemGreeting)
		r.Delete("/api/v1/reply-rules/greetings/{id}", s.deleteItemGreeting)
		r.Post("/api/v1/reply-rules/greetings/clear-records/{cookie_id}", s.clearItemGreetingRecords)

		// 账号外部 Agent 回复配置与连接测试。
		// 个人全局 Agent 使用独立资源；只按登录用户选择记录，不放宽系统设置的管理员权限。
		r.Get("/api/v1/global-agent-reply", s.getGlobalAgentReply)
		r.Put("/api/v1/global-agent-reply", s.setGlobalAgentReply)
		r.Post("/api/v1/global-agent-reply/test", s.testGlobalAgentReply)
		r.Get("/api/v1/agent-replies/{cookie_id}", s.getAgentReply)
		r.Put("/api/v1/agent-replies/{cookie_id}", s.setAgentReply)
		r.Post("/api/v1/agent-replies/{cookie_id}/test", s.testAgentReply)

		// 商品分组：按用户隔离、每组独立 Agent 配置，成员可跨账号，命中分组的商品优先使用分组配置。
		r.Get("/api/v1/item-groups", s.listItemGroups)
		r.Post("/api/v1/item-groups", s.createItemGroup)
		r.Put("/api/v1/item-groups/{group_id}", s.updateItemGroup)
		r.Delete("/api/v1/item-groups/{group_id}", s.deleteItemGroup)
		r.Put("/api/v1/item-groups/{group_id}/name", s.renameItemGroup)

		// 关键词规则保留基础、商品和类型三种旧响应语义。
		r.Get("/api/v1/reply-rules/{cid}", s.listKeywords)
		r.Post("/api/v1/reply-rules/{cid}", s.addKeyword)
		r.Get("/api/v1/reply-rules/{cid}/items", s.listKeywordsWithItemID)
		r.Post("/api/v1/reply-rules/{cid}/items", s.addKeywordWithItemID)
		r.Get("/api/v1/reply-rules/{cid}/typed", s.listKeywordsWithType)
		r.Put("/api/v1/reply-rules/{cid}/typed/{id}", s.updateKeywordByID)
		r.Delete("/api/v1/reply-rules/{cid}/typed/{id}", s.deleteKeywordByID)
		r.Delete("/api/v1/reply-rules/{cid}/index/{index}", s.deleteKeyword)

		// 默认回复的列表、单账号配置和记录清理统一使用默认回复资源前缀。
		r.Get("/api/v1/default-replies", s.listDefaultRepliesMap)
		r.Get("/api/v1/default-replies/list", s.listDefaultReplies)
		r.Get("/api/v1/default-replies/{cid}", s.getDefaultReply)
		r.Put("/api/v1/default-replies/{cid}", s.setDefaultReply)
		r.Delete("/api/v1/default-replies/{cid}", s.deleteDefaultReply)
		r.Post("/api/v1/default-replies/{cid}/clear-records", s.clearDefaultReplyRecords)
	})
}
