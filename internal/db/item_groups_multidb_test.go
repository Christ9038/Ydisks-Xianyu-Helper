package db

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
)

// TestMultiDB_ItemGroups 验证商品分组迁移、成员移动与运行时配置查询在三库一致，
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
			group, err := s.ItemGroups.Create(ctx, cid, ItemGroupWrite{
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
			// if _、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if _, err := s.ItemGroups.SetItems(ctx, cid, group.ID, []string{"item-1", "item-2"}); err != nil {
				t.Fatalf("replace items: %v", err)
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
			other, err := s.ItemGroups.Create(ctx, cid, ItemGroupWrite{
				Name:            "领克组",
				AgentReplyWrite: AgentReplyWrite{Enabled: false, EndpointURL: "https://other.example.com/v1", RequestTimeoutSeconds: 10, MaxSessionSeconds: 60, Protocol: AgentProtocolFastGPT},
			})
			if err != nil {
				t.Fatalf("create other group: %v", err)
			}
			// if _、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if _, err := s.ItemGroups.SetItems(ctx, cid, other.ID, []string{"item-1"}); err != nil {
				t.Fatalf("move item: %v", err)
			}
			cfg, found, err = s.ItemGroups.RuntimeConfigForItem(ctx, cid, "item-1")
			if err != nil || !found || cfg.Enabled || cfg.EndpointURL != "https://other.example.com/v1" {
				t.Fatalf("moved item runtime: found=%v cfg=%+v err=%v", found, cfg, err)
			}

			// groups、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			groups, err := s.ItemGroups.List(ctx, cid)
			if err != nil || len(groups) != 2 {
				t.Fatalf("list groups: len=%d err=%v", len(groups), err)
			}
			// if err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if err := s.ItemGroups.Delete(ctx, cid, other.ID); err != nil {
				t.Fatalf("delete group: %v", err)
			}
			// if _、found、err 保存本步骤的测试对象与错误结果，用于断言分组行为跨方言一致。
			if _, found, err := s.ItemGroups.RuntimeConfigForItem(ctx, cid, "item-1"); err != nil || found {
				t.Fatalf("deleted group item should not be found: found=%v err=%v", found, err)
			}
		})
	}
}
