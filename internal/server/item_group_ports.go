package server

import (
	"context"

	agentreplyapp "xianyu-go/internal/application/agentreply"
)

// ItemGroupsPort 定义商品分组（按用户隔离、每组独立 Agent 配置）能力。
type ItemGroupsPort interface {
	List(context.Context, int64) ([]agentreplyapp.Group, error)
	Create(context.Context, int64, agentreplyapp.GroupDraft) (agentreplyapp.Group, error)
	Update(context.Context, int64, string, agentreplyapp.GroupDraft) (agentreplyapp.Group, error)
	Delete(context.Context, int64, string) error
	AssignItem(context.Context, int64, string, string, string) error
	AssignItems(context.Context, int64, []agentreplyapp.GroupItem, string) error
	Rename(context.Context, int64, string, string) error
}
