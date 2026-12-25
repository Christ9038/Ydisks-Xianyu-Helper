package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedSettingsCardNotificationRoutes 挂载设置、卡券和通知的 `/api/v1` 兼容入口。
func (s *Server) mountVersionedSettingsCardNotificationRoutes(r chi.Router) {
	// 公开系统设置只读取允许匿名访问的主题等配置。
	r.Get("/api/v1/settings/system/public", s.publicSettings)

	// 管理员设置入口保持旧路径的管理员权限边界。
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)
		r.Use(auth.RequireAdmin)
		r.Get("/api/v1/settings/system", s.allSettings)
		r.Put("/api/v1/settings/system", s.setSettings)
		r.Put("/api/v1/settings/system/{key}", s.setSetting)
		r.Get("/api/v1/settings/network-access", s.getNetworkAccess)
		r.Put("/api/v1/settings/network-access", s.setNetworkAccess)
		r.Post("/api/v1/settings/ai-models", s.listAIModels)
		r.Post("/api/v1/settings/ai-test", s.testAIConnection)
		r.Get("/api/v1/admin/notifications/outbox/uncertain", s.listAdminUncertainNotifications)
	})

	// 普通登录用户可访问账号 AI 设置、用户设置、卡券和通知资源。
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)

		r.Get("/api/v1/settings/ai-reply", s.listAIReply)
		r.Get("/api/v1/settings/ai-reply/{cookie_id}", s.getAIReply)
		r.Put("/api/v1/settings/ai-reply/{cookie_id}", s.setAIReply)
		r.Get("/api/v1/settings/user", s.listUserSettings)
		r.Put("/api/v1/settings/user/{key}", s.setUserSetting)
		r.Get("/api/v1/settings/user/{key}", s.getUserSetting)

		r.Get("/api/v1/cards", s.listCards)
		r.Post("/api/v1/cards", s.createCard)
		r.Post("/api/v1/cards/test-api", s.testCardAPI)
		r.Post("/api/v1/cards/batch", s.batchCreateCards)
		r.Post("/api/v1/cards/{card_id}/append-data", s.appendCardData)
		r.Post("/api/v1/cards/{card_id}/remove-data", s.removeCardData)
		r.Get("/api/v1/cards/{card_id}/api-editor", s.getCardAPIEditor)
		r.Get("/api/v1/cards/{card_id}/sale-records", s.listCardSaleRecords)
		r.Post("/api/v1/cards/{card_id}/sale-records", s.createManualCardSale)
		r.Put("/api/v1/cards/{card_id}/sale-records/{record_id}/cost", s.updateCardSaleCost)
		r.Post("/api/v1/cards/{card_id}/sale-records/cost-backfill/preview", s.previewCardSaleCosts)
		r.Post("/api/v1/cards/{card_id}/sale-records/cost-backfill", s.applyCardSaleCosts)
		r.Get("/api/v1/cards/{card_id}/export", s.exportCard)
		r.Get("/api/v1/cards/{card_id}/details", s.getCard)
		r.Get("/api/v1/cards/{card_id}", s.getCard)
		r.Put("/api/v1/cards/{card_id}", s.updateCard)
		r.Delete("/api/v1/cards/{card_id}", s.deleteCard)

		r.Get("/api/v1/notifications/channels", s.listChannels)
		r.Get("/api/v1/notifications/channels/{channel_id}", s.getChannelEditor)
		r.Post("/api/v1/notifications/channels", s.createChannel)
		r.Put("/api/v1/notifications/channels/{channel_id}", s.updateChannel)
		r.Delete("/api/v1/notifications/channels/{channel_id}", s.deleteChannel)
		r.Post("/api/v1/notifications/channels/{channel_id}/test", s.testChannel)
		// 渠道侧绑定账号：整体替换某渠道绑定的账号集合，与账号管理里的“通知渠道绑定”读写同一份数据。
		r.Put("/api/v1/notifications/channels/{channel_id}/accounts", s.setChannelAccounts)
		// 飞书应用扫码绑定由普通登录用户发起，会话按用户隔离。
		r.Post("/api/v1/notifications/feishu-app/qr", s.startFeishuAppBinding)
		r.Get("/api/v1/notifications/feishu-app/qr/{session_id}", s.getFeishuAppBindingStatus)
		r.Get("/api/v1/notifications/messages", s.listMessageNotifications)
		r.Get("/api/v1/notifications/outbox/uncertain", s.listUncertainNotifications)
		r.Delete("/api/v1/notifications/messages/account/{cid}", s.deleteAccountNotifications)
		r.Delete("/api/v1/notifications/messages/{notification_id}", s.deleteMessageNotification)
		r.Get("/api/v1/notifications/accounts/{cid}/bindings", s.getAccountBindings)
		r.Post("/api/v1/notifications/accounts/{cid}/bindings", s.setAccountBindings)
	})
}
