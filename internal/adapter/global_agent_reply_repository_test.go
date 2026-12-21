package adapter

import (
	"testing"

	agentreplyapp "xianyu-go/internal/application/agentreply"
)

// TestGlobalAgentRepositoryAdapter 验证个人摘要、保存和测试令牌只使用个人表，并保留真实仓储错误。
func TestGlobalAgentRepositoryAdapter(t *testing.T) {
	// store、cleanup 是独立数据库和资源释放函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// repository 是仅访问个人 Agent 表的适配器，账号配置由另一个仓储持有。
	repository := &GlobalAgentReplyRepository{store: store}
	// service 复用真正的配置兼容和输入规则，不直接给仓储传未补全的草稿。
	service := agentreplyapp.NewServiceWithGlobal(NewAgentReplyRepository(store), repository, nil)
	// token、err 验证尚未保存的个人记录不携带任何测试令牌。
	token, err := repository.StoredToken(t.Context(), "1")
	if err != nil || token != "" {
		t.Fatal("未配置个人记录不应读取令牌")
	}
	// settings、err 是首次读取默认值，不从账号设置复制启用状态。
	settings, err := service.GetGlobal(t.Context(), 1)
	if err != nil || settings.Enabled {
		t.Fatal("个人摘要应默认关闭")
	}
	settings, err = service.UpdateGlobal(t.Context(), 1, agentreplyapp.Draft{Enabled: true, EndpointURL: "https://agent.example.test", TokenAction: agentreplyapp.TokenReplace, Token: "fixture-private"})
	if err != nil || !settings.TokenConfigured || settings.CookieID != "" {
		t.Fatal("个人适配器保存失败或暴露账号键")
	}
	token, err = repository.StoredToken(t.Context(), "1")
	if err != nil || token != "fixture-private" {
		t.Fatal("连接测试未取得本用户令牌")
	}
	_ = store.DB.Close()
	if _, err = repository.Get(t.Context(), "1"); err == nil {
		t.Fatal("个人摘要查询故障被吞掉")
	}
	if _, err = repository.StoredToken(t.Context(), "1"); err == nil {
		t.Fatal("个人令牌查询故障被吞掉")
	}
}
