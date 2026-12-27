package server

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	securityapp "xianyu-go/internal/application/security"
	"xianyu-go/internal/auth"
)

// mountVersionedSecurity 挂载安全中心（闲气值 + 违规记录）只读入口。
func (s *Server) mountVersionedSecurity(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(s.Auth.Middleware)
		r.Use(auth.RequireAuth)
		r.Get("/api/v1/security/violations", s.listSecurityViolations)
		r.Get("/api/v1/security/violations/detail", s.getSecurityViolationDetail)
	})
}

// listSecurityViolations 查询当前用户某账号的一页违规记录并附带闲气值。
func (s *Server) listSecurityViolations(w http.ResponseWriter, r *http.Request) {
	// sess 保存认证中间件提供的当前用户会话。
	sess := auth.SessionFromContext(r.Context())
	// result、err 保存安全中心查询结果及错误。
	result, err := s.securityApplication().FetchViolations(r.Context(), securityapp.Query{
		UserID:     sess.UserID,
		CookieID:   r.URL.Query().Get("cookie_id"),
		PageNumber: atoiDefault(r.URL.Query().Get("page"), 1),
		PageSize:   atoiDefault(r.URL.Query().Get("page_size"), 20),
		StatusList: r.URL.Query().Get("status"),
	})
	if err != nil {
		s.writeSecurityError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, securityListResponse{
		Success:  true,
		Score:    result.Score,
		Data:     result.Violations,
		Total:    result.Total,
		Page:     result.Page,
		PageSize: result.PageSize,
		HasNext:  result.HasNext,
	})
}

// securityListResponse 是违规列表查询的稳定 HTTP 响应。
type securityListResponse struct {
	Success  bool                    `json:"success"`
	Score    *int                    `json:"score"`
	Data     []securityapp.Violation `json:"data"`
	Total    int                     `json:"total"`
	Page     int                     `json:"page"`
	PageSize int                     `json:"page_size"`
	HasNext  bool                    `json:"has_next"`
}

// getSecurityViolationDetail 查询指定违规关联的商品名称与商品 ID。
func (s *Server) getSecurityViolationDetail(w http.ResponseWriter, r *http.Request) {
	// sess 保存认证中间件提供的当前用户会话。
	sess := auth.SessionFromContext(r.Context())
	// punishID、parseErr 是查询参数中的违规编号及其正整数解析结果。
	punishID, parseErr := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("punish_id")), 10, 64)
	if parseErr != nil || punishID <= 0 {
		s.writeSecurityError(w, r, securityapp.ErrInvalidPunishID)
		return
	}
	// result、err 保存违规详情查询结果及错误。
	result, err := s.securityApplication().FetchViolationDetail(r.Context(), securityapp.DetailQuery{
		UserID:   sess.UserID,
		CookieID: r.URL.Query().Get("cookie_id"),
		PunishID: punishID,
	})
	if err != nil {
		s.writeSecurityError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, securityDetailResponse{Success: true, Data: result})
}

// securityDetailResponse 是违规详情查询的稳定 HTTP 响应。
type securityDetailResponse struct {
	Success bool                        `json:"success"`
	Data    securityapp.ViolationDetail `json:"data"`
}

// writeSecurityError 把安全中心查询错误映射为稳定的 HTTP 状态。
func (s *Server) writeSecurityError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, securityapp.ErrNotOwned):
		writeErr(w, http.StatusForbidden, "无权限操作该账号")
	case errors.Is(err, securityapp.ErrInvalidPunishID):
		writeErr(w, http.StatusBadRequest, "缺少或无效的 punish_id 参数")
	case errors.Is(err, securityapp.ErrInvalidCookie), errors.Is(err, securityapp.ErrInvalidUser):
		writeErr(w, http.StatusBadRequest, "缺少 cookie_id 参数")
	case errors.Is(err, securityapp.ErrPlatform):
		writeInternalErr(w, r, http.StatusBadGateway, "安全中心平台请求失败", err)
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "查询违规记录失败", err)
	}
}
