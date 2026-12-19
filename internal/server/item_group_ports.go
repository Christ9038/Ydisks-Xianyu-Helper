package server

import (
	"context"

	agentreplyapp "xianyu-go/internal/application/agentreply"
)

// ItemGroupsPort 定义商品分组（每组独立 Agent 配置）能力。
type ItemGroupsPort interface {
	List(context.Context, int64, string) ([]agentreplyapp.Group, error)
	Create(context.Context, int64, string, agentreplyapp.GroupDraft) (agentreplyapp.Group, error)
	Update(context.Context, int64, string, string, agentreplyapp.GroupDraft) (agentreplyapp.Group, error)
	Delete(context.Context, int64, string, string) error
	SetItems(context.Context, int64, string, string, []string) (agentreplyapp.Group, error)
	AssignItem(context.Context, int64, string, string, string) error
	AssignItems(context.Context, int64, string, []string, string) error
	Rename(context.Context, int64, string, string, string) error
}
