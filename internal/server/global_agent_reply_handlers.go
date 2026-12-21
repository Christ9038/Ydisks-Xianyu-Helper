package server

import (
	"net/http"

	agentreplyapp "xianyu-go/internal/application/agentreply"
	"xianyu-go/internal/auth"
)

// globalAgentUserID 从 r 取得当前登录者，不接受目标用户；访问令牌不允许读写个人 Agent 或借用其已存令牌。
func globalAgentUserID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	// userID、ok 来自登录认证，不取 JSON、路径或查询参数。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return 0, false
	}
	if auth.APIKeyFromContext(r.Context()) != nil {
		writeErrRequest(w, r, http.StatusForbidden, "个人 Agent 仅支持登录会话")
		return 0, false
	}
	return userID, true
}

// getGlobalAgentReply 返回当前用户自己的 Agent 摘要；复用账号 DTO，但 cookie_id 固定为空，不含密钥。
func (s *Server) getGlobalAgentReply(w http.ResponseWriter, r *http.Request) {
	// userID、ok 是当前登录者及认证结果，管理员也不能在此跨用户读取。
	userID, ok := globalAgentUserID(w, r)
	if !ok {
		return
	}
	// settings、err 是本用户的配置摘要和查询错误。
	settings, err := s.agentReplyApplication().GetGlobal(r.Context(), userID)
	if err != nil {
		writeAgentReplyError(w, r, err, "查询个人 Agent 失败")
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, newAgentReplySettingsResponse(settings))
}

// setGlobalAgentReply 只保存当前用户的个人配置，正文沿用通用 Agent 的三态令牌和兼容字段。
func (s *Server) setGlobalAgentReply(w http.ResponseWriter, r *http.Request) {
	// userID、ok 来自会话，不能由请求体覆盖。
	userID, ok := globalAgentUserID(w, r)
	if !ok {
		return
	}
	// req 是现有通用 Agent 的具名请求 DTO。
	var req agentReplySettingsRequest
	// err 是外部 JSON 解析错误，不回显正文中的密钥。
	if err := decodeJSON(r, &req); err != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// settings、err 是共用工作流校验、保存后的非敏感摘要。
	settings, err := s.agentReplyApplication().UpdateGlobal(r.Context(), userID, agentreplyapp.Draft{
		Enabled: req.Enabled, EndpointURL: req.EndpointURL, RequestTimeoutSeconds: req.RequestTimeoutSeconds, MaxSessionSeconds: req.MaxSessionSeconds,
		OrderContextEnabled: req.OrderContextEnabled, Protocol: req.Protocol, Model: req.Model, SystemPrompt: req.SystemPrompt,
		TokenAction: req.Token.Action, Token: req.Token.Value})
	if err != nil {
		writeAgentReplyError(w, r, err, "保存个人 Agent 失败")
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, newAgentReplySettingsResponse(settings))
}

// testGlobalAgentReply 用当前用户草稿或已存令牌测试通用 Agent 协议，不启用配置、不发送买家消息。
func (s *Server) testGlobalAgentReply(w http.ResponseWriter, r *http.Request) {
	// userID、ok 是当前登录者和认证结果。
	userID, ok := globalAgentUserID(w, r)
	if !ok {
		return
	}
	// req 是通用 Agent 连接测试请求，不允许指定令牌所属用户。
	var req agentReplyTestRequest
	// err 是外部测试正文解析错误，失败时不发起出站请求。
	if err := decodeJSON(r, &req); err != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// result、err 是无敏感正文的测试摘要和输入错误。
	result, err := s.agentReplyApplication().TestGlobal(r.Context(), userID, agentreplyapp.TestInput{
		EndpointURL: req.EndpointURL, RequestTimeoutSeconds: req.RequestTimeoutSeconds, Protocol: req.Protocol, Model: req.Model,
		TokenAction: req.Token.Action, Token: req.Token.Value})
	if err != nil {
		writeAgentReplyError(w, r, err, "测试个人 Agent 失败")
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, agentReplyTestResponse{Status: result.Status, StatusCode: result.StatusCode, DurationMS: result.DurationMillis,
		Handled: result.Handled, Working: result.Working, ReplyCount: result.ReplyCount})
}
