package composition

import (
	"context"
	"path/filepath"
	"testing"

	"xianyu-go/internal/account"
	"xianyu-go/internal/db"
)

// TestSettingsRuntimeTransportRestartReleasesTokenRiskBlock 验证启用账号、更新 Cookie 使用的设置转发器在重启前解除消息 Token 风控阻断。
func TestSettingsRuntimeTransportRestartReleasesTokenRiskBlock(t *testing.T) {
	// ctx 是测试与生命周期共用的上下文。
	ctx := context.Background()
	// sqlDB、dialect、openErr 是临时库连接、方言与打开错误。
	sqlDB, dialect, openErr := db.Open(ctx, filepath.Join(t.TempDir(), "risk.db"))
	if openErr != nil {
		t.Fatal(openErr)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	// store 是迁移后的仓储入口。
	store := db.NewStore(sqlDB, dialect)
	if // ok、err 表示创建测试用户是否成功以及创建错误。
	ok, err := store.Users.Create(ctx, "admin", "a@e.com", "pw"); err != nil || !ok {
		t.Fatalf("create user: ok=%v err=%v", ok, err)
	}
	// admin 是账号所属用户。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := store.Cookies.Save(ctx, "acc-risk", "unb=1; _m_h5_tk=t;", admin.ID); err != nil {
		t.Fatalf("save cookie: %v", err)
	}
	// 停用账号使新实例启动后立即退出，避免任何网络请求。
	if err := store.Cookies.SetStatus(ctx, "acc-risk", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := store.TokenRisks.Save(ctx, db.AccountTokenRisk{CookieID: "acc-risk", Fails: 2, HardBlocked: true}); err != nil {
		t.Fatalf("seed risk: %v", err)
	}
	// manager 是真实账号管理器；transport 是被测设置转发器。
	manager := account.NewManager(store, nil, nil)
	// transport 绑定管理器与固定生命周期 Context。
	transport := settingsRuntimeTransport{manager: manager, lifecycleContext: func() context.Context { return ctx }}
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := transport.Restart(ctx, "acc-risk"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if // found、err 表示阻断记录是否存在以及查询错误。
	_, found, err := store.TokenRisks.Get(ctx, "acc-risk"); err != nil || found {
		t.Fatalf("用户操作重启应解除阻断 found=%v err=%v", found, err)
	}
	manager.Stop("acc-risk")
}
