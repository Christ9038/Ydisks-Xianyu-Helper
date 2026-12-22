package adapter

import (
	"context"
	"errors"
	"testing"

	"xianyu-go/internal/account"
	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/engine"
)

// handoffManagerFixture 是纯内存账号实例索引，无法请求平台。
type handoffManagerFixture map[string]automation.MessageSender

// GetInstance 返回 accountID 对应的测试实例，与真实 Manager 签名一致。
func (m handoffManagerFixture) GetInstance(accountID string) (automation.MessageSender, bool) {
	// instance、exists 是双键范围第一层账号定位结果。
	instance, exists := m[accountID]
	return instance, exists
}

// handoffRuntimeFixture 仅实现门禁；嵌入 nil 发送端口意味着任何误发送都会导致测试失败。
type handoffRuntimeFixture struct {
	// MessageSender 故意为空，不允许门禁操作借道发消息。
	automation.MessageSender
	// state 是当前账号独立的内存快照。
	state engine.ConversationHandoff
	// failure 注入本地读取、冲突或其他应用失败。
	failure error
	// reads 是批量读取被调用的次数，用于证明一页会话只读一次账号配置。
	reads int
}

// ConversationHandoffs 为每个 chatID 返回同一份测试快照并记录批量读取次数，不访问网络。
func (r *handoffRuntimeFixture) ConversationHandoffs(_ context.Context, chatIDs []string) ([]engine.ConversationHandoff, error) {
	r.reads++
	if r.failure != nil {
		return nil, r.failure
	}
	// snapshots 与 chatIDs 同序，每个会话一份快照。
	snapshots := make([]engine.ConversationHandoff, len(chatIDs))
	// index 是快照在批内的位置。
	for index := range snapshots {
		snapshots[index] = r.state
	}
	return snapshots, nil
}

// TransferConversation 仅按 mode 改变门禁，version 保留为不透明快照字段。
func (r *handoffRuntimeFixture) TransferConversation(_ context.Context, _ string, mode, version string) (engine.ConversationHandoff, error) {
	r.state = engine.ConversationHandoff{Version: version, Paused: mode == "human", Explicit: mode == "human", Scope: "all"}
	return r.state, r.failure
}

// TestConversationHandoffAdapter 验证无平台端口的真实适配转换、账号隔离、离线及冲突映射。
func TestConversationHandoffAdapter(t *testing.T) {
	// first、second 保留重复 chatID 所属的两份独立账号状态。
	first, second := &handoffRuntimeFixture{}, &handoffRuntimeFixture{}
	// provider、ctx 是被测本地适配器和本地请求上下文。
	provider, ctx := chatHandoffProvider{manager: handoffManagerFixture{"a": first, "b": second}}, context.Background()
	// state、err 验证所有快照字段从实际账号转换，不通过发送器。
	state, err := provider.Transfer(ctx, "a", "same", "human", "test-version")
	if err != nil || !state.Paused || !state.Explicit || state.Version != "test-version" || state.Scope != "all" {
		t.Fatalf("转换=%+v err=%v", state, err)
	}
	// isolated、err 是另一账号相同会话 ID 的独立快照。
	isolated, err := provider.ReadMany(ctx, "b", []string{"same", "other"})
	if err != nil || len(isolated) != 2 || isolated[0].Paused || isolated[1].Paused || second.reads != 1 {
		t.Fatalf("跨账号泄漏或未批量读取=%+v err=%v reads=%d", isolated, err, second.reads)
	}
	// batch、batchErr 验证已接管账号的多个会话在一次读取中同序返回。
	batch, batchErr := provider.ReadMany(ctx, "a", []string{"x", "y", "z"})
	if batchErr != nil || len(batch) != 3 || !batch[0].Paused || !batch[2].Explicit || first.reads != 1 {
		t.Fatalf("批量读取=%+v err=%v reads=%d", batch, batchErr, first.reads)
	}
	first.failure = engine.ErrHandoffConflict
	// conflict 必须转换为应用稳定错误，而不是暴露 engine 类型。
	if _, conflict := provider.Transfer(ctx, "a", "same", "ai", "old"); !errors.Is(conflict, chatapp.ErrHandoffConflict) {
		t.Fatalf("冲突映射=%v", conflict)
	}
	first.failure = engine.ErrHandoffCapacity
	// capacity 是容量上限错误经适配后的应用层错误，不得与版本冲突混淆。
	if _, capacity := provider.Transfer(ctx, "a", "same", "human", "old"); !errors.Is(capacity, chatapp.ErrHandoffCapacity) {
		t.Fatalf("容量错误映射异常: %v", capacity)
	}

	// missing 是不存在运行时的账号，读取和动作都不能创建新实例。
	if _, missing := provider.ReadMany(ctx, "missing", []string{"same"}); !errors.Is(missing, chatapp.ErrOffline) {
		t.Fatalf("离线读取=%v", missing)
	}
	// missing 说明动作也不得为离线账号构造运行时。
	if _, missing := provider.Transfer(ctx, "missing", "same", "ai", "0"); !errors.Is(missing, chatapp.ErrOffline) {
		t.Fatalf("离线切换=%v", missing)
	}
	// unsupported 代表仍存在但不提供门禁能力的隔离实例。
	unsupported := chatHandoffProvider{manager: handoffManagerFixture{"a": &struct{ automation.MessageSender }{}}}
	// err 是不支持窄门禁能力时返回的离线错误。
	if _, err := unsupported.ReadMany(ctx, "a", []string{"same"}); !errors.Is(err, chatapp.ErrOffline) {
		t.Fatalf("不支持门禁=%v", err)
	}
	// err 验证类型化 nil 不会导致接口方法解引用崩溃。
	if _, err := newChatHandoffProvider(nil).ReadMany(ctx, "a", []string{"same"}); !errors.Is(err, chatapp.ErrOffline) {
		t.Fatalf("未装配管理器=%v", err)
	}
	if newChatHandoffProvider(account.NewManager(nil, nil, nil)) == nil {
		t.Fatal("真实管理器应能装配")
	}
}
