package account

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestRestartKeepsTokenRiskBlockButUserRestartReleasesIt 验证续期等自动重启保留消息 Token 风控阻断，
// 而用户主动操作的 RestartForUser 在启动新实例前删除阻断记录。
func TestRestartKeepsTokenRiskBlockButUserRestartReleasesIt(t *testing.T) {
	// mgr、store、cleanup 是测试管理器、数据库与清理函数。
	mgr, store, cleanup := newManagerWithAccount(t, "risk-acc", "unb=1; _m_h5_tk=t;")
	defer cleanup()
	// ctx 是重启调用的生命周期上下文。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// 停用账号使新实例在 prepareRun 第一步退出，测试不会发起任何网络请求。
	if err := store.Cookies.SetStatus(ctx, "risk-acc", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	// blocked 是硬阻断记录。
	blocked := db.AccountTokenRisk{CookieID: "risk-acc", Fails: 2, LastFailedAt: 1, HardBlocked: true}
	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := store.TokenRisks.Save(ctx, blocked); err != nil {
		t.Fatalf("seed risk: %v", err)
	}

	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := mgr.Restart(ctx, "risk-acc"); err != nil {
		t.Fatalf("Restart: %v", err)
	}
	if // found、err 表示阻断记录是否存在以及查询错误。
	_, found, err := store.TokenRisks.Get(ctx, "risk-acc"); err != nil || !found {
		t.Fatalf("自动重启不得解除阻断 found=%v err=%v", found, err)
	}

	if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
	err := mgr.RestartForUser(ctx, "risk-acc"); err != nil {
		t.Fatalf("RestartForUser: %v", err)
	}
	if // found、err 表示阻断记录是否存在以及查询错误。
	_, found, err := store.TokenRisks.Get(ctx, "risk-acc"); err != nil || found {
		t.Fatalf("用户重启应解除阻断 found=%v err=%v", found, err)
	}
	mgr.Stop("risk-acc")
}

// TestRestartForUserReportsReleaseFailure 验证解除阻断失败时不启动新实例并返回可识别的重启未完成错误。
func TestRestartForUserReportsReleaseFailure(t *testing.T) {
	// mgr、store、cleanup 是测试管理器、数据库与清理函数；关闭数据库模拟写入失败。
	mgr, store, cleanup := newManagerWithAccount(t, "risk-acc", "unb=1; _m_h5_tk=t;")
	defer cleanup()
	// dropErr 删除阻断表，使解除操作失败而凭证读取仍然可用。
	if _, dropErr := store.DB.Exec(`DROP TABLE account_token_risk`); dropErr != nil {
		t.Fatal(dropErr)
	}
	// err 是解除失败时的重启结果。
	err := mgr.RestartForUser(context.Background(), "risk-acc")
	if !errors.Is(err, ErrRestartIncomplete) || !strings.Contains(err.Error(), "解除风控阻断失败") {
		t.Fatalf("解除失败应返回重启未完成错误，got %v", err)
	}
	if // ok 表示管理器中是否仍登记了该账号实例。
	_, ok := mgr.getInstanceInternal("risk-acc"); ok {
		t.Fatal("解除失败时不得启动新实例")
	}
}
