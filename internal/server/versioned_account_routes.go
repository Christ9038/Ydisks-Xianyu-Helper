package server

import (
	"github.com/go-chi/chi/v5"

	"xianyu-go/internal/auth"
)

// mountVersionedAccounts 挂载账号摘要、详情和运行状态的 `/api/v1` 兼容入口。
func (s *Server) mountVersionedAccounts(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)
		r.Get("/api/v1/accounts", s.listCookies)
		r.Post("/api/v1/accounts", s.addCookie)
		r.Get("/api/v1/accounts/details", s.listCookieDetails)
		r.Get("/api/v1/accounts/runtime-status", s.listCookieRuntimeStatus)
		r.Put("/api/v1/accounts/proxy-assignment", s.assignAccountProxy)
		r.Get("/api/v1/account-proxies", s.listAccountProxies)
		r.Post("/api/v1/account-proxies", s.createAccountProxy)
		r.Put("/api/v1/account-proxies/{proxy_id}", s.updateAccountProxy)
		r.Delete("/api/v1/account-proxies/{proxy_id}", s.deleteAccountProxy)
		r.Post("/api/v1/account-proxies/{proxy_id}/test", s.testAccountProxy)
		r.Get("/api/v1/accounts/{cid}", s.getCookieDetails)
		r.Put("/api/v1/accounts/{cid}/status", s.setCookieStatus)
		r.Put("/api/v1/accounts/{cid}/settings", s.updateCookieSettings)
		r.Get("/api/v1/accounts/{cid}/long-login", s.getLongLoginSettings)
		r.Put("/api/v1/accounts/{cid}/long-login", s.setLongLoginSettings)
		r.Post("/api/v1/accounts/{cid}/refresh-profile", s.refreshCookieProfile)
		r.Post("/api/v1/accounts/{cid}/credential-verification", s.startCredentialVerification)
		r.Get("/api/v1/accounts/{cid}/auto-confirm", s.getCookieAutoConfirm)
		r.Put("/api/v1/accounts/{cid}/auto-confirm", s.setCookieAutoConfirm)
		r.Put("/api/v1/accounts/{cid}/remark", s.setCookieRemark)
		r.Get("/api/v1/accounts/{cid}/pause-duration", s.getCookiePauseDuration)
		r.Put("/api/v1/accounts/{cid}/pause-duration", s.setCookiePauseDuration)
		r.Put("/api/v1/accounts/{cid}", s.updateCookie)
		r.Delete("/api/v1/accounts/{cid}", s.deleteCookie)
		r.Put("/api/v1/accounts/{cid}/login-info", s.updateCookieLoginInfo)
	})
}
