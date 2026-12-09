package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	accountapp "xianyu-go/internal/application/account"
	"xianyu-go/internal/auth"
)

// 本文件承载账号资料刷新端点：它会请求闲鱼，与 cookie_handlers.go 中账号列表和设置的本地读写按职责分开。

// refreshCookieProfile 主动刷新账号昵称/头像。列表接口不自动刷新，避免 100 个账号时对闲鱼打 100 次请求。
func (s *Server) refreshCookieProfile(w http.ResponseWriter, r *http.Request) {
	cid := chi.URLParam(r, "cid")                // cid 是请求路径中的账号 ID。
	sess := auth.SessionFromContext(r.Context()) // sess 是当前认证会话。
	// profile、err 用于本次流程后续判断的profile、err
	profile, err := s.accountProfileApplication().RefreshProfile(r.Context(), sess.UserID, cid)
	if err != nil {
		if errors.Is(err, accountapp.ErrForbidden) {
			writeErr(w, http.StatusForbidden, "无权限操作该账号")
			return
		}
		if errors.Is(err, accountapp.ErrNotFound) {
			// 旧路径将不存在与无权账号统一视为不可操作，保留既有客户端状态码兼容性。
			writeErr(w, http.StatusForbidden, "无权限操作该账号")
			return
		}
		writeInternalErr(w, r, http.StatusInternalServerError, "刷新账号资料失败", err)
		return
	}
	writeJSON(w, http.StatusOK, cookieProfileResponse{
		Success: profile.ErrorMessage == "", ID: cid, Nickname: profile.Nickname, AvatarURL: profile.AvatarURL, ProfileError: profile.ErrorMessage,
	})
}
