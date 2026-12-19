package db

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
)

// groupMembers 把同一账号的商品标识列表转换为成员列表，供成员断言使用。
func groupMembers(account string, itemIDs ...string) []ItemGroupMember {
	// members 是转换后的成员列表，初始化为空切片与仓储返回形态一致。
	members := make([]ItemGroupMember, 0, len(itemIDs))
	// itemID 表示当前遍历的商品标识。
	for _, itemID := range itemIDs {
		members = append(members, ItemGroupMember{CookieID: account, ItemID: itemID})
	}
	return members
}

// assignGroupMembers 把成员批量移入分组并返回更新后的摘要，失败直接终止测试。
func assignGroupMembers(t *testing.T, store *Store, groupID string, members []ItemGroupMember) ItemGroup {
	t.Helper()
	// ctx 是批量改组与读回摘要共用的上下文。
	ctx := context.Background()
	// err 保存批量改组的错误。
	if err := store.ItemGroups.AssignItems(ctx, members, groupID); err != nil {
		t.Fatal(err)
	}
	// group、err 保存读回的分组摘要及读取错误。
	group, err := store.ItemGroups.Get(ctx, groupID)
	if err != nil {
		t.Fatal(err)
	}
	return group
}

// TestItemGroupLifecycle 验证分组创建、列表、更新、令牌三态、跨账号成员与移动、删除，
// 以及删除账号只级联清理该账号成员、全局分组本身保留。
func TestItemGroupLifecycle(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "item-group-test-key")
	// store、account 是带一个账号的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// groups、err 保存无分组时列表结果及错误，期望为空切片。
	groups, err := store.ItemGroups.List(ctx)
	if err != nil || groups == nil || len(groups) != 0 {
		t.Fatalf("无分组应返回空切片: %+v err=%v", groups, err)
	}
	// group、err 保存新建分组摘要及错误；令牌以 replace 写入。
	group, err := store.ItemGroups.Create(ctx, ItemGroupWrite{
		Name: " 领克组 ",
		AgentReplyWrite: AgentReplyWrite{Enabled: true, EndpointURL: " https://group.example.com/v1 ",
			RequestTimeoutSeconds: 10, MaxSessionSeconds: 60, OrderContextEnabled: true,
			Protocol: AgentProtocolFastGPT, TokenAction: AgentTokenReplace, Token: " group-token "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if group.ID == "" || group.Name != "领克组" || !group.Enabled || group.EndpointURL != "https://group.example.com/v1" ||
		!group.TokenConfigured || !group.OrderContextEnabled || group.Protocol != AgentProtocolFastGPT ||
		group.Items == nil || len(group.Items) != 0 {
		t.Fatalf("新建分组摘要异常: %+v", group)
	}
	// 数据库中令牌必须是密文。
	// raw 保存库中令牌原文，用于断言已加密。
	var raw string
	// err 保存读取库中令牌原文的查询错误。
	if err := store.DB.QueryRow(`SELECT auth_token FROM item_groups WHERE id=?`, group.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw == "group-token" || !strings.HasPrefix(raw, encryptedValuePrefix) {
		t.Fatalf("分组令牌未加密: %q", raw)
	}
	// other、err 保存第二个分组（禁用、未配地址与令牌）摘要及错误。
	other, err := store.ItemGroups.Create(ctx, ItemGroupWrite{
		Name:            "代部署组",
		AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120},
	})
	if err != nil {
		t.Fatal(err)
	}
	if other.Enabled || other.TokenConfigured || other.Protocol != AgentProtocolV1 {
		t.Fatalf("默认分组摘要异常: %+v", other)
	}
	// 成员归组：先把两个商品放入第一组，再把其中一个移入第二组。
	group = assignGroupMembers(t, store, group.ID, groupMembers(account, "item-2", "item-1"))
	if !slices.Equal(group.Items, groupMembers(account, "item-1", "item-2")) {
		t.Fatalf("成员应按账号与标识排序返回: %+v", group.Items)
	}
	other = assignGroupMembers(t, store, other.ID, groupMembers(account, "item-2"))
	if group, err = store.ItemGroups.Get(ctx, group.ID); err != nil || !slices.Equal(group.Items, groupMembers(account, "item-1")) {
		t.Fatalf("商品移入其他分组后原组应只剩 item-1: %+v err=%v", group.Items, err)
	}
	// 列表包含两个分组及各自成员。
	if groups, err = store.ItemGroups.List(ctx); err != nil || len(groups) != 2 {
		t.Fatalf("列表应有两个分组: %+v err=%v", groups, err)
	}
	// retain 更新不改令牌；clear 清空令牌；未知命令被拒绝。
	if group, err = store.ItemGroups.Update(ctx, group.ID, ItemGroupWrite{
		Name:            "领克组改名",
		AgentReplyWrite: AgentReplyWrite{Enabled: false, EndpointURL: "https://group.example.com/v2", RequestTimeoutSeconds: 15, MaxSessionSeconds: 120},
	}); err != nil || group.Name != "领克组改名" || !group.TokenConfigured || group.Enabled {
		t.Fatalf("retain 更新异常: %+v err=%v", group, err)
	}
	if group, err = store.ItemGroups.Update(ctx, group.ID, ItemGroupWrite{
		Name:            "领克组改名",
		AgentReplyWrite: AgentReplyWrite{EndpointURL: "https://group.example.com/v2", RequestTimeoutSeconds: 15, MaxSessionSeconds: 120, TokenAction: AgentTokenClear},
	}); err != nil || group.TokenConfigured {
		t.Fatalf("clear 后不应有令牌: %+v err=%v", group, err)
	}
	// err 保存未知令牌命令的更新错误，期望非空。
	if _, err := store.ItemGroups.Update(ctx, group.ID, ItemGroupWrite{
		Name:            "领克组改名",
		AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120, TokenAction: "bogus"},
	}); err == nil {
		t.Fatal("未知令牌命令应失败")
	}
	// 不存在的分组：Get/Update/Delete/AssignItems 都返回 ErrNotFound。
	// err 保存读取不存在分组的错误，期望为 ErrNotFound。
	if _, err := store.ItemGroups.Get(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组 Get 应返回 ErrNotFound: %v", err)
	}
	// err 保存更新不存在分组的错误，期望为 ErrNotFound。
	if _, err := store.ItemGroups.Update(ctx, "missing", ItemGroupWrite{Name: "x", AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组 Update 应返回 ErrNotFound: %v", err)
	}
	// err 保存删除不存在分组的错误，期望为 ErrNotFound。
	if err := store.ItemGroups.Delete(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组 Delete 应返回 ErrNotFound: %v", err)
	}
	// err 保存往不存在分组批量归组的错误，期望为 ErrNotFound。
	if err := store.ItemGroups.AssignItems(ctx, groupMembers(account, "item-9"), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组 AssignItems 应返回 ErrNotFound: %v", err)
	}
	// 批量移出成员后商品回到未分组。
	if err := store.ItemGroups.AssignItems(ctx, groupMembers(account, "item-1"), ""); err != nil {
		t.Fatal(err)
	}
	if group, err = store.ItemGroups.Get(ctx, group.ID); err != nil || len(group.Items) != 0 {
		t.Fatalf("移出成员异常: %+v err=%v", group.Items, err)
	}
	// 删除第二组连带删除成员关系，商品回到未分组。
	if err := store.ItemGroups.Delete(ctx, other.ID); err != nil {
		t.Fatal(err)
	}
	// found 表示 item-2 删除分组后是否仍命中分组，期望为 false。
	if _, found, err := store.ItemGroups.RuntimeConfigForItem(ctx, account, "item-2"); err != nil || found {
		t.Fatalf("删除分组后商品应未分组: found=%v err=%v", found, err)
	}
	// 跨账号成员：第二个账号的商品可进同一全局分组，列表同时看到两个账号的成员。
	// ownerID 保存测试账号所有者标识，第二个账号挂在同一用户下。
	var ownerID int64
	// err 保存读取测试账号所有者的错误。
	if err := store.DB.QueryRow(`SELECT user_id FROM cookies WHERE id=?`, account).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	// err 保存保存第二个测试账号的错误。
	if err := store.Cookies.Save(ctx, "agent-account-2", "unb=2", ownerID); err != nil {
		t.Fatal(err)
	}
	group = assignGroupMembers(t, store, group.ID, []ItemGroupMember{
		{CookieID: account, ItemID: "item-1"}, {CookieID: "agent-account-2", ItemID: "item-1"}})
	if !slices.Equal(group.Items, []ItemGroupMember{
		{CookieID: account, ItemID: "item-1"}, {CookieID: "agent-account-2", ItemID: "item-1"}}) {
		t.Fatalf("跨账号成员异常: %+v", group.Items)
	}
	// 删除账号只级联清理该账号的成员行，全局分组与另一账号成员保留。
	if _, err := store.DB.Exec(`DELETE FROM cookies WHERE id=?`, account); err != nil {
		t.Fatal(err)
	}
	if group, err = store.ItemGroups.Get(ctx, group.ID); err != nil ||
		!slices.Equal(group.Items, groupMembers("agent-account-2", "item-1")) {
		t.Fatalf("删账号后分组应保留且只剩另一账号成员: %+v err=%v", group.Items, err)
	}
}

// TestItemGroupRuntimeConfigForItem 验证按商品路由查询：命中返回分组运行时配置（含解密令牌），
// 未分组与空标识返回 found=false，禁用分组仍返回 found=true，由引擎判定未配置而回退账号级。
func TestItemGroupRuntimeConfigForItem(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "item-group-runtime-key")
	// store、account 是带一个账号的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// group、err 保存启用分组摘要及创建错误。
	group, err := store.ItemGroups.Create(ctx, ItemGroupWrite{
		Name: "启用组",
		AgentReplyWrite: AgentReplyWrite{Enabled: true, EndpointURL: "https://group.example.com", RequestTimeoutSeconds: 10,
			MaxSessionSeconds: 60, OrderContextEnabled: true, Protocol: AgentProtocolDify,
			TokenAction: AgentTokenReplace, Token: "runtime-token"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 把 item-1 放入启用组。
	assignGroupMembers(t, store, group.ID, groupMembers(account, "item-1"))
	// disabled、err 保存禁用分组摘要及创建错误。
	disabled, err := store.ItemGroups.Create(ctx, ItemGroupWrite{
		Name:            "禁用组",
		AgentReplyWrite: AgentReplyWrite{Enabled: false, EndpointURL: "https://disabled.example.com", RequestTimeoutSeconds: 15, MaxSessionSeconds: 120},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 把 item-2 放入禁用组。
	assignGroupMembers(t, store, disabled.ID, groupMembers(account, "item-2"))
	// runtime、found、err 保存命中启用组的运行时配置、是否命中及错误。
	runtime, found, err := store.ItemGroups.RuntimeConfigForItem(ctx, account, "item-1")
	if err != nil || !found || !runtime.Enabled || runtime.EndpointURL != "https://group.example.com" ||
		runtime.Token != "runtime-token" || runtime.RequestTimeout != 10*time.Second || runtime.MaxSession != time.Minute ||
		!runtime.OrderContextEnabled || runtime.Protocol != AgentProtocolDify {
		t.Fatalf("命中分组运行时配置异常: %+v found=%v err=%v", runtime, found, err)
	}
	// runtime、found、err 保存命中禁用组的运行时配置、是否命中及错误；禁用也必须 found=true。
	runtime, found, err = store.ItemGroups.RuntimeConfigForItem(ctx, account, "item-2")
	if err != nil || !found || runtime.Enabled {
		t.Fatalf("禁用分组应 found=true 且 Enabled=false: %+v found=%v err=%v", runtime, found, err)
	}
	// found、err 保存未分组商品的命中结果及错误，期望 found=false。
	if _, found, err := store.ItemGroups.RuntimeConfigForItem(ctx, account, "item-unknown"); err != nil || found {
		t.Fatalf("未分组商品应 found=false: found=%v err=%v", found, err)
	}
	// found、err 保存空商品标识的命中结果及错误，期望 found=false。
	if _, found, err := store.ItemGroups.RuntimeConfigForItem(ctx, account, ""); err != nil || found {
		t.Fatalf("空商品标识应 found=false: found=%v err=%v", found, err)
	}
	// found、err 保存其他账号同名商品的命中结果及错误：成员按 (账号, 商品) 区分，期望 found=false。
	if _, found, err := store.ItemGroups.RuntimeConfigForItem(ctx, "other-account", "item-1"); err != nil || found {
		t.Fatalf("其他账号同名商品应 found=false: found=%v err=%v", found, err)
	}
}

// TestItemGroupLegacyTokenMigration 验证启用数据密钥后明文分组令牌被升级为密文且可解密。
func TestItemGroupLegacyTokenMigration(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "")
	// store、account 是未启用数据密钥的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// group、err 保存明文令牌分组摘要及创建错误。
	group, err := store.ItemGroups.Create(ctx, ItemGroupWrite{
		Name: "旧令牌组",
		AgentReplyWrite: AgentReplyWrite{Enabled: true, EndpointURL: "http://127.0.0.1:1", RequestTimeoutSeconds: 15,
			MaxSessionSeconds: 120, TokenAction: AgentTokenReplace, Token: "legacy-group-token"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 把 item-1 放入旧令牌组。
	assignGroupMembers(t, store, group.ID, groupMembers(account, "item-1"))
	t.Setenv("XIANYU_DATA_KEY", "item-group-migration-key")
	// upgraded 是启用密钥后的新仓储，升级函数通过它读取 codec。
	upgraded := NewStore(store.DB, DialectSQLite)
	// err 保存启用密钥后升级旧明文令牌的错误。
	if err := upgraded.EncryptLegacySecrets(ctx); err != nil {
		t.Fatal(err)
	}
	// raw 保存库中令牌原文，用于断言已加密。
	var raw string
	// err 保存读取令牌原文的查询错误。
	if err := store.DB.QueryRow(`SELECT auth_token FROM item_groups WHERE id=?`, group.ID).Scan(&raw); err != nil || !strings.HasPrefix(raw, encryptedValuePrefix) {
		t.Fatalf("明文分组令牌应被升级: raw=%q err=%v", raw, err)
	}
	// runtime、found、err 保存升级后的运行时配置、是否命中及错误，期望得到原明文。
	runtime, found, err := upgraded.ItemGroups.RuntimeConfigForItem(ctx, account, "item-1")
	if err != nil || !found || runtime.Token != "legacy-group-token" {
		t.Fatalf("升级后应可解密: %+v found=%v err=%v", runtime, found, err)
	}
}

// TestItemGroupAssignItemAndTemplateGroup 验证单商品改组（移入、跨组移动、移出、分组不存在不改原关系）、
// 分组存在性判断，以及商品模板 item_group_id 的保存与更新往返。
func TestItemGroupAssignItemAndTemplateGroup(t *testing.T) {
	// store、account 是带一个账号的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// first、err 保存第一个分组摘要及创建错误。
	first, err := store.ItemGroups.Create(ctx, ItemGroupWrite{Name: "领克组",
		AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}})
	if err != nil {
		t.Fatal(err)
	}
	// second、err 保存第二个分组摘要及创建错误。
	second, err := store.ItemGroups.Create(ctx, ItemGroupWrite{Name: "代部署组",
		AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}})
	if err != nil {
		t.Fatal(err)
	}
	// 单商品移入第一组后成员可见，存在性判断为真；不存在与空标识为假。
	if err := store.ItemGroups.AssignItem(ctx, account, "item-1", first.ID); err != nil {
		t.Fatal(err)
	}
	// got、err 保存移入后第一组摘要及读取错误。
	got, err := store.ItemGroups.Get(ctx, first.ID)
	if err != nil || !slices.Equal(got.Items, groupMembers(account, "item-1")) {
		t.Fatalf("移入后成员异常: %+v err=%v", got.Items, err)
	}
	// exists、err 保存分组存在性判断结果及错误。
	exists, err := store.ItemGroups.GroupExists(ctx, first.ID)
	if err != nil || !exists {
		t.Fatalf("已创建分组应存在: exists=%v err=%v", exists, err)
	}
	// exists、err 保存不存在分组的判断结果及错误，期望为假且无错误。
	if exists, err = store.ItemGroups.GroupExists(ctx, "missing-group"); err != nil || exists {
		t.Fatalf("不存在分组应为假: exists=%v err=%v", exists, err)
	}
	// exists、err 保存空分组标识的判断结果及错误，期望为假且无错误。
	if exists, err = store.ItemGroups.GroupExists(ctx, ""); err != nil || exists {
		t.Fatalf("空分组标识应为假: exists=%v err=%v", exists, err)
	}
	// 移入不存在的分组返回 ErrNotFound 且原成员关系不变。
	if err := store.ItemGroups.AssignItem(ctx, account, "item-1", "missing-group"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("分组不存在应返回 ErrNotFound: %v", err)
	}
	if got, err = store.ItemGroups.Get(ctx, first.ID); err != nil || !slices.Equal(got.Items, groupMembers(account, "item-1")) {
		t.Fatalf("失败改组不应改变原成员: %+v err=%v", got.Items, err)
	}
	// 跨组移动后第一组为空、第二组含该商品；再移出后两组都为空。
	if err := store.ItemGroups.AssignItem(ctx, account, "item-1", second.ID); err != nil {
		t.Fatal(err)
	}
	if got, err = store.ItemGroups.Get(ctx, first.ID); err != nil || len(got.Items) != 0 {
		t.Fatalf("跨组移动后原组应为空: %+v err=%v", got.Items, err)
	}
	// err 保存移出全部分组的错误，期望成功。
	if err := store.ItemGroups.AssignItem(ctx, account, "item-1", ""); err != nil {
		t.Fatal(err)
	}
	if got, err = store.ItemGroups.Get(ctx, second.ID); err != nil || len(got.Items) != 0 {
		t.Fatalf("移出后分组应为空: %+v err=%v", got.Items, err)
	}
	// 模板绑定分组保存与更新往返：创建带分组、更新清空。
	// templateID、err 保存新建模板主键及创建错误。
	templateID, err := store.ProductTemplates.Create(ctx, ProductTemplate{UserID: 1, Name: "模板", Title: "商品", ItemGroupID: first.ID})
	if err != nil {
		t.Fatal(err)
	}
	// template、err 保存读回的模板及读取错误。
	template, err := store.ProductTemplates.Get(ctx, 1, templateID)
	if err != nil || template.ItemGroupID != first.ID {
		t.Fatalf("模板分组应往返保存: %+v err=%v", template, err)
	}
	template.ItemGroupID = ""
	// err 保存清空模板绑定分组的更新错误，期望成功。
	if err := store.ProductTemplates.Update(ctx, *template); err != nil {
		t.Fatal(err)
	}
	if template, err = store.ProductTemplates.Get(ctx, 1, templateID); err != nil || template.ItemGroupID != "" {
		t.Fatalf("模板分组应可清空: %+v err=%v", template, err)
	}
}

// TestItemGroupAssignItemsAndRename 验证批量改组的原子性（分组不存在时全部成员不变）、
// 批量移出，以及只改名不触碰 Agent 配置与成员。
func TestItemGroupAssignItemsAndRename(t *testing.T) {
	// store、account 是带一个账号的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// group、err 保存带 Agent 配置的分组摘要及创建错误。
	group, err := store.ItemGroups.Create(ctx, ItemGroupWrite{Name: "旧名",
		AgentReplyWrite: AgentReplyWrite{Enabled: true, EndpointURL: "https://agent.example.com", Protocol: "fastgpt",
			RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}})
	if err != nil {
		t.Fatal(err)
	}
	// 批量移入两件商品后成员齐全。
	if err := store.ItemGroups.AssignItems(ctx, groupMembers(account, "item-1", "item-2"), group.ID); err != nil {
		t.Fatal(err)
	}
	// got、err 保存批量移入后的分组摘要及读取错误。
	got, err := store.ItemGroups.Get(ctx, group.ID)
	if err != nil || !slices.Equal(got.Items, groupMembers(account, "item-1", "item-2")) {
		t.Fatalf("批量移入后成员异常: %+v err=%v", got.Items, err)
	}
	// 批量移入不存在的分组返回 ErrNotFound 且全部成员不变（原子性）。
	if err := store.ItemGroups.AssignItems(ctx, groupMembers(account, "item-1", "item-3"), "missing-group"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("分组不存在应返回 ErrNotFound: %v", err)
	}
	if got, err = store.ItemGroups.Get(ctx, group.ID); err != nil || !slices.Equal(got.Items, groupMembers(account, "item-1", "item-2")) {
		t.Fatalf("失败批量改组不应改变成员: %+v err=%v", got.Items, err)
	}
	// 只改名后名称更新，Agent 配置与成员保持不变。
	if err := store.ItemGroups.Rename(ctx, group.ID, "新名"); err != nil {
		t.Fatal(err)
	}
	if got, err = store.ItemGroups.Get(ctx, group.ID); err != nil || got.Name != "新名" ||
		!got.Enabled || got.EndpointURL != "https://agent.example.com" || got.Protocol != "fastgpt" ||
		!slices.Equal(got.Items, groupMembers(account, "item-1", "item-2")) {
		t.Fatalf("改名不应触碰配置与成员: %+v err=%v", got, err)
	}
	// 改不存在的分组返回 ErrNotFound。
	if err := store.ItemGroups.Rename(ctx, "missing-group", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("改不存在分组应返回 ErrNotFound: %v", err)
	}
	// 批量移出后分组为空。
	if err := store.ItemGroups.AssignItems(ctx, groupMembers(account, "item-1", "item-2"), ""); err != nil {
		t.Fatal(err)
	}
	if got, err = store.ItemGroups.Get(ctx, group.ID); err != nil || len(got.Items) != 0 {
		t.Fatalf("批量移出后分组应为空: %+v err=%v", got.Items, err)
	}
}

// TestItemGroupLegacyOwnerTokenReencryption 验证全局化前以原所属账号为 owner 的分组令牌密文，
// 在启动期敏感字段升级时被重加密为分组标识 owner，之后跨账号成员也能解密同一份配置。
func TestItemGroupLegacyOwnerTokenReencryption(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "item-group-legacy-owner-key")
	// store、account 是带一个账号的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// group、err 保存新建分组摘要及错误；先不带令牌，稍后手工写入旧格式密文。
	group, err := store.ItemGroups.Create(ctx, ItemGroupWrite{
		Name: "旧格式组",
		AgentReplyWrite: AgentReplyWrite{Enabled: true, EndpointURL: "https://group.example.com",
			RequestTimeoutSeconds: 15, MaxSessionSeconds: 120},
	})
	if err != nil {
		t.Fatal(err)
	}
	// legacyCipher、err 保存按全局化前规则（owner 为原所属账号）加密的令牌密文及错误。
	legacyCipher, err := store.ItemGroups.codec.encrypt(agentTokenScope, account, "legacy-owner-token")
	if err != nil {
		t.Fatal(err)
	}
	// err 保存把旧格式密文写入分组行的错误。
	if _, err := store.DB.Exec(`UPDATE item_groups SET auth_token=? WHERE id=?`, legacyCipher, group.ID); err != nil {
		t.Fatal(err)
	}
	// 第二个账号的商品进同一组，模拟全局化后的跨账号成员。
	// ownerID 保存测试账号所有者标识，第二个账号挂在同一用户下。
	var ownerID int64
	// err 保存读取测试账号所有者的错误。
	if err := store.DB.QueryRow(`SELECT user_id FROM cookies WHERE id=?`, account).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	// err 保存保存第二个测试账号的错误。
	if err := store.Cookies.Save(ctx, "agent-account-2", "unb=2", ownerID); err != nil {
		t.Fatal(err)
	}
	assignGroupMembers(t, store, group.ID, groupMembers("agent-account-2", "item-9"))
	// err 保存启动期敏感字段升级的错误；旧 owner 密文应被识别并重加密。
	if err := store.EncryptLegacySecrets(ctx); err != nil {
		t.Fatal(err)
	}
	// raw 保存升级后库中令牌原文，应已不是旧密文。
	var raw string
	// err 保存读取令牌原文的查询错误。
	if err := store.DB.QueryRow(`SELECT auth_token FROM item_groups WHERE id=?`, group.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw == legacyCipher || !strings.HasPrefix(raw, encryptedValuePrefix) {
		t.Fatalf("旧 owner 密文应被重加密: %q", raw)
	}
	// runtime、found、err 保存跨账号成员的运行时配置、是否命中及错误，期望得到原明文。
	runtime, found, err := store.ItemGroups.RuntimeConfigForItem(ctx, "agent-account-2", "item-9")
	if err != nil || !found || runtime.Token != "legacy-owner-token" {
		t.Fatalf("重加密后跨账号成员应可解密: %+v found=%v err=%v", runtime, found, err)
	}
}

// TestItemGroupGlobalMigrationDownUp 验证迁移 00081：升级去掉 item_groups.cookie_id 且保留
// 同名跨账号分组与全部成员；回滚恢复可空 cookie_id 并按成员账号回填、无成员留 NULL；再次升级数据不丢。
func TestItemGroupGlobalMigrationDownUp(t *testing.T) {
	// store、account 是带一个账号的隔离仓储及账号标识；打开时已升级到最新迁移。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// ownerID 保存测试账号所有者标识，第二个账号挂在同一用户下。
	var ownerID int64
	// err 保存读取测试账号所有者的错误。
	if err := store.DB.QueryRow(`SELECT user_id FROM cookies WHERE id=?`, account).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	// err 保存保存第二个测试账号的错误。
	if err := store.Cookies.Save(ctx, "agent-account-2", "unb=2", ownerID); err != nil {
		t.Fatal(err)
	}
	goose.SetBaseFS(migrationsFS)
	// err 保存设置 goose 方言的错误。
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	// 回退到 00080，在旧形态下写入两个同名分组（分属两个账号）与一个无成员分组。
	if err := goose.DownTo(store.DB, "migrations/sqlite", 80); err != nil {
		t.Fatalf("down to 80: %v", err)
	}
	// exec 执行旧形态夹具语句，失败直接终止测试。
	exec := func(query string, args ...any) {
		t.Helper()
		// err 保存夹具语句执行错误。
		if _, err := store.DB.ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO item_groups (id, cookie_id, name, enabled, endpoint_url) VALUES ('g-a', ?, '同名组', 1, 'https://a.example.com')`, account)
	exec(`INSERT INTO item_groups (id, cookie_id, name, enabled, endpoint_url) VALUES ('g-b', 'agent-account-2', '同名组', 0, '')`)
	exec(`INSERT INTO item_groups (id, cookie_id, name) VALUES ('g-empty', ?, '空组')`, account)
	exec(`INSERT INTO item_group_items (cookie_id, item_id, group_id) VALUES (?, 'item-1', 'g-a')`, account)
	exec(`INSERT INTO item_group_items (cookie_id, item_id, group_id) VALUES ('agent-account-2', 'item-2', 'g-b')`)
	// 升级到 00081：cookie_id 列消失，同名组不合并，成员关系不变。
	if err := goose.UpTo(store.DB, "migrations/sqlite", 81); err != nil {
		t.Fatalf("up to 81: %v", err)
	}
	if columnExists(t, store.DB, "item_groups", "cookie_id") {
		t.Fatal("升级后 item_groups 不应再有 cookie_id 列")
	}
	// groups、err 保存升级后的全部分组及读取错误。
	groups, err := store.ItemGroups.List(ctx)
	if err != nil || len(groups) != 3 {
		t.Fatalf("升级后应保留三个分组: %+v err=%v", groups, err)
	}
	// byID 按分组标识索引摘要，便于逐组断言成员。
	byID := make(map[string]ItemGroup, len(groups))
	// group 表示当前遍历的分组摘要。
	for _, group := range groups {
		byID[group.ID] = group
	}
	if !slices.Equal(byID["g-a"].Items, groupMembers(account, "item-1")) ||
		!slices.Equal(byID["g-b"].Items, groupMembers("agent-account-2", "item-2")) ||
		len(byID["g-empty"].Items) != 0 || byID["g-a"].Name != "同名组" || byID["g-b"].Name != "同名组" {
		t.Fatalf("升级后分组与成员异常: %+v", byID)
	}
	// 全局化后跨账号归组：把第二个账号的商品也放入 g-a。
	assignGroupMembers(t, store, "g-a", groupMembers("agent-account-2", "item-3"))
	// 回滚到 00080：cookie_id 恢复为可空列，有成员的组按最小成员账号回填，无成员留 NULL。
	if err := goose.DownTo(store.DB, "migrations/sqlite", 80); err != nil {
		t.Fatalf("down to 80 again: %v", err)
	}
	if !columnExists(t, store.DB, "item_groups", "cookie_id") {
		t.Fatal("回滚后 item_groups 应恢复 cookie_id 列")
	}
	// cookieOf 读取回滚后某分组的 cookie_id（可空），失败直接终止测试。
	cookieOf := func(groupID string) *string {
		t.Helper()
		// value 保存可空 cookie_id 的扫描结果。
		var value *string
		// err 保存读取 cookie_id 的查询错误。
		if err := store.DB.QueryRow(`SELECT cookie_id FROM item_groups WHERE id=?`, groupID).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	// filled 保存 g-a 回滚回填的账号；成员含两个账号，取最小值应为 account 或 agent-account-2 中较小者。
	filled := cookieOf("g-a")
	if filled == nil || (*filled != account && *filled != "agent-account-2") {
		t.Fatalf("有成员分组回滚应回填成员账号: %v", filled)
	}
	if cookieOf("g-empty") != nil {
		t.Fatal("无成员分组回滚 cookie_id 应为 NULL")
	}
	// 再次升级数据不丢：三个分组与跨账号成员都在。
	if err := goose.UpTo(store.DB, "migrations/sqlite", 81); err != nil {
		t.Fatalf("up to 81 again: %v", err)
	}
	// group、err 保存再次升级后 g-a 摘要及读取错误。
	group, err := store.ItemGroups.Get(ctx, "g-a")
	if err != nil || len(group.Items) != 2 {
		t.Fatalf("再次升级后跨账号成员应保留: %+v err=%v", group.Items, err)
	}
}
