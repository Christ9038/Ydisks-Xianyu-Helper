package adapter

import (
	"context"
	"testing"

	accountmanager "xianyu-go/internal/account"
	"xianyu-go/internal/db"
)

// TestAccountRuntimePortRestartReleasesTokenRiskBlock 验证登录成功等用户操作使用的运行时端口在重启前解除消息 Token 风控阻断。
func TestAccountRuntimePortRestartReleasesTokenRiskBlock(t *testing.T) {
	// store、cleanup 是含账号 cid 的隔离数据库。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是重启调用上下文。
	ctx := context.Background()
	// 停用账号使新实例启动后立即退出，避免任何网络请求。
	if err := store.Cookies.SetStatus(ctx, "cid", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := store.TokenRisks.Save(ctx, db.AccountTokenRisk{CookieID: "cid", Fails: 2, HardBlocked: true}); err != nil {
		t.Fatalf("seed risk: %v", err)
	}
	// manager 是真实账号管理器。
	manager := accountmanager.NewManager(store, &Adapter{}, nil)
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := NewAccountRuntimePort(manager).Restart(ctx, "cid"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if // found、err 表示阻断记录是否存在以及查询错误。
	_, found, err := store.TokenRisks.Get(ctx, "cid"); err != nil || found {
		t.Fatalf("用户操作重启应解除阻断 found=%v err=%v", found, err)
	}
	manager.Stop("cid")
}
