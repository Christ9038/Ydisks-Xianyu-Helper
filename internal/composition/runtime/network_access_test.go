package runtime

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	settingsapp "xianyu-go/internal/application/settings"
	"xianyu-go/internal/db"
)

// TestBuildNetworkAccessLAN 覆盖启动参数、监听地址、已保存开关、管理员初始化与读取失败的组合。
func TestBuildNetworkAccessLAN(t *testing.T) {
	// ctx 是数据库操作上下文。
	ctx := context.Background()
	// database、dialect、err 是临时 SQLite 连接、方言与打开错误。
	database, dialect, err := db.Open(ctx, filepath.Join(t.TempDir(), "lan.db"))
	if err != nil {
		t.Fatalf("打开数据库: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	// infrastructure 只装配监听决策需要的仓储与日志器。
	infrastructure := RuntimeInfrastructure{Store: db.NewStore(database, dialect), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	// setErr 是预置开启状态的写入错误。
	if setErr := infrastructure.Store.Settings.Set(ctx, settingsapp.AllowLANAccessKey, "true"); setErr != nil {
		t.Fatalf("写入开关: %v", setErr)
	}
	// check 执行一次监听决策并核对地址与是否可配置。
	check := func(name string, flagged bool, address, wantAddress string, wantConfigurable bool) {
		// got、service、buildErr 是决定的地址、用例与构造错误。
		got, service, buildErr := buildNetworkAccess(RuntimeOptions{Addr: address, LANAccessSetting: flagged}, infrastructure)
		if buildErr != nil || got != wantAddress {
			t.Fatalf("%s: addr=%q err=%v", name, got, buildErr)
		}
		// view、viewErr 是用例状态；数据库关闭场景允许读取失败。
		view, viewErr := service.Get(ctx)
		if viewErr == nil && view.Configurable != wantConfigurable {
			t.Errorf("%s: view=%+v", name, view)
		}
	}
	check("未初始化管理员保持仅本机", true, "127.0.0.1:59188", "127.0.0.1:59188", true)
	// createErr 是创建管理员的错误。
	if _, createErr := infrastructure.Store.Users.Create(ctx, "admin", "admin@example.com", "lan-test-password"); createErr != nil {
		t.Fatalf("创建管理员: %v", createErr)
	}
	// adminErr 是把该用户标记为管理员的错误。
	if adminErr := infrastructure.Store.Users.SetAdmin(ctx, "admin"); adminErr != nil {
		t.Fatalf("设置管理员: %v", adminErr)
	}
	check("桌面开启", true, "127.0.0.1:59188", "0.0.0.0:59188", true)
	check("Docker 与命令行忽略已保存值", false, "127.0.0.1:59188", "127.0.0.1:59188", false)
	check("非回环地址不开放开关", true, ":59188", ":59188", false)
	_ = database.Close()
	check("读取失败保持仅本机", true, "127.0.0.1:59188", "127.0.0.1:59188", true)
}
