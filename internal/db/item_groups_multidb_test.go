package db

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/pressly/goose/v3"
)

// TestMultiDB_ItemGroups 验证全局商品分组、跨账号成员、运行时配置查询与迁移 00081 升降级在三库一致，
// 避免分组 SQL 只在 SQLite 实测、部署到 Postgres/MySQL 才暴露方言问题。
func TestMultiDB_ItemGroups(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "item-group-multidb-key")
	// tg 是当前遍历的数据库方言测试目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			ctx := context.Background()
			// s 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			s := tg.store

			// uid 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			uid := tg.name + "_grp_user_" + fmt.Sprintf("%d", atomic.AddUint64(&multidbCounter, 1))
			// if ok、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if ok, err := s.Users.Create(ctx, uid, uid+"@e.com", "pw"); err != nil || !ok {
				t.Fatalf("create user: ok=%v err=%v", ok, err)
			}
			// user、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			user, err := s.Users.GetByUsername(ctx, uid)
			if err != nil {
				t.Fatal(err)
			}
			// cid 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			cid := tg.name + "_grp_cookie_" + fmt.Sprintf("%d", atomic.AddUint64(&multidbCounter, 1))
			// if err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if err := s.Cookies.Save(ctx, cid, "cv", user.ID); err != nil {
				t.Fatalf("save cookie: %v", err)
			}

			// group、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			group, err := s.ItemGroups.Create(ctx, ItemGroupWrite{
				Name: "代部署组",
				AgentReplyWrite: AgentReplyWrite{
					Enabled: true, EndpointURL: "https://group.example.com/v1",
					RequestTimeoutSeconds: 10, MaxSessionSeconds: 60,
					Protocol: AgentProtocolFastGPT, TokenAction: AgentTokenReplace, Token: "group-token",
				},
			})
			if err != nil {
				t.Fatalf("create group: %v", err)
			}
			// 第二个账号的商品与第一个账号的商品进同一全局分组，验证成员跨账号。
			// cid2 是同一用户下的第二个账号标识。
			cid2 := tg.name + "_grp_cookie2_" + fmt.Sprintf("%d", atomic.AddUint64(&multidbCounter, 1))
			// if err 保存保存第二个账号的错误。
			if err := s.Cookies.Save(ctx, cid2, "cv", user.ID); err != nil {
				t.Fatalf("save cookie2: %v", err)
			}
			// if err 保存跨账号批量归组的错误。
			if err := s.ItemGroups.AssignItems(ctx, []ItemGroupMember{
				{CookieID: cid, ItemID: "item-1"}, {CookieID: cid, ItemID: "item-2"}, {CookieID: cid2, ItemID: "item-1"}}, group.ID); err != nil {
				t.Fatalf("assign items: %v", err)
			}
			// 跨账号成员按 (账号, 商品) 路由到同一分组配置。
			// cfg2、found2、err 保存第二个账号商品的运行时配置、是否命中及错误。
			cfg2, found2, err := s.ItemGroups.RuntimeConfigForItem(ctx, cid2, "item-1")
			if err != nil || !found2 || cfg2.Token != "group-token" {
				t.Fatalf("cross-account runtime: found=%v cfg=%+v err=%v", found2, cfg2, err)
			}

			// cfg、found、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			cfg, found, err := s.ItemGroups.RuntimeConfigForItem(ctx, cid, "item-1")
			if err != nil || !found || !cfg.Enabled || cfg.Token != "group-token" || cfg.Protocol != AgentProtocolFastGPT {
				t.Fatalf("runtime config: found=%v cfg=%+v err=%v", found, cfg, err)
			}
			// if _、found、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if _, found, err := s.ItemGroups.RuntimeConfigForItem(ctx, cid, "item-unknown"); err != nil || found {
				t.Fatalf("unknown item should not be found: found=%v err=%v", found, err)
			}

			// 商品勾到新组应自动从旧组移出。
			// other、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			other, err := s.ItemGroups.Create(ctx, ItemGroupWrite{
				Name:            "领克组",
				AgentReplyWrite: AgentReplyWrite{Enabled: false, EndpointURL: "https://other.example.com/v1", RequestTimeoutSeconds: 10, MaxSessionSeconds: 60, Protocol: AgentProtocolFastGPT},
			})
			if err != nil {
				t.Fatalf("create other group: %v", err)
			}
			// if err 保存把商品移入新组的错误。
			if err := s.ItemGroups.AssignItem(ctx, cid, "item-1", other.ID); err != nil {
				t.Fatalf("move item: %v", err)
			}
			cfg, found, err = s.ItemGroups.RuntimeConfigForItem(ctx, cid, "item-1")
			if err != nil || !found || cfg.Enabled || cfg.EndpointURL != "https://other.example.com/v1" {
				t.Fatalf("moved item runtime: found=%v cfg=%+v err=%v", found, cfg, err)
			}

			// groups、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			groups, err := s.ItemGroups.List(ctx)
			if err != nil || len(groups) != 2 {
				t.Fatalf("list groups: len=%d err=%v", len(groups), err)
			}
			// if err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if err := s.ItemGroups.Delete(ctx, other.ID); err != nil {
				t.Fatalf("delete group: %v", err)
			}
			// if _、found、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if _, found, err := s.ItemGroups.RuntimeConfigForItem(ctx, cid, "item-1"); err != nil || found {
				t.Fatalf("deleted group item should not be found: found=%v err=%v", found, err)
			}

			// 迁移 00081 升降级：回滚恢复可空 cookie_id 并按成员回填，再升级去掉且数据不丢。
			// subdir、gooseDialect 是当前方言的迁移目录与 Goose 方言。
			subdir, gooseDialect := migrationTestSubdir(t, tg.dialect)
			goose.SetBaseFS(migrationsFS)
			// if err 保存设置 goose 方言的错误。
			if err := goose.SetDialect(gooseDialect); err != nil {
				t.Fatal(err)
			}
			// if err 保存回滚到 00080 的错误。
			if err := goose.DownTo(s.DB, "migrations/"+subdir, 80); err != nil {
				t.Fatalf("down to 80: %v", err)
			}
			if !columnExistsForDialect(t, s.DB, tg.dialect, "item_groups", "cookie_id") {
				t.Fatal("回滚后 item_groups 应恢复 cookie_id 列")
			}
			// if err 保存再升级到 00081 的错误。
			if err := goose.UpTo(s.DB, "migrations/"+subdir, 81); err != nil {
				t.Fatalf("up to 81: %v", err)
			}
			if columnExistsForDialect(t, s.DB, tg.dialect, "item_groups", "cookie_id") {
				t.Fatal("升级后 item_groups 不应再有 cookie_id 列")
			}
			// survived、err 保存升降级后原分组摘要及读取错误，跨账号成员应保留。
			survived, err := s.ItemGroups.Get(ctx, group.ID)
			if err != nil || len(survived.Items) != 2 {
				t.Fatalf("升降级后分组与成员应保留: %+v err=%v", survived.Items, err)
			}
		})
	}
}
