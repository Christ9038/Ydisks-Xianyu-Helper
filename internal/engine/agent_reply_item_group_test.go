package engine

import (
	"context"
	"testing"

	"xianyu-go/internal/db"
)

// itemGroupOwner 返回夹具账号所属用户标识。
func itemGroupOwner(t *testing.T, f *agentFixture) int64 {
	t.Helper()
	// ownerID 是夹具账号的所有者标识。
	var ownerID int64
	// err 保存读取账号所有者的错误。
	if err := f.store.DB.QueryRow(`SELECT user_id FROM cookies WHERE id=?`, "cid").Scan(&ownerID); err != nil {
		t.Fatal(err)
	}
	return ownerID
}

// newItemGroupAgent 在夹具账号上创建一个指向独立脚本 Agent 的商品分组并放入指定商品，
// 返回分组脚本 Agent 与分组标识；enabled 为 false 时分组禁用。
func newItemGroupAgent(t *testing.T, f *agentFixture, enabled bool, itemIDs ...string) (*scriptedAgent, string) {
	t.Helper()
	// groupAgent 是分组专属的脚本 Agent，与账号级 Agent 分开记录请求。
	groupAgent := &scriptedAgent{responses: []scriptedResponse{{body: `{"replies":[{"text":"分组客服回复"}]}`}}}
	// groupURL 是分组 Agent 的本地地址。
	groupURL := groupAgent.serve(t)
	// ctx 是创建分组与成员关系共用的上下文。
	ctx := context.Background()
	// ownerID 是夹具账号所属用户，分组按用户隔离。
	ownerID := itemGroupOwner(t, f)
	// group、err 保存新建分组摘要及创建错误。
	group, err := f.store.ItemGroups.Create(ctx, ownerID, db.ItemGroupWrite{
		Name: "测试分组",
		AgentReplyWrite: db.AgentReplyWrite{Enabled: enabled, EndpointURL: groupURL, RequestTimeoutSeconds: 5,
			MaxSessionSeconds: 30, TokenAction: db.AgentTokenReplace, Token: "group-token"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// members 是夹具账号下待放入分组的成员列表。
	members := make([]db.ItemGroupMember, 0, len(itemIDs))
	// itemID 表示当前待放入分组的商品标识。
	for _, itemID := range itemIDs {
		members = append(members, db.ItemGroupMember{CookieID: "cid", ItemID: itemID})
	}
	// err 保存把商品放入分组时的错误。
	if err := f.store.ItemGroups.AssignItems(ctx, ownerID, members, group.ID); err != nil {
		t.Fatal(err)
	}
	return groupAgent, group.ID
}

// TestAgentReplyItemGroupRouting 验证配置选择：分组商品走分组 Agent，未分组与无商品标识走账号级 Agent。
func TestAgentReplyItemGroupRouting(t *testing.T) {
	// f 是账号级 Agent 返回固定回复的夹具。
	f := newAgentFixture(t, scriptedResponse{body: `{"replies":[{"text":"全局客服回复"}]}`})
	// groupAgent 是分组专属脚本 Agent；item-grouped 属于该分组。
	groupAgent, _ := newItemGroupAgent(t, f, true, "item-grouped")
	// ctx 是本用例共用的上下文。
	ctx := context.Background()
	// res、err 保存分组商品消息的回复结果及错误，期望由分组 Agent 接手。
	res, err := f.replier.Reply(ctx, chatMsg("分组商品在吗", "item-grouped", "chat-1"))
	if err != nil || res == nil || !res.Skip {
		t.Fatalf("分组商品应接手: %+v err=%v", res, err)
	}
	if len(groupAgent.seen()) != 1 || len(f.agent.seen()) != 0 {
		t.Fatalf("分组商品只应请求分组 Agent: group=%d global=%d", len(groupAgent.seen()), len(f.agent.seen()))
	}
	if len(f.delivery.messages) != 1 || f.delivery.messages[0].Text != "分组客服回复" {
		t.Fatalf("应发送分组 Agent 的回复: %+v", f.delivery.messages)
	}
	// res、err 保存未分组商品消息的回复结果及错误，期望回退账号级 Agent。
	res, err = f.replier.Reply(ctx, chatMsg("普通商品在吗", "item-plain", "chat-2"))
	if err != nil || res == nil || !res.Skip {
		t.Fatalf("未分组商品应由账号级 Agent 接手: %+v err=%v", res, err)
	}
	if len(groupAgent.seen()) != 1 || len(f.agent.seen()) != 1 {
		t.Fatalf("未分组商品只应请求账号级 Agent: group=%d global=%d", len(groupAgent.seen()), len(f.agent.seen()))
	}
	// res、err 保存无商品标识消息的回复结果及错误，期望走账号级 Agent。
	res, err = f.replier.Reply(ctx, chatMsg("没有商品", "", "chat-3"))
	if err != nil || res == nil || !res.Skip {
		t.Fatalf("无商品标识应由账号级 Agent 接手: %+v err=%v", res, err)
	}
	if len(groupAgent.seen()) != 1 || len(f.agent.seen()) != 2 {
		t.Fatalf("无商品标识只应请求账号级 Agent: group=%d global=%d", len(groupAgent.seen()), len(f.agent.seen()))
	}
}

// TestAgentReplyItemGroupDisabledNoFallback 验证分组未配置 Agent（禁用或地址为空）时不拦截，回退账号级配置。
func TestAgentReplyItemGroupDisabledNoFallback(t *testing.T) {
	// f 是账号级 Agent 已启用的夹具；分组未配置时由它兜底回复。
	f := newAgentFixture(t, scriptedResponse{body: `{"replies":[{"text":"全局客服回复"}]}`})
	// groupAgent 是禁用分组的脚本 Agent；item-disabled 属于该分组。
	groupAgent, groupID := newItemGroupAgent(t, f, false, "item-disabled")
	// ctx 是本用例共用的上下文。
	ctx := context.Background()
	// res、err 保存禁用分组商品消息的回复结果及错误，期望账号级 Agent 兜底接手。
	res, err := f.replier.Reply(ctx, chatMsg("禁用组商品", "item-disabled", "chat-1"))
	if err != nil || res == nil || !res.Skip {
		t.Fatalf("分组禁用应回退账号级 Agent 接手: %+v err=%v", res, err)
	}
	if len(groupAgent.seen()) != 0 || len(f.agent.seen()) != 1 || f.delivery.count() != 1 {
		t.Fatalf("分组禁用只应请求账号级 Agent 并发送其回复: group=%d global=%d sent=%d",
			len(groupAgent.seen()), len(f.agent.seen()), f.delivery.count())
	}
	// 把分组改为启用但清空地址，仍应回退账号级配置。
	// err 保存把分组更新为启用无地址时的错误。
	if _, err := f.store.ItemGroups.Update(ctx, itemGroupOwner(t, f), groupID, db.ItemGroupWrite{
		Name:            "测试分组",
		AgentReplyWrite: db.AgentReplyWrite{Enabled: true, EndpointURL: "", RequestTimeoutSeconds: 5, MaxSessionSeconds: 30},
	}); err != nil {
		t.Fatal(err)
	}
	// res、err 保存无地址分组商品消息的回复结果及错误，期望账号级 Agent 兜底接手。
	res, err = f.replier.Reply(ctx, chatMsg("无地址组商品", "item-disabled", "chat-2"))
	if err != nil || res == nil || !res.Skip {
		t.Fatalf("分组无地址应回退账号级 Agent 接手: %+v err=%v", res, err)
	}
	if len(groupAgent.seen()) != 0 || len(f.agent.seen()) != 2 || f.delivery.count() != 2 {
		t.Fatalf("分组无地址只应请求账号级 Agent 并发送其回复: group=%d global=%d sent=%d",
			len(groupAgent.seen()), len(f.agent.seen()), f.delivery.count())
	}
}
