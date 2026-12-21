package adapter

import (
	"context"
	"errors"

	"xianyu-go/internal/account"
	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/engine"
)

// chatHandoffProvider 只访问 manager 中实际账号的现有 tracker，不持有凭证或第二份门禁。
type chatHandoffProvider struct {
	// manager 是进程内账号实例唯一来源。
	manager chatHandoffManager
}

// chatHandoffManager 是门禁适配器消费的账号实例查询能力，测试无需启动账号网络循环。
type chatHandoffManager interface {
	// GetInstance 只返回 accountID 对应的进程内实例，不查询平台。
	GetInstance(accountID string) (automation.MessageSender, bool)
}

// newChatHandoffProvider 在构造时处理未装配 manager，避免把类型化 nil 保存为非空接口。
func newChatHandoffProvider(manager *account.Manager) chatapp.HandoffProvider {
	if manager == nil {
		return chatHandoffProvider{}
	}
	return chatHandoffProvider{manager: manager}
}

// runtime 按 accountID 解析门禁窄能力，不发网络请求；缺少账号返回 ErrOffline。
func (p chatHandoffProvider) runtime(accountID string) (interface {
	ConversationHandoffs(context.Context, []string) ([]engine.ConversationHandoff, error)
	TransferConversation(context.Context, string, string, string) (engine.ConversationHandoff, error)
}, error) {
	if p.manager == nil {
		return nil, chatapp.ErrOffline
	}
	// instance、ok 是指定账号当前运行实例。
	instance, ok := p.manager.GetInstance(accountID)
	if !ok {
		return nil, chatapp.ErrOffline
	}
	// runtime、supported 是生产账号提供的可选门禁能力。
	runtime, supported := instance.(interface {
		ConversationHandoffs(context.Context, []string) ([]engine.ConversationHandoff, error)
		TransferConversation(context.Context, string, string, string) (engine.ConversationHandoff, error)
	})
	if !supported {
		return nil, chatapp.ErrOffline
	}
	return runtime, nil
}

// ReadMany 一次返回 accountID 下 chatIDs 的本地门禁（同序），账号级配置只读一次，不调用平台客户端。
func (p chatHandoffProvider) ReadMany(ctx context.Context, accountID string, chatIDs []string) ([]chatapp.Handoff, error) {
	// runtime、err 是实际账号窄端口及离线错误。
	runtime, err := p.runtime(accountID)
	if err != nil {
		return nil, err
	}
	// states、readErr 是账号 tracker 快照与配置读取错误。
	states, readErr := runtime.ConversationHandoffs(ctx, chatIDs)
	if readErr != nil {
		return nil, readErr
	}
	// result 是转换后的应用层快照，与输入同序。
	result := make([]chatapp.Handoff, 0, len(states))
	// state 是单个会话的引擎快照。
	for _, state := range states {
		result = append(result, applicationHandoff(state))
	}
	return result, nil
}

// Transfer 修改唯一 tracker 的 mode 并按 version 防止旧请求恢复新接管。
func (p chatHandoffProvider) Transfer(ctx context.Context, accountID, chatID, mode, version string) (chatapp.Handoff, error) {
	// runtime、err 是真实账号门禁端口。
	runtime, err := p.runtime(accountID)
	if err != nil {
		return chatapp.Handoff{}, err
	}
	// state、transferErr 是切换结果，冲突映射成应用层稳定错误。
	state, transferErr := runtime.TransferConversation(ctx, chatID, mode, version)
	if errors.Is(transferErr, engine.ErrHandoffConflict) {
		transferErr = chatapp.ErrHandoffConflict
	}
	if errors.Is(transferErr, engine.ErrHandoffCapacity) {
		transferErr = chatapp.ErrHandoffCapacity
	}
	return applicationHandoff(state), transferErr
}

// applicationHandoff 转换 state 的非敏感字段，不暴露运行时对象。
func applicationHandoff(state engine.ConversationHandoff) chatapp.Handoff {
	return chatapp.Handoff{Paused: state.Paused, Explicit: state.Explicit, ResumeAt: state.ResumeAt, Version: state.Version, Scope: state.Scope}
}
