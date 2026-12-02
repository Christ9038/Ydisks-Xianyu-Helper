package server

import (
	"context"
	"errors"
	"net/http"

	settingsapp "xianyu-go/internal/application/settings"
)

// NetworkAccessPort 定义局域网访问开关的读取与保存能力。
type NetworkAccessPort interface {
	Get(context.Context) (settingsapp.NetworkAccess, error)
	Set(context.Context, bool) (settingsapp.NetworkAccess, error)
}

// networkAccessResponse 是局域网访问状态的 HTTP 响应 DTO。
type networkAccessResponse struct {
	// Configurable 为 false 时前端不展示开关。
	Configurable bool `json:"configurable"`
	// AllowLANAccess 是已保存、下次启动生效的开关值。
	AllowLANAccess bool `json:"allow_lan_access"`
	// ListenAddr 是当前实际监听地址。
	ListenAddr string `json:"listen_addr"`
	// RestartRequired 表示需要重启服务才能让已保存的值生效。
	RestartRequired bool `json:"restart_required"`
}

// networkAccessUpdateRequest 是保存局域网访问开关的 HTTP 请求 DTO。
type networkAccessUpdateRequest struct {
	// AllowLANAccess 是目标开关值；使用指针区分缺省与显式 false。
	AllowLANAccess *bool `json:"allow_lan_access"`
}

// newNetworkAccessResponse 将应用层视图映射为响应 DTO。
func newNetworkAccessResponse(view settingsapp.NetworkAccess) networkAccessResponse {
	return networkAccessResponse{
		Configurable: view.Configurable, AllowLANAccess: view.AllowLANAccess,
		ListenAddr: view.ListenAddress, RestartRequired: view.RestartRequired,
	}
}

// getNetworkAccess 返回当前部署的局域网访问状态。
func (s *Server) getNetworkAccess(w http.ResponseWriter, r *http.Request) {
	// view、err 是应用层状态与读取错误。
	view, err := s.networkAccessApplication().Get(r.Context())
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	writeJSON(w, http.StatusOK, newNetworkAccessResponse(view))
}

// setNetworkAccess 保存局域网访问开关；不可配置的部署返回 409。
func (s *Server) setNetworkAccess(w http.ResponseWriter, r *http.Request) {
	// req 是解析后的开关请求。
	var req networkAccessUpdateRequest
	// decodeErr 是请求正文解析错误。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil || req.AllowLANAccess == nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// view、err 是保存后的状态与写入错误。
	view, err := s.networkAccessApplication().Set(r.Context(), *req.AllowLANAccess)
	if errors.Is(err, settingsapp.ErrNetworkAccessNotConfigurable) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "保存失败", err)
		return
	}
	s.Logger.InfoContext(r.Context(), "局域网访问开关已保存，重启服务后生效", "allow_lan_access", view.AllowLANAccess)
	writeJSON(w, http.StatusOK, newNetworkAccessResponse(view))
}

// networkAccessApplication 返回局域网访问开关用例。
func (server *Server) networkAccessApplication() NetworkAccessPort {
	return server.applicationServiceSet().networkAccess
}
