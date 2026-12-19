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

// testGroupOwner 返回测试账号所属用户标识；夹具中的账号都属于同一用户。
func testGroupOwner(t *testing.T, store *Store) int64 {
	t.Helper()
	// ownerID 是现存任一测试账号的所有者标识。
	var ownerID int64
	// err 保存读取账号所有者的错误。
	if err := store.DB.QueryRow(`SELECT user_id FROM cookies ORDER BY id LIMIT 1`).Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	return ownerID
}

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
	if err := store.ItemGroups.AssignItems(ctx, testGroupOwner(t, store), members, groupID); err != nil {
		t.Fatal(err)
	}
	// group、err 保存读回的分组摘要及读取错误。
	group, err := store.ItemGroups.Get(ctx, testGroupOwner(t, store), groupID)
	if err != nil {
		t.Fatal(err)
	}
	return group
}

// TestItemGroupLifecycle 验证分组创建、列表、更新、令牌三态、跨账号成员与移动、删除，
// 以及删除账号只级联清理该账号成员、分组本身保留。
func TestItemGroupLifecycle(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "item-group-test-key")
	// store、account 是带一个账号的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// groups、err 保存无分组时列表结果及错误，期望为空切片。
	groups, err := store.ItemGroups.List(ctx, testGroupOwner(t, store))
	if err != nil || groups == nil || len(groups) != 0 {
		t.Fatalf("无分组应返回空切片: %+v err=%v", groups, err)
	}
	// group、err 保存新建分组摘要及错误；令牌以 replace 写入。
	group, err := store.ItemGroups.Create(ctx, testGroupOwner(t, store), ItemGroupWrite{
		Name: " 数码组 ",
		AgentReplyWrite: AgentReplyWrite{Enabled: true, EndpointURL: " https://group.example.com/v1 ",
			RequestTimeoutSeconds: 10, MaxSessionSeconds: 60, OrderContextEnabled: true,
			Protocol: AgentProtocolFastGPT, TokenAction: AgentTokenReplace, Token: " group-token "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if group.ID == "" || group.Name != "数码组" || !group.Enabled || group.EndpointURL != "https://group.example.com/v1" ||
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
	other, err := store.ItemGroups.Create(ctx, testGroupOwner(t, store), ItemGroupWrite{
		Name:            "服务组",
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
	if group, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), group.ID); err != nil || !slices.Equal(group.Items, groupMembers(account, "item-1")) {
		t.Fatalf("商品移入其他分组后原组应只剩 item-1: %+v err=%v", group.Items, err)
	}
	// 列表包含两个分组及各自成员。
	if groups, err = store.ItemGroups.List(ctx, testGroupOwner(t, store)); err != nil || len(groups) != 2 {
		t.Fatalf("列表应有两个分组: %+v err=%v", groups, err)
	}
	// retain 更新不改令牌；clear 清空令牌；未知命令被拒绝。
	if group, err = store.ItemGroups.Update(ctx, testGroupOwner(t, store), group.ID, ItemGroupWrite{
		Name:            "数码组改名",
		AgentReplyWrite: AgentReplyWrite{Enabled: false, EndpointURL: "https://group.example.com/v2", RequestTimeoutSeconds: 15, MaxSessionSeconds: 120},
	}); err != nil || group.Name != "数码组改名" || !group.TokenConfigured || group.Enabled {
		t.Fatalf("retain 更新异常: %+v err=%v", group, err)
	}
	if group, err = store.ItemGroups.Update(ctx, testGroupOwner(t, store), group.ID, ItemGroupWrite{
		Name:            "数码组改名",
		AgentReplyWrite: AgentReplyWrite{EndpointURL: "https://group.example.com/v2", RequestTimeoutSeconds: 15, MaxSessionSeconds: 120, TokenAction: AgentTokenClear},
	}); err != nil || group.TokenConfigured {
		t.Fatalf("clear 后不应有令牌: %+v err=%v", group, err)
	}
	// err 保存未知令牌命令的更新错误，期望非空。
	if _, err := store.ItemGroups.Update(ctx, testGroupOwner(t, store), group.ID, ItemGroupWrite{
		Name:            "数码组改名",
		AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120, TokenAction: "bogus"},
	}); err == nil {
		t.Fatal("未知令牌命令应失败")
	}
	// 不存在的分组：Get/Update/Delete/AssignItems 都返回 ErrNotFound。
	// err 保存读取不存在分组的错误，期望为 ErrNotFound。
	if _, err := store.ItemGroups.Get(ctx, testGroupOwner(t, store), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组 Get 应返回 ErrNotFound: %v", err)
	}
	// err 保存更新不存在分组的错误，期望为 ErrNotFound。
	if _, err := store.ItemGroups.Update(ctx, testGroupOwner(t, store), "missing", ItemGroupWrite{Name: "x", AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组 Update 应返回 ErrNotFound: %v", err)
	}
	// err 保存删除不存在分组的错误，期望为 ErrNotFound。
	if err := store.ItemGroups.Delete(ctx, testGroupOwner(t, store), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组 Delete 应返回 ErrNotFound: %v", err)
	}
	// err 保存往不存在分组批量归组的错误，期望为 ErrNotFound。
	if err := store.ItemGroups.AssignItems(ctx, testGroupOwner(t, store), groupMembers(account, "item-9"), "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在分组 AssignItems 应返回 ErrNotFound: %v", err)
	}
	// 批量移出成员后商品回到未分组。
	if err := store.ItemGroups.AssignItems(ctx, testGroupOwner(t, store), groupMembers(account, "item-1"), ""); err != nil {
		t.Fatal(err)
	}
	if group, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), group.ID); err != nil || len(group.Items) != 0 {
		t.Fatalf("移出成员异常: %+v err=%v", group.Items, err)
	}
	// 删除第二组连带删除成员关系，商品回到未分组。
	if err := store.ItemGroups.Delete(ctx, testGroupOwner(t, store), other.ID); err != nil {
		t.Fatal(err)
	}
	// found 表示 item-2 删除分组后是否仍命中分组，期望为 false。
	if _, found, err := store.ItemGroups.RuntimeConfigForItem(ctx, account, "item-2"); err != nil || found {
		t.Fatalf("删除分组后商品应未分组: found=%v err=%v", found, err)
	}
	// 跨账号成员：同一用户第二个账号的商品可进同一分组，列表同时看到两个账号的成员。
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
	// 删除账号只级联清理该账号的成员行，分组与另一账号成员保留。
	if _, err := store.DB.Exec(`DELETE FROM cookies WHERE id=?`, account); err != nil {
		t.Fatal(err)
	}
	if group, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), group.ID); err != nil ||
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
	group, err := store.ItemGroups.Create(ctx, testGroupOwner(t, store), ItemGroupWrite{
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
	disabled, err := store.ItemGroups.Create(ctx, testGroupOwner(t, store), ItemGroupWrite{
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
	group, err := store.ItemGroups.Create(ctx, testGroupOwner(t, store), ItemGroupWrite{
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
	first, err := store.ItemGroups.Create(ctx, testGroupOwner(t, store), ItemGroupWrite{Name: "数码组",
		AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}})
	if err != nil {
		t.Fatal(err)
	}
	// second、err 保存第二个分组摘要及创建错误。
	second, err := store.ItemGroups.Create(ctx, testGroupOwner(t, store), ItemGroupWrite{Name: "服务组",
		AgentReplyWrite: AgentReplyWrite{RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}})
	if err != nil {
		t.Fatal(err)
	}
	// 单商品移入第一组后成员可见，存在性判断为真；不存在与空标识为假。
	if err := store.ItemGroups.AssignItem(ctx, testGroupOwner(t, store), account, "item-1", first.ID); err != nil {
		t.Fatal(err)
	}
	// got、err 保存移入后第一组摘要及读取错误。
	got, err := store.ItemGroups.Get(ctx, testGroupOwner(t, store), first.ID)
	if err != nil || !slices.Equal(got.Items, groupMembers(account, "item-1")) {
		t.Fatalf("移入后成员异常: %+v err=%v", got.Items, err)
	}
	// exists、err 保存分组存在性判断结果及错误。
	exists, err := store.ItemGroups.GroupExists(ctx, testGroupOwner(t, store), first.ID)
	if err != nil || !exists {
		t.Fatalf("已创建分组应存在: exists=%v err=%v", exists, err)
	}
	// exists、err 保存不存在分组的判断结果及错误，期望为假且无错误。
	if exists, err = store.ItemGroups.GroupExists(ctx, testGroupOwner(t, store), "missing-group"); err != nil || exists {
		t.Fatalf("不存在分组应为假: exists=%v err=%v", exists, err)
	}
	// exists、err 保存空分组标识的判断结果及错误，期望为假且无错误。
	if exists, err = store.ItemGroups.GroupExists(ctx, testGroupOwner(t, store), ""); err != nil || exists {
		t.Fatalf("空分组标识应为假: exists=%v err=%v", exists, err)
	}
	// 移入不存在的分组返回 ErrNotFound 且原成员关系不变。
	if err := store.ItemGroups.AssignItem(ctx, testGroupOwner(t, store), account, "item-1", "missing-group"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("分组不存在应返回 ErrNotFound: %v", err)
	}
	if got, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), first.ID); err != nil || !slices.Equal(got.Items, groupMembers(account, "item-1")) {
		t.Fatalf("失败改组不应改变原成员: %+v err=%v", got.Items, err)
	}
	// 跨组移动后第一组为空、第二组含该商品；再移出后两组都为空。
	if err := store.ItemGroups.AssignItem(ctx, testGroupOwner(t, store), account, "item-1", second.ID); err != nil {
		t.Fatal(err)
	}
	if got, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), first.ID); err != nil || len(got.Items) != 0 {
		t.Fatalf("跨组移动后原组应为空: %+v err=%v", got.Items, err)
	}
	// err 保存移出全部分组的错误，期望成功。
	if err := store.ItemGroups.AssignItem(ctx, testGroupOwner(t, store), account, "item-1", ""); err != nil {
		t.Fatal(err)
	}
	if got, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), second.ID); err != nil || len(got.Items) != 0 {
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
	group, err := store.ItemGroups.Create(ctx, testGroupOwner(t, store), ItemGroupWrite{Name: "旧名",
		AgentReplyWrite: AgentReplyWrite{Enabled: true, EndpointURL: "https://agent.example.com", Protocol: "fastgpt",
			RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}})
	if err != nil {
		t.Fatal(err)
	}
	// 批量移入两件商品后成员齐全。
	if err := store.ItemGroups.AssignItems(ctx, testGroupOwner(t, store), groupMembers(account, "item-1", "item-2"), group.ID); err != nil {
		t.Fatal(err)
	}
	// got、err 保存批量移入后的分组摘要及读取错误。
	got, err := store.ItemGroups.Get(ctx, testGroupOwner(t, store), group.ID)
	if err != nil || !slices.Equal(got.Items, groupMembers(account, "item-1", "item-2")) {
		t.Fatalf("批量移入后成员异常: %+v err=%v", got.Items, err)
	}
	// 批量移入不存在的分组返回 ErrNotFound 且全部成员不变（原子性）。
	if err := store.ItemGroups.AssignItems(ctx, testGroupOwner(t, store), groupMembers(account, "item-1", "item-3"), "missing-group"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("分组不存在应返回 ErrNotFound: %v", err)
	}
	if got, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), group.ID); err != nil || !slices.Equal(got.Items, groupMembers(account, "item-1", "item-2")) {
		t.Fatalf("失败批量改组不应改变成员: %+v err=%v", got.Items, err)
	}
	// 只改名后名称更新，Agent 配置与成员保持不变。
	if err := store.ItemGroups.Rename(ctx, testGroupOwner(t, store), group.ID, "新名"); err != nil {
		t.Fatal(err)
	}
	if got, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), group.ID); err != nil || got.Name != "新名" ||
		!got.Enabled || got.EndpointURL != "https://agent.example.com" || got.Protocol != "fastgpt" ||
		!slices.Equal(got.Items, groupMembers(account, "item-1", "item-2")) {
		t.Fatalf("改名不应触碰配置与成员: %+v err=%v", got, err)
	}
	// 改不存在的分组返回 ErrNotFound。
	if err := store.ItemGroups.Rename(ctx, testGroupOwner(t, store), "missing-group", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("改不存在分组应返回 ErrNotFound: %v", err)
	}
	// 批量移出后分组为空。
	if err := store.ItemGroups.AssignItems(ctx, testGroupOwner(t, store), groupMembers(account, "item-1", "item-2"), ""); err != nil {
		t.Fatal(err)
	}
	if got, err = store.ItemGroups.Get(ctx, testGroupOwner(t, store), group.ID); err != nil || len(got.Items) != 0 {
		t.Fatalf("批量移出后分组应为空: %+v err=%v", got.Items, err)
	}
}

// TestItemGroupUserIsolation 验证分组按用户隔离：他人不可见、不可改、不可删，也不能把自己或对方的商品归入对方分组；
// 越权请求不改变任何配置与成员关系。
func TestItemGroupUserIsolation(t *testing.T) {
	// store、account 是带一个账号的隔离仓储及账号标识。
	store, account := newAgentReplyTestStore(t)
	// ctx 是本测试全部数据库操作共用的上下文。
	ctx := context.Background()
	// owner 是分组所属用户。
	owner := testGroupOwner(t, store)
	// err 保存创建第二个用户的错误。
	if _, err := store.Users.Create(ctx, "other-owner", "other@example.com", "password"); err != nil {
		t.Fatal(err)
	}
	// other、err 保存第二个用户及读取错误。
	other, err := store.Users.GetByUsername(ctx, "other-owner")
	if err != nil {
		t.Fatal(err)
	}
	// err 保存第二个用户账号的写入错误。
	if err := store.Cookies.Save(ctx, "other-account", "unb=2", other.ID); err != nil {
		t.Fatal(err)
	}
	// write 是两个用户共用的合法写入命令。
	write := ItemGroupWrite{Name: "甲的分组", AgentReplyWrite: AgentReplyWrite{Enabled: true,
		EndpointURL: "https://owner.example.com", RequestTimeoutSeconds: 15, MaxSessionSeconds: 120}}
	// group、err 保存第一个用户的分组及创建错误。
	group, err := store.ItemGroups.Create(ctx, owner, write)
	if err != nil {
		t.Fatal(err)
	}
	// err 保存所有者归组错误。
	if err := store.ItemGroups.AssignItem(ctx, owner, account, "item-1", group.ID); err != nil {
		t.Fatal(err)
	}
	// groups、err 保存他人列表结果，应为空。
	groups, err := store.ItemGroups.List(ctx, other.ID)
	if err != nil || len(groups) != 0 {
		t.Fatalf("他人不应看到分组: %+v err=%v", groups, err)
	}
	// exists、err 保存他人存在性判断，应为假。
	exists, err := store.ItemGroups.GroupExists(ctx, other.ID, group.ID)
	if err != nil || exists {
		t.Fatalf("他人分组应按不存在处理: %v %v", exists, err)
	}
	write.Name, write.EndpointURL = "被篡改", "https://attacker.example.com"
	// getErr 保存他人读取分组的错误。
	_, getErr := store.ItemGroups.Get(ctx, other.ID, group.ID)
	// updateErr 保存他人更新分组的错误。
	_, updateErr := store.ItemGroups.Update(ctx, other.ID, group.ID, write)
	// attempts 是他人全部越权操作的结果，必须一律为 ErrNotFound。
	attempts := map[string]error{
		"get":       getErr,
		"update":    updateErr,
		"rename":    store.ItemGroups.Rename(ctx, other.ID, group.ID, "被篡改"),
		"delete":    store.ItemGroups.Delete(ctx, other.ID, group.ID),
		"他人商品进对方分组": store.ItemGroups.AssignItem(ctx, other.ID, "other-account", "item-2", group.ID),
		"移出对方商品":    store.ItemGroups.AssignItem(ctx, other.ID, account, "item-1", ""),
		"对方商品进自己分组（用户与账号不匹配）": store.ItemGroups.AssignItem(ctx, owner, "other-account", "item-2", group.ID),
	}
	// name、attempt 表示当前越权场景及其错误。
	for name, attempt := range attempts {
		if !errors.Is(attempt, ErrNotFound) {
			t.Errorf("%s 应返回 ErrNotFound: %v", name, attempt)
		}
	}
	// stored、err 保存越权尝试后的分组。
	stored, err := store.ItemGroups.Get(ctx, owner, group.ID)
	if err != nil || stored.Name != "甲的分组" || stored.EndpointURL != "https://owner.example.com" ||
		!slices.Equal(stored.Items, groupMembers(account, "item-1")) {
		t.Fatalf("越权操作不应改变分组: %+v err=%v", stored, err)
	}
	// 绕过仓储写入跨用户成员行时，运行时路由也不得使用对方分组配置。
	if _, err := store.DB.Exec(`INSERT INTO item_group_items (cookie_id, item_id, group_id) VALUES ('other-account','item-9',?)`, group.ID); err != nil {
		t.Fatal(err)
	}
	// found、err 保存跨用户脏成员的路由结果。
	if _, found, err := store.ItemGroups.RuntimeConfigForItem(ctx, "other-account", "item-9"); err != nil || found {
		t.Fatalf("跨用户成员不应命中分组: found=%v err=%v", found, err)
	}
	// err 保存删除分组所属用户的错误。
	if err := store.Users.Delete(ctx, owner); err != nil {
		t.Fatal(err)
	}
	// remaining 是删除用户后剩余的分组与成员行数。
	var remaining int
	// err 保存计数查询错误。
	if err := store.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM item_groups)+(SELECT COUNT(*) FROM item_group_items)`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("删除用户应级联删除分组与成员: %d err=%v", remaining, err)
	}
}

// TestItemGroupMigrationDownUp 验证迁移 00080 可回滚并重新升级。
func TestItemGroupMigrationDownUp(t *testing.T) {
	// store 是已升级到最新迁移的隔离仓储。
	store, _ := newAgentReplyTestStore(t)
	goose.SetBaseFS(migrationsFS)
	// err 保存设置 goose 方言的错误。
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	// err 保存回退错误。
	if err := goose.DownTo(store.DB, "migrations/sqlite", 79); err != nil {
		t.Fatalf("down: %v", err)
	}
	if tableExists(t, store.DB, "item_groups") || columnExists(t, store.DB, "product_templates", "item_group_id") {
		t.Fatal("回滚后分组表与模板分组列应删除")
	}
	// err 保存重新升级错误。
	if err := goose.UpTo(store.DB, "migrations/sqlite", 80); err != nil {
		t.Fatalf("up: %v", err)
	}
	if !columnExists(t, store.DB, "item_groups", "user_id") || !columnExists(t, store.DB, "product_templates", "item_group_id") {
		t.Fatal("升级后应恢复分组表与模板分组列")
	}
}
