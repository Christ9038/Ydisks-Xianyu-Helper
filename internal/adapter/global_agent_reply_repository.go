package adapter

import (
	"context"
	"errors"

	agentreplyapp "xianyu-go/internal/application/agentreply"
	"xianyu-go/internal/db"
)

// GlobalAgentReplyRepository 适配个人配置表；key 只由应用服务从认证用户生成，不接受账号或外部目标用户字段。
type GlobalAgentReplyRepository struct {
	// store 仅在基础设施层保留，令牌不会进入配置摘要。
	store *db.Store
}

// Get 读取 key 对应的个人摘要，不查询账号 Cookie 或历史 AI 配置。
func (r *GlobalAgentReplyRepository) Get(ctx context.Context, key string) (agentreplyapp.Settings, error) {
	// row、err 是个人摘要和仓储错误，不含令牌。
	row, err := r.store.GlobalAgentReply.Get(ctx, key)
	if errors.Is(err, db.ErrNotFound) {
		return agentreplyapp.Settings{}, agentreplyapp.ErrConfigNotFound
	}
	return agentreplyapp.Settings{Enabled: row.Enabled, EndpointURL: row.EndpointURL, TokenConfigured: row.TokenConfigured,
		RequestTimeoutSeconds: row.RequestTimeoutSeconds, MaxSessionSeconds: row.MaxSessionSeconds, OrderContextEnabled: row.OrderContextEnabled,
		Protocol: row.Protocol, Model: row.Model, SystemPrompt: row.SystemPrompt}, err
}

// Save 把共用工作流已经补全的 draft 写入 key 对应的个人记录，令牌仅在此调用栈进入加密仓储。
func (r *GlobalAgentReplyRepository) Save(ctx context.Context, key string, draft agentreplyapp.Draft) error {
	return r.store.GlobalAgentReply.Upsert(ctx, key, db.AgentReplyWrite{Enabled: draft.Enabled, EndpointURL: draft.EndpointURL,
		RequestTimeoutSeconds: draft.RequestTimeoutSeconds, MaxSessionSeconds: draft.MaxSessionSeconds,
		OrderContextEnabled: *draft.OrderContextEnabled, Protocol: draft.Protocol, Model: *draft.Model, SystemPrompt: *draft.SystemPrompt,
		TokenAction: draft.TokenAction, Token: draft.Token})
}

// StoredToken 只供 key 对应的个人连接测试使用，不经配置 API 返回；尚未保存时不带令牌。
func (r *GlobalAgentReplyRepository) StoredToken(ctx context.Context, key string) (string, error) {
	// runtime、err 是敏感测试配置与查询错误，不得记录。
	runtime, err := r.store.GlobalAgentReply.RuntimeConfig(ctx, key)
	if errors.Is(err, db.ErrNotFound) {
		return "", nil
	}
	return runtime.Token, err
}
