package server

import (
	"mime"
	"net/http"
	"strings"
	"time"

	"xianyu-go/internal/auth"
)

// exportItems 导出当前用户的商品列表 CSV；cookie_id 可选，指定时必须属于当前用户。只读本地数据库，不请求平台。
func (s *Server) exportItems(w http.ResponseWriter, r *http.Request) {
	// sess 是当前登录会话。
	sess := auth.SessionFromContext(r.Context())
	// cookieID 是可选的账号筛选条件。
	cookieID := strings.TrimSpace(r.URL.Query().Get("cookie_id"))
	if cookieID != "" && !s.cookieOwnedByUser(r.Context(), sess.UserID, cookieID) {
		writeErr(w, http.StatusForbidden, "无权限操作该账号")
		return
	}
	// export、err 是应用层生成的导出文件及错误。
	export, err := s.itemCatalogApplication().ExportCSV(r.Context(), sess.UserID, cookieID, time.Now())
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "导出商品失败", err)
		return
	}
	w.Header().Set("Content-Type", export.ContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": export.Filename}))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(export.Body)
}
