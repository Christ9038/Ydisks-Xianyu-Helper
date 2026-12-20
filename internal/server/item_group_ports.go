package server

import (
	"context"

	agentreplyapp "xianyu-go/internal/application/agentreply"
)

// ItemGroupsPort 定义商品分组（按用户隔离、每组独立 Agent 配置）能力。
type ItemGroupsPort interface {
	// List 返回该用户的全部商品分组。
	List(context.Context, int64) ([]agentreplyapp.Group, error)
	// Create 为该用户新建分组。
	Create(context.Context, int64, agentreplyapp.GroupDraft) (agentreplyapp.Group, error)
	// Update 全量更新该用户的分组配置。
	Update(context.Context, int64, string, agentreplyapp.GroupDraft) (agentreplyapp.Group, error)
	// Delete 删除分组，组内商品回到未分组。
	Delete(context.Context, int64, string) error
	// AssignItem 把单个商品移入分组，分组标识为空表示移出。
	AssignItem(context.Context, int64, string, string, string) error
	// AssignItems 批量改组商品，分组标识为空表示移出。
	AssignItems(context.Context, int64, []agentreplyapp.GroupItem, string) error
	// Rename 只修改分组名称。
	Rename(context.Context, int64, string, string) error
}
