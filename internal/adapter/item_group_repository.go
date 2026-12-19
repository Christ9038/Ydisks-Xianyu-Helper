package adapter

import (
	"context"
	"errors"

	agentreplyapp "xianyu-go/internal/application/agentreply"
	"xianyu-go/internal/db"
)

// ItemGroupRepository 将商品分组数据库仓储适配为应用层消费者定义的 Port；
// 账号所有权判断复用 AgentReplyRepository 的非敏感实现。
type ItemGroupRepository struct {
	// AgentReplyRepository 提供 CheckOwnership 与数据库聚合入口。
	*AgentReplyRepository
}

// NewItemGroupRepository 创建商品分组数据库适配器。
func NewItemGroupRepository(store *db.Store) *ItemGroupRepository {
	return &ItemGroupRepository{AgentReplyRepository: NewAgentReplyRepository(store)}
}

// validate 确认适配器依赖已注入（含分组仓储）。
func (r *ItemGroupRepository) validate() error {
	if r == nil || r.AgentReplyRepository == nil || r.store == nil || r.store.ItemGroups == nil || r.store.Cookies == nil {
		return errors.New("商品分组数据库依赖未初始化")
	}
	return nil
}

// toGroup 把数据库分组摘要转换为应用层摘要；两者都不包含令牌。
func toGroup(row db.ItemGroup) agentreplyapp.Group {
	// itemIDs 是成员商品标识列表；数据库层保证非 nil，这里再兜底一次保证应用层契约。
	itemIDs := row.ItemIDs
	if itemIDs == nil {
		itemIDs = []string{}
	}
	return agentreplyapp.Group{
		ID: row.ID, CookieID: row.CookieID, Name: row.Name, Enabled: row.Enabled, EndpointURL: row.EndpointURL,
		TokenConfigured: row.TokenConfigured, RequestTimeoutSeconds: row.RequestTimeoutSeconds,
		MaxSessionSeconds: row.MaxSessionSeconds, OrderContextEnabled: row.OrderContextEnabled,
		Protocol: row.Protocol, Model: row.Model, SystemPrompt: row.SystemPrompt, ItemIDs: itemIDs,
	}
}

// toGroupWrite 把应用层分组草稿转换为数据库写入命令；令牌明文只在本调用栈内传给仓储加密。
func toGroupWrite(draft agentreplyapp.GroupDraft) db.ItemGroupWrite {
	return db.ItemGroupWrite{
		Name: draft.Name,
		AgentReplyWrite: db.AgentReplyWrite{
			Enabled: draft.Enabled, EndpointURL: draft.EndpointURL, RequestTimeoutSeconds: draft.RequestTimeoutSeconds,
			MaxSessionSeconds: draft.MaxSessionSeconds, OrderContextEnabled: draft.OrderContextEnabled,
			Protocol: draft.Protocol, Model: draft.Model, SystemPrompt: draft.SystemPrompt,
			TokenAction: draft.TokenAction, Token: draft.Token,
		},
	}
}

// mapGroupErr 把数据库 ErrNotFound 转换为应用层 ErrGroupNotFound，其余错误原样返回。
func mapGroupErr(err error) error {
	if errors.Is(err, db.ErrNotFound) {
		return agentreplyapp.ErrGroupNotFound
	}
	return err
}

// ListGroups 返回账号的全部商品分组（含成员）。
func (r *ItemGroupRepository) ListGroups(ctx context.Context, cookieID string) ([]agentreplyapp.Group, error) {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// rows、err 保存数据库分组摘要列表及读取错误。
	rows, err := r.store.ItemGroups.List(ctx, cookieID)
	if err != nil {
		return nil, err
	}
	// groups 保存转换后的应用层摘要列表，初始化为空切片保证序列化为 []。
	groups := make([]agentreplyapp.Group, 0, len(rows))
	// row 表示当前遍历的数据库分组摘要。
	for _, row := range rows {
		groups = append(groups, toGroup(row))
	}
	return groups, nil
}

// GetGroup 读取单个分组摘要（含成员）；不存在返回 ErrGroupNotFound。
func (r *ItemGroupRepository) GetGroup(ctx context.Context, cookieID, groupID string) (agentreplyapp.Group, error) {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return agentreplyapp.Group{}, err
	}
	// row、err 保存数据库分组摘要及读取错误。
	row, err := r.store.ItemGroups.Get(ctx, cookieID, groupID)
	if err != nil {
		return agentreplyapp.Group{}, mapGroupErr(err)
	}
	return toGroup(row), nil
}

// CreateGroup 新建分组并返回摘要；令牌按 draft.TokenAction 处理。
func (r *ItemGroupRepository) CreateGroup(ctx context.Context, cookieID string, draft agentreplyapp.GroupDraft) (agentreplyapp.Group, error) {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return agentreplyapp.Group{}, err
	}
	// row、err 保存新建分组的数据库摘要及写入错误。
	row, err := r.store.ItemGroups.Create(ctx, cookieID, toGroupWrite(draft))
	if err != nil {
		return agentreplyapp.Group{}, err
	}
	return toGroup(row), nil
}

// UpdateGroup 全量更新分组并返回摘要；不存在返回 ErrGroupNotFound。
func (r *ItemGroupRepository) UpdateGroup(ctx context.Context, cookieID, groupID string, draft agentreplyapp.GroupDraft) (agentreplyapp.Group, error) {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return agentreplyapp.Group{}, err
	}
	// row、err 保存更新后分组的数据库摘要及写入错误。
	row, err := r.store.ItemGroups.Update(ctx, cookieID, groupID, toGroupWrite(draft))
	if err != nil {
		return agentreplyapp.Group{}, mapGroupErr(err)
	}
	return toGroup(row), nil
}

// DeleteGroup 删除分组及其成员关系；不存在返回 ErrGroupNotFound。
func (r *ItemGroupRepository) DeleteGroup(ctx context.Context, cookieID, groupID string) error {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return err
	}
	return mapGroupErr(r.store.ItemGroups.Delete(ctx, cookieID, groupID))
}

// SetGroupItems 把分组成员替换为 itemIDs 并返回摘要；不存在返回 ErrGroupNotFound。
func (r *ItemGroupRepository) SetGroupItems(ctx context.Context, cookieID, groupID string, itemIDs []string) (agentreplyapp.Group, error) {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return agentreplyapp.Group{}, err
	}
	// row、err 保存成员替换后分组的数据库摘要及写入错误。
	row, err := r.store.ItemGroups.SetItems(ctx, cookieID, groupID, itemIDs)
	if err != nil {
		return agentreplyapp.Group{}, mapGroupErr(err)
	}
	return toGroup(row), nil
}

// AssignGroupItem 把单个商品移入指定分组，groupID 为空表示移出全部分组；分组不存在返回 ErrGroupNotFound。
func (r *ItemGroupRepository) AssignGroupItem(ctx context.Context, cookieID, itemID, groupID string) error {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return err
	}
	return mapGroupErr(r.store.ItemGroups.AssignItem(ctx, cookieID, itemID, groupID))
}

// AssignGroupItems 把多个商品批量移入指定分组，groupID 为空表示批量移出全部分组；分组不存在返回 ErrGroupNotFound。
func (r *ItemGroupRepository) AssignGroupItems(ctx context.Context, cookieID string, itemIDs []string, groupID string) error {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return err
	}
	return mapGroupErr(r.store.ItemGroups.AssignItems(ctx, cookieID, itemIDs, groupID))
}

// RenameGroup 只修改分组名称，不触碰 Agent 配置与成员；不存在返回 ErrGroupNotFound。
func (r *ItemGroupRepository) RenameGroup(ctx context.Context, cookieID, groupID, name string) error {
	// err 表示适配器依赖未装配的错误，非空时直接返回。
	if err := r.validate(); err != nil {
		return err
	}
	return mapGroupErr(r.store.ItemGroups.Rename(ctx, cookieID, groupID, name))
}

var _ agentreplyapp.GroupRepository = (*ItemGroupRepository)(nil)
