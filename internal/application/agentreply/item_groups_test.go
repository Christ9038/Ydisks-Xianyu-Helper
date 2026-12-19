package agentreply

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// fakeGroupRepository 是内存 GroupRepository，记录最近一次写入并返回预设分组。
type fakeGroupRepository struct {
	// owner 是账号所有者标识。
	owner int64
	// group 是 GetGroup 返回的预设分组；groupErr 非空时 GetGroup 返回该错误。
	group    Group
	groupErr error
	// created、updated 记录最近一次创建与更新收到的规整草稿。
	created *GroupDraft
	updated *GroupDraft
	// items 记录最近一次 SetGroupItems 收到的商品标识列表。
	items []string
	// assignedItem、assignedGroup 记录最近一次 AssignGroupItem 收到的商品与目标分组，assignedGroup 为空表示移出。
	assignedItem  string
	assignedGroup string
	// assignedItems 记录最近一次 AssignGroupItems 收到的商品列表，renamedName 记录最近一次 RenameGroup 的新名称。
	assignedItems []string
	renamedName   string
}

// CheckOwnership 返回预设所有者。
func (f *fakeGroupRepository) CheckOwnership(context.Context, int64, string) (AccountOwnership, error) {
	return AccountOwnership{OwnerID: f.owner}, nil
}

// ListGroups 返回只含预设分组的列表。
func (f *fakeGroupRepository) ListGroups(context.Context, string) ([]Group, error) {
	return []Group{f.group}, nil
}

// GetGroup 返回预设分组或预设错误。
func (f *fakeGroupRepository) GetGroup(context.Context, string, string) (Group, error) {
	return f.group, f.groupErr
}

// CreateGroup 记录草稿并返回带固定标识的分组。
func (f *fakeGroupRepository) CreateGroup(_ context.Context, cookieID string, draft GroupDraft) (Group, error) {
	f.created = &draft
	return Group{ID: "g1", CookieID: cookieID, Name: draft.Name, ItemIDs: []string{}}, nil
}

// UpdateGroup 记录草稿并返回预设分组。
func (f *fakeGroupRepository) UpdateGroup(_ context.Context, _, _ string, draft GroupDraft) (Group, error) {
	f.updated = &draft
	return f.group, nil
}

// DeleteGroup 直接成功，删除语义由仓储层测试覆盖。
func (f *fakeGroupRepository) DeleteGroup(context.Context, string, string) error { return nil }

// SetGroupItems 记录商品标识并返回预设分组。
func (f *fakeGroupRepository) SetGroupItems(_ context.Context, _, _ string, itemIDs []string) (Group, error) {
	f.items = itemIDs
	return f.group, nil
}

// AssignGroupItem 记录单商品改组目标并直接成功，分组存在性由仓储层测试覆盖。
func (f *fakeGroupRepository) AssignGroupItem(_ context.Context, _, itemID, groupID string) error {
	f.assignedItem, f.assignedGroup = itemID, groupID
	return nil
}

// AssignGroupItems 记录批量改组目标并直接成功，原子性由仓储层测试覆盖。
func (f *fakeGroupRepository) AssignGroupItems(_ context.Context, _ string, itemIDs []string, groupID string) error {
	f.assignedItems, f.assignedGroup = itemIDs, groupID
	return nil
}

// RenameGroup 记录新名称并直接成功，配置保留由仓储层测试覆盖。
func (f *fakeGroupRepository) RenameGroup(_ context.Context, _, _, name string) error {
	f.renamedName = name
	return nil
}

// TestItemGroupServiceValidation 验证分组草稿校验复用账号级规则：名称必填、启用需地址、
// 超时默认值与区间、协议默认值，以及归属校验。
func TestItemGroupServiceValidation(t *testing.T) {
	// repo 是账号所有者为 7 的内存分组仓储。
	repo := &fakeGroupRepository{owner: 7}
	// service 是被测分组服务。
	service := NewGroupService(repo)
	// ctx 是本用例共用的上下文。
	ctx := context.Background()
	// err 保存名称为空的创建错误，期望为参数错误。
	if _, err := service.Create(ctx, 7, "acc", GroupDraft{Enabled: true, EndpointURL: "https://a.example.com"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("名称为空应为参数错误: %v", err)
	}
	// err 保存启用但无地址的创建错误，期望为参数错误。
	if _, err := service.Create(ctx, 7, "acc", GroupDraft{Name: "组", Enabled: true}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("启用无地址应为参数错误: %v", err)
	}
	// err 保存超时越界的创建错误，期望为参数错误。
	if _, err := service.Create(ctx, 7, "acc", GroupDraft{Name: "组", RequestTimeoutSeconds: 1}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("超时越界应为参数错误: %v", err)
	}
	// err 保存未知协议的创建错误，期望为参数错误。
	if _, err := service.Create(ctx, 7, "acc", GroupDraft{Name: "组", Protocol: "bogus"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("未知协议应为参数错误: %v", err)
	}
	// err 保存跨用户创建的错误，期望为 ErrForbidden。
	if _, err := service.Create(ctx, 8, "acc", GroupDraft{Name: "组"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("跨用户应为 ErrForbidden: %v", err)
	}
	// group、err 保存合法创建的分组及错误；超时与协议应补默认值。
	group, err := service.Create(ctx, 7, "acc", GroupDraft{Name: " 领克组 ", Enabled: true, EndpointURL: "https://a.example.com"})
	if err != nil || group.ID != "g1" {
		t.Fatalf("合法创建应成功: %+v err=%v", group, err)
	}
	if repo.created == nil || repo.created.Name != "领克组" || repo.created.Protocol != ProtocolV1 ||
		repo.created.RequestTimeoutSeconds != DefaultRequestTimeoutSeconds || repo.created.MaxSessionSeconds != DefaultMaxSessionSeconds ||
		repo.created.TokenAction != TokenRetain {
		t.Fatalf("规整草稿异常: %+v", repo.created)
	}
}

// TestItemGroupServiceTokenReentryAndItems 验证更换地址来源时 retain 令牌被拒绝、
// 同来源可保存，以及成员标识去空白去重与空标识拒绝。
func TestItemGroupServiceTokenReentryAndItems(t *testing.T) {
	// repo 是已保存令牌且地址为 a.example.com 的内存分组仓储。
	repo := &fakeGroupRepository{owner: 7, group: Group{ID: "g1", CookieID: "acc", Name: "组",
		EndpointURL: "https://a.example.com/v1", TokenConfigured: true, ItemIDs: []string{}}}
	// service 是被测分组服务。
	service := NewGroupService(repo)
	// ctx 是本用例共用的上下文。
	ctx := context.Background()
	// err 保存更换域名且 retain 令牌的更新错误，期望为参数错误且不落库。
	if _, err := service.Update(ctx, 7, "acc", "g1", GroupDraft{Name: "组", Enabled: true, EndpointURL: "https://evil.example.com"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("换来源 retain 令牌应被拒绝: %v", err)
	}
	if repo.updated != nil {
		t.Fatal("被拒绝的更新不应落库")
	}
	// err 保存同域名改路径且 retain 令牌的更新错误，期望成功。
	if _, err := service.Update(ctx, 7, "acc", "g1", GroupDraft{Name: "组", Enabled: true, EndpointURL: "https://a.example.com/v2"}); err != nil {
		t.Fatalf("同来源改路径应成功: %v", err)
	}
	// err 保存更换域名但重新输入令牌的更新错误，期望成功。
	if _, err := service.Update(ctx, 7, "acc", "g1", GroupDraft{Name: "组", Enabled: true, EndpointURL: "https://b.example.com",
		TokenAction: TokenReplace, Token: "new-token"}); err != nil {
		t.Fatalf("换来源并重输令牌应成功: %v", err)
	}
	// err 保存成员列表含空标识的错误，期望为参数错误。
	if _, err := service.SetItems(ctx, 7, "acc", "g1", []string{"item-1", " "}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空商品标识应为参数错误: %v", err)
	}
	// err 保存成员去空白去重的设置错误，期望成功。
	if _, err := service.SetItems(ctx, 7, "acc", "g1", []string{" item-1 ", "item-1", "item-2"}); err != nil {
		t.Fatalf("成员设置应成功: %v", err)
	}
	if !slices.Equal(repo.items, []string{"item-1", "item-2"}) {
		t.Fatalf("成员应去空白去重: %v", repo.items)
	}
}

// TestItemGroupServiceAssignItem 验证单商品改组：标识去空白、空分组表示移出、
// 空商品标识与跨用户被拒绝且不落库。
func TestItemGroupServiceAssignItem(t *testing.T) {
	// repo 是账号所有者为 7 的内存分组仓储。
	repo := &fakeGroupRepository{owner: 7}
	// service 是被测分组服务。
	service := NewGroupService(repo)
	// ctx 是本用例共用的上下文。
	ctx := context.Background()
	// err 保存移入分组的错误，期望成功且标识已去空白。
	if err := service.AssignItem(ctx, 7, "acc", " item-1 ", " g1 "); err != nil {
		t.Fatalf("移入分组应成功: %v", err)
	}
	if repo.assignedItem != "item-1" || repo.assignedGroup != "g1" {
		t.Fatalf("改组目标异常: item=%q group=%q", repo.assignedItem, repo.assignedGroup)
	}
	// err 保存移出分组（空分组标识）的错误，期望成功。
	if err := service.AssignItem(ctx, 7, "acc", "item-1", ""); err != nil {
		t.Fatalf("移出分组应成功: %v", err)
	}
	if repo.assignedGroup != "" {
		t.Fatalf("移出时目标分组应为空: %q", repo.assignedGroup)
	}
	// err 保存空商品标识的错误，期望为参数错误。
	if err := service.AssignItem(ctx, 7, "acc", " ", "g1"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空商品标识应为参数错误: %v", err)
	}
	// err 保存跨用户改组的错误，期望为 ErrForbidden。
	if err := service.AssignItem(ctx, 8, "acc", "item-1", "g1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("跨用户应为 ErrForbidden: %v", err)
	}
}

// TestItemGroupServiceAssignItemsAndRename 验证批量改组与只改名：
// 标识去空白去重、空列表与空名称为参数错误、跨用户被拒绝。
func TestItemGroupServiceAssignItemsAndRename(t *testing.T) {
	// repo 是账号所有者为 7 的内存分组仓储。
	repo := &fakeGroupRepository{owner: 7}
	// service 是被测分组服务。
	service := NewGroupService(repo)
	// ctx 是本用例共用的上下文。
	ctx := context.Background()
	// err 保存批量移入的错误，期望成功且标识已去空白去重。
	if err := service.AssignItems(ctx, 7, "acc", []string{" item-1 ", "item-1", "item-2"}, " g1 "); err != nil {
		t.Fatalf("批量移入应成功: %v", err)
	}
	if !slices.Equal(repo.assignedItems, []string{"item-1", "item-2"}) || repo.assignedGroup != "g1" {
		t.Fatalf("批量改组目标异常: items=%v group=%q", repo.assignedItems, repo.assignedGroup)
	}
	// err 保存空商品列表的错误，期望为参数错误。
	if err := service.AssignItems(ctx, 7, "acc", nil, "g1"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空列表应为参数错误: %v", err)
	}
	// err 保存跨用户批量改组的错误，期望为 ErrForbidden。
	if err := service.AssignItems(ctx, 8, "acc", []string{"item-1"}, "g1"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("跨用户应为 ErrForbidden: %v", err)
	}
	// err 保存改名的错误，期望成功且名称已去空白。
	if err := service.Rename(ctx, 7, "acc", "g1", " 新名字 "); err != nil {
		t.Fatalf("改名应成功: %v", err)
	}
	if repo.renamedName != "新名字" {
		t.Fatalf("改名应去空白: %q", repo.renamedName)
	}
	// err 保存空名称改名的错误，期望为参数错误。
	if err := service.Rename(ctx, 7, "acc", "g1", " "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空名称应为参数错误: %v", err)
	}
}
