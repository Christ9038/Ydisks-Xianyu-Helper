package server

import (
	"context"
	chatapp "xianyu-go/internal/application/chat"
)

// AttachHandoffs 保持既有纯 HTTP 展示桩没有运行时门禁的语义。
func (p *chatHandlerCoveragePort) AttachHandoffs(context.Context, []chatapp.Session) error {
	return nil
}

// TransferConversation 声明既有展示桩没有切换运行时，不能伪造成功。
func (p *chatHandlerCoveragePort) TransferConversation(context.Context, int64, string, string, string, string) (chatapp.Session, error) {
	return chatapp.Session{}, chatapp.ErrSessionUnavailable
}

// AttachHandoffs 保持契约基础桩不产生平台请求，不影响其原有消息展示契约。
func (p contractChatPort) AttachHandoffs(context.Context, []chatapp.Session) error { return nil }

// TransferConversation 声明基础契约桩未装配真实运行时。
func (p contractChatPort) TransferConversation(context.Context, int64, string, string, string, string) (chatapp.Session, error) {
	return chatapp.Session{}, chatapp.ErrSessionUnavailable
}
