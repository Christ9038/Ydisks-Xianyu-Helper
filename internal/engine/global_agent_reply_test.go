package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// TestGlobalAgentDefaultRoutingAndPriority 验证默认关闭、旧配置不启用、实际账号路由、用户隔离及关键词/账号 Agent 优先。
func TestGlobalAgentDefaultRoutingAndPriority(t *testing.T) {
	// store、cleanup 是隔离 SQLite 与清理函数，不连接平台。
	store, cleanup := newReplyStore(t)
	defer cleanup()
	// agent 是只接收本用户合法消息的本地通用协议服务。
	agent := &scriptedAgent{responses: []scriptedResponse{{body: `{"handled":true,"replies":[{"text":"全局回复"},{"image_url":"https://images.example/fixture.png"}]}`}}}
	// endpoint 是本地夹具地址，不是真实买家或业务服务。
	endpoint := agent.serve(t)
	// delivery 记录实际账号和会话，不替换 Agent 协议客户端。
	delivery := &recordingDelivery{}
	// replier、service 分别是真实 Agent 和完整优先级回复服务。
	replier := NewAgentReplier("cid", store, delivery, nil, nil)
	// service 保留关键词优先级与默认回复路径。
	service := NewReplyService("cid", store, delivery, replier, nil, nil)
	// err 是默认关闭状态下的真实回复服务调用结果。
	if err := service.Handle(t.Context(), chatMsg("未配置", "item", "off")); err != nil {
		t.Fatal(err)
	}
	if len(agent.seen()) != 0 || delivery.count() != 0 {
		t.Fatal("未配置时不应调用全局 Agent")
	}
	// write 是明确开启的个人配置，不从历史 AI 或账号配置推导开关。
	write := db.AgentReplyWrite{Enabled: false, EndpointURL: endpoint, RequestTimeoutSeconds: 5, MaxSessionSeconds: 30}
	// err 是保存关闭配置的持久化结果。
	if err := store.GlobalAgentReply.Upsert(t.Context(), "1", write); err != nil {
		t.Fatal(err)
	}
	// err 是关闭配置下的调用结果，不应产生任何出站请求。
	if err := service.Handle(t.Context(), chatMsg("关闭", "item", "disabled")); err != nil {
		t.Fatal(err)
	}
	if len(agent.seen()) != 0 {
		t.Fatal("保存地址但关闭时不应调用")
	}
	write.Enabled = true
	// err 是用户明确开启个人配置的保存结果。
	if err := store.GlobalAgentReply.Upsert(t.Context(), "1", write); err != nil {
		t.Fatal(err)
	}
	// err 是开启后的实际账号消息调用结果。
	if err := service.Handle(t.Context(), chatMsg("开启", "item", "real-chat")); err != nil {
		t.Fatal(err)
	}
	// requests 是持锁复制的 HTTP 请求快照，不跨 goroutine 直接读取脚本服务的可变切片。
	requests := agent.seen()
	if len(requests) != 1 || requests[0].AccountID != "cid" || requests[0].ChatID != "real-chat" || delivery.count() != 2 {
		t.Fatal("全局配置未保持实际账号和会话")
	}
	if delivery.messages[0].AccountID != "cid" || delivery.messages[1].AccountID != "cid" {
		t.Fatal("全局回复错误使用了配置身份发送")
	}
	// keyword 复用现有真实关键词仓储，命中后不触发任何 Agent。
	if _, err := store.Keywords.Add(t.Context(), "cid", "精确词", "人工规则", "", "", "text"); err != nil {
		t.Fatal(err)
	}
	// err 是关键词命中时的完整优先级调用结果。
	if err := service.Handle(t.Context(), chatMsg("精确词", "item", "keyword")); err != nil {
		t.Fatal(err)
	}
	if len(agent.seen()) != 1 || delivery.messages[2].Text != "人工规则" {
		t.Fatal("关键词被全局 Agent 重复处理")
	}
	// specific 是账号级 Agent；同一通用协议返回结果后必须终止，不再重复调用个人配置。
	specific := &scriptedAgent{responses: []scriptedResponse{{body: `{"handled":true,"replies":[{"text":"账号规则"}]}`}, {body: `{"handled":false}`}}}
	write.EndpointURL = specific.serve(t)
	// err 是账号级精确 Agent 的配置保存结果。
	if err := store.AgentReply.Upsert(t.Context(), "cid", write); err != nil {
		t.Fatal(err)
	}
	// err 是账号配置接手后的调用结果，个人配置不得再次回复。
	if err := service.Handle(t.Context(), chatMsg("账号优先", "item", "specific")); err != nil {
		t.Fatal(err)
	}
	if len(agent.seen()) != 1 || delivery.messages[3].Text != "账号规则" {
		t.Fatal("具体 Agent 已接手时全局重复回复")
	}
	// err 是具体配置不接手后进入个人配置的调用结果。
	if err := service.Handle(t.Context(), chatMsg("具体不接手", "item", "fallback")); err != nil {
		t.Fatal(err)
	}
	if len(agent.seen()) != 2 {
		t.Fatal("具体配置明确不接手后未进入个人全局配置")
	}
	// groupAgent 在同一用户的商品分组上精确接手，不能再触发账号或个人 Agent。
	groupAgent := &scriptedAgent{responses: []scriptedResponse{{body: `{"handled":true,"replies":[{"text":"分组规则"}]}`}}}
	write.EndpointURL = groupAgent.serve(t)
	// group、groupErr 是真实分组配置及其创建错误。
	group, groupErr := store.ItemGroups.Create(t.Context(), 1, db.ItemGroupWrite{Name: "测试分组", AgentReplyWrite: write})
	if groupErr != nil {
		t.Fatal(groupErr)
	}
	// groupErr 是商品归入该用户分组的持久化结果。
	if groupErr = store.ItemGroups.AssignItem(t.Context(), 1, "cid", "grouped-item", group.ID); groupErr != nil {
		t.Fatal(groupErr)
	}
	if groupErr = service.Handle(t.Context(), chatMsg("分组优先", "grouped-item", "group-chat")); groupErr != nil {
		t.Fatal(groupErr)
	}
	if len(groupAgent.seen()) != 1 || len(agent.seen()) != 2 || len(specific.seen()) != 2 {
		t.Fatal("商品分组已接手却仍重复调用其他 Agent")
	}
	// err 创建没有个人 Agent 的另一用户，账号不能套用管理员的全局配置。
	if _, err := store.Users.Create(t.Context(), "global-other", "other@example.test", "fixture-password"); err != nil {
		t.Fatal(err)
	}
	// otherUser、err 是真实测试仓储查询到的另一个用户。
	otherUser, err := store.Users.GetByUsername(t.Context(), "global-other")
	if err != nil {
		t.Fatal(err)
	}
	// err 是隔离测试账号插入结果，归属不指向全局配置用户。
	if _, err := store.DB.ExecContext(t.Context(), `INSERT INTO cookies (id,value,user_id) VALUES ('other-account','fixture',?)`, otherUser.ID); err != nil {
		t.Fatal(err)
	}
	// other 使用另一个实际账号，即使聊天标识相同也不能拿到用户一的配置。
	other := NewAgentReplier("other-account", store, delivery, nil, nil)
	// result、err 验证其他用户没有本人的全局配置，不能错误接手。
	if result, err := other.Reply(t.Context(), chatMsg("跨用户", "item", "real-chat")); err != nil || result != nil {
		t.Fatal("其他用户错误继承全局配置")
	}
	if len(agent.seen()) != 2 {
		t.Fatal("跨用户消息触发了本用户 Agent")
	}
}

// TestGlobalAgentFailureAndSessionIsolation 验证存储错误不绕过权限，并对个人配置和历史配置分别保持正确平台会话键。
func TestGlobalAgentFailureAndSessionIsolation(t *testing.T) {
	// cfg 是包含测试占位密钥的个人运行配置，不能出现在会话存储键中。
	cfg := db.AgentReplyRuntime{SessionScope: "global:1", EndpointURL: "https://agent.example", Token: "fixture-secret"}
	// first 是同一配置、同一真实会话的稳定键。
	first := agentSessionIdentity(cfg, "buyer-chat")
	if first != agentSessionIdentity(cfg, "buyer-chat") || strings.Contains(first, cfg.Token) || strings.Contains(first, cfg.EndpointURL) {
		t.Fatal("配置会话键不稳定或泄漏了敏感来源")
	}
	cfg.Token = "replacement-fixture"
	if first == agentSessionIdentity(cfg, "buyer-chat") {
		t.Fatal("更换个人密钥后仍沿用旧平台记忆")
	}
	cfg.SessionScope = ""
	if agentSessionIdentity(cfg, "buyer-chat") != "buyer-chat" {
		t.Fatal("历史账号配置会话键不应改变")
	}
	// store、cleanup 是只供错误边界使用的隔离数据库。
	store, cleanup := newReplyStore(t)
	defer cleanup()
	// replier 使用实际仓储，关闭数据库后应该显式失败，不能默认为其他用户配置。
	replier := NewAgentReplier("cid", store, &recordingDelivery{}, nil, nil)
	_ = store.DB.Close()
	// err 应保留真实数据库故障，不能伪装为未配置继续降级。
	if _, err := replier.Reply(context.Background(), chatMsg("失败", "item", "chat")); err == nil || errors.Is(err, db.ErrNotFound) {
		t.Fatal("真实数据库错误被当成未配置")
	}
}
