package server

import (
	"context"
	"errors"
	"net/http"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/auth"
)

// chatHandoffPort 定义 HTTP 会话列表和切换动作消费的最小本地门禁能力。
type chatHandoffPort interface {
	// AttachHandoffs 为已授权分页附加实际账号门禁，不扩大范围或请求平台。
	AttachHandoffs(context.Context, []chatapp.Session) error
	// TransferConversation 按用户、真实账号和会话执行明确模式与版本的切换。
	TransferConversation(context.Context, int64, string, string, string, string) (chatapp.Session, error)
}

// chatHandoffDTO 是会话人工门禁的非敏感快照，未暂停不表示 Agent 已启用。
type chatHandoffDTO struct {
	// Paused 表示该会话的人工暂停是否生效。
	Paused bool `json:"paused"`
	// Explicit 表示是否由显式转人工动作暂停全部自动回复。
	Explicit bool `json:"explicit"`
	// ResumeAt 是 Unix 秒截止时间，0 表示手动恢复或未暂停。
	ResumeAt int64 `json:"resume_at"`
	// Version 是后续切换必须原样提交的会话代际。
	Version string `json:"version"`
	// Scope 为生效的 ai/all，未暂停为空。
	Scope string `json:"scope"`
}

// chatHandoffRequest 明确定位账号会话和转人工/转 AI 操作，版本阻止过期恢复。
type chatHandoffRequest struct {
	// AccountID 是实际会话账号，不是全部账号标签页。
	AccountID string `json:"account_id"`
	// ChatID 是该账号下的会话 ID。
	ChatID string `json:"chat_id"`
	// Mode 只允许 human 或 ai，两者都不发送消息。
	Mode string `json:"mode"`
	// Version 必须原样来自会话列表或上次切换响应。
	Version string `json:"version"`
}

// chatHandoffResponse 与会话列表使用同一摘要契约。
type chatHandoffResponse struct {
	// Session 是切换后指定账号会话的最新状态。
	Session chatSessionDTO `json:"session"`
}

// transferChatConversation 使用认证用户执行明确的接管动作；请求仅影响授权双键，错误使用统一信封。
func (s *Server) transferChatConversation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// request 是外部具名动作参数，不接受账号设置或平台凭证。
	var request chatHandoffRequest
	// decodeErr 表示外部 JSON 格式错误或请求体超限（decodeJSON 限制大小并拒绝多余内容），失败时不触及运行时。
	if decodeErr := decodeJSON(r, &request); decodeErr != nil {
		writeErr(w, http.StatusBadRequest, "接管参数无效")
		return
	}
	// session、err 是应用授权和门禁切换后的会话摘要。
	session, err := s.chatApplication().TransferConversation(r.Context(), auth.SessionFromContext(r.Context()).UserID, request.AccountID, request.ChatID, request.Mode, request.Version)
	if err != nil {
		switch {
		case errors.Is(err, chatapp.ErrInvalidInput):
			writeErr(w, http.StatusBadRequest, "接管参数无效")
		case errors.Is(err, chatapp.ErrSessionForbidden):
			writeErr(w, http.StatusForbidden, "无权访问该账号")
		case errors.Is(err, chatapp.ErrChatSessionNotFound):
			writeErr(w, http.StatusNotFound, "聊天会话不存在")
		case errors.Is(err, chatapp.ErrHandoffConflict):
			writeErr(w, http.StatusConflict, "会话接管状态已变化，请刷新后重试")
		case errors.Is(err, chatapp.ErrHandoffCapacity):
			writeErrCode(w, http.StatusConflict, "handoff_capacity_reached", chatapp.ErrHandoffCapacity.Error(), "")
		case errors.Is(err, chatapp.ErrOffline), errors.Is(err, chatapp.ErrSessionUnavailable):
			writeInternalErr(w, r, http.StatusServiceUnavailable, "账号运行时不可用", err)
		default:
			writeInternalErr(w, r, http.StatusInternalServerError, "切换会话接管失败", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, chatHandoffResponse{Session: newChatSessionDTOFromApplication(session)})
}
