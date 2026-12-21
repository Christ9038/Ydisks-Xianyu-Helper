package chat

import (
	"context"
	"errors"
	"testing"
)

// handoffProviderFixture 是无平台能力的门禁替身，只记录双键和模式，任何发送都无法发生。
type handoffProviderFixture struct {
	// accountID、chatID、mode 是最近一次命令传入的实际身份和模式。
	accountID, chatID, mode string
	// calls 是切换调用次数；越权或无效输入必须保持为零。
	calls int
	// failure 是门禁读取或切换注入的错误。
	failure error
}

// Read 按 accountID/chatID 返回本地快照，用于证明列表补充状态不借用筛选账号。
func (p *handoffProviderFixture) Read(_ context.Context, accountID, chatID string) (Handoff, error) {
	return Handoff{Version: accountID + ":" + chatID}, p.failure
}

// Transfer 记录 accountID/chatID/mode/version 的命令边界，仅返回内存状态。
func (p *handoffProviderFixture) Transfer(_ context.Context, accountID, chatID, mode, version string) (Handoff, error) {
	p.accountID, p.chatID, p.mode = accountID, chatID, mode
	p.calls++
	return Handoff{Version: version, Paused: mode == "human", Explicit: mode == "human", Scope: "all"}, p.failure
}

// TestConversationHandoffAuthorization 验证应用在精确账号会话归属、无效输入、离线和端口失败时不产生外部动作。
func TestConversationHandoffAuthorization(t *testing.T) {
	// repository 保存仅属于 account-a 的本地可见会话。
	repository := &itemRepository{fakeRepository: &fakeRepository{owned: true}, session: Session{AccountID: "account-a", ChatID: "same"}}
	// provider、service、ctx 是只具本地能力的测试装配。
	provider, ctx := &handoffProviderFixture{}, context.Background()
	// service 不装配平台或发送端口。
	service := WithHandoff(New(repository), provider)
	// result、err 验证真实双键与切换返回相同会话摘要。
	result, err := service.TransferConversation(ctx, 7, "account-a", "same", "human", "0")
	if err != nil || result.AccountID != "account-a" || result.ChatID != "same" || !result.Handoff.Paused || provider.calls != 1 {
		t.Fatalf("接管结果=%+v err=%v calls=%d", result, err, provider.calls)
	}
	// invalid 是非法模式的输入错误，不得进入门禁端口。
	if _, invalid := service.TransferConversation(ctx, 7, "account-a", "same", "invalid", "0"); !errors.Is(invalid, ErrInvalidInput) {
		t.Fatalf("无效操作=%v", invalid)
	}
	// missing 验证同名会话不能借用另一账号存在性。
	if _, missing := service.TransferConversation(ctx, 7, "account-b", "same", "human", "0"); !errors.Is(missing, ErrChatSessionNotFound) {
		t.Fatalf("相同 chatID 越过账号=%v", missing)
	}
	repository.owned = false
	// forbidden 是账号归属拒绝，不应调用运行时。
	if _, forbidden := service.TransferConversation(ctx, 7, "account-a", "same", "ai", "0"); !errors.Is(forbidden, ErrSessionForbidden) {
		t.Fatalf("越权=%v", forbidden)
	}
	if provider.calls != 1 {
		t.Fatal("校验失败后仍切换门禁")
	}
	repository.owned = true
	provider.failure = ErrOffline
	// offline 保留运行时不可用语义，不伪造恢复。
	if _, offline := service.TransferConversation(ctx, 7, "account-a", "same", "ai", "0"); !errors.Is(offline, ErrOffline) {
		t.Fatalf("离线=%v", offline)
	}
	provider.failure = ErrHandoffConflict
	// conflict 要求客户端重新读取当前会话版本。
	if _, conflict := service.TransferConversation(ctx, 7, "account-a", "same", "ai", "0"); !errors.Is(conflict, ErrHandoffConflict) {
		t.Fatalf("冲突=%v", conflict)
	}
}

// TestConversationHandoffLocalSummaries 验证只附加当前分页，按每项真实账号区分重复会话，不依赖任何 MTOP 端口。
func TestConversationHandoffLocalSummaries(t *testing.T) {
	// provider、service、sessions 只有两个本地分页会话，不创建平台客户端。
	provider := &handoffProviderFixture{}
	// service 不装配 MTOP 端口，证明状态补充仅使用本地能力。
	service := WithHandoff(New(&fakeRepository{}), provider)
	// sessions 保留当前分页的两个真实账号双键。
	sessions := []Session{{AccountID: "a", ChatID: "same"}, {AccountID: "b", ChatID: "same"}}
	// err 是本地分页门禁附加结果。
	if err := service.AttachHandoffs(context.Background(), sessions); err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || sessions[0].Handoff.Version != "a:same" || sessions[1].Handoff.Version != "b:same" || provider.calls != 0 {
		t.Fatalf("本地摘要账号隔离失败=%+v", sessions)
	}
	provider.failure = ErrOffline
	// err 表示离线状态应省略门禁但不破坏历史会话读取。
	if err := service.AttachHandoffs(context.Background(), []Session{{AccountID: "a", ChatID: "same"}}); err != nil {
		t.Fatal(err)
	}
	provider.failure = errors.New("本地配置读取失败")
	// err 是必须向上传播的本地读取故障。
	if err := service.AttachHandoffs(context.Background(), sessions); err == nil {
		t.Fatal("不应隐藏本地读取错误")
	}
}
