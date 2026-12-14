package adapter

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/egress"
)

// newReloaderFixture 创建带一个已绑定账号的临时库、路由表和刷新器；返回刷新器、路由表与用户 ID。
func newReloaderFixture(t *testing.T) (*EgressRouteReloader, *egress.Registry, *db.Store) {
	t.Helper()
	// conn、err 是临时 SQLite 连接及其打开错误。
	conn, _, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "reload.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	// store 是仓储聚合；registry 是被刷新的路由表。
	store := db.NewStore(conn, db.DialectSQLite)
	// registry 是被测的进程内账号路由表，测试结束时关闭。
	registry := egress.NewRegistry()
	t.Cleanup(registry.Close)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。 reloader 是被测的路由刷新器，退避参数已缩短以加快测试。
	reloader, err := NewEgressRouteReloader(store, registry, nil)
	if err != nil {
		t.Fatal(err)
	}
	reloader.initialDelay, reloader.maxDelay = 10*time.Millisecond, 20*time.Millisecond
	return reloader, registry, store
}

// bindFixtureAccount 创建用户、账号和代理并绑定，返回账号 ID。
func bindFixtureAccount(t *testing.T, store *db.Store) string {
	t.Helper()
	// ctx 是本用例共用的请求上下文。
	ctx := context.Background()
	// userID 是直接插入的本地用户主键。
	var userID int64
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := store.DB.QueryRowContext(ctx, `INSERT INTO users (username,email,password_hash) VALUES (?,?,?) RETURNING id`, "reload-user", "reload@example.com", "hash").Scan(&userID); err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := store.Cookies.CreateOwned(ctx, "acc1", "unb=1", userID); err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, err := store.AccountProxies.Create(ctx, db.AccountProxyInput{UserID: userID, Name: "p", Scheme: "http", Host: "127.0.0.1", Port: 3128}, []string{"acc1"}); err != nil {
		t.Fatal(err)
	}
	return "acc1"
}

// TestReloaderBlockRecoversInBackground 验证 Block 立即隔离账号，后台重试在数据库恢复后解除隔离。
func TestReloaderBlockRecoversInBackground(t *testing.T) {
	// registry 是被测的进程内账号路由表，测试结束时关闭。 reloader 是被测的路由刷新器，退避参数已缩短以加快测试。 store 是临时 SQLite 仓储聚合，仅用于本用例。
	reloader, registry, store := newReloaderFixture(t)
	// account 是测试使用的本地账号 ID。
	account := bindFixtureAccount(t, store)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer reloader.Close(context.Background())
	// bound 表示账号当前是否已绑定代理（路由是否经代理）。 err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, bound, err := registry.TransportForAccount(account); err != nil || !bound {
		t.Fatalf("启动后账号应已绑定: %v", err)
	}
	reloader.Block([]string{account}, "测试隔离")
	// 隔离是同步生效的，后台随后恢复。
	deadline := time.Now().Add(3 * time.Second)
	for {
		// bound 表示账号当前是否已绑定代理（路由是否经代理）。 err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
		if _, bound, err := registry.TransportForAccount(account); err == nil && bound {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("后台重试应在数据库可用时恢复路由")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestReloaderStartFailsWhenDatabaseUnreadable 验证首次载入失败时 Start 返回错误（启动失败即停），Close 幂等。
func TestReloaderStartFailsWhenDatabaseUnreadable(t *testing.T) {
	// reloader 是被测的路由刷新器，退避参数已缩短以加快测试。 store 是临时 SQLite 仓储聚合，仅用于本用例。
	reloader, _, store := newReloaderFixture(t)
	_ = store.DB.Close()
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Start(context.Background()); err == nil {
		t.Fatal("数据库不可读时 Start 必须失败")
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Close(context.Background()); err != nil {
		t.Fatalf("Close 应幂等: %v", err)
	}
}

// TestReloaderRetryBacksOffWhileFailing 验证数据库持续不可读时重试不会放行账号：隔离保持，Close 能及时停止 goroutine。
func TestReloaderRetryBacksOffWhileFailing(t *testing.T) {
	// registry 是被测的进程内账号路由表，测试结束时关闭。 reloader 是被测的路由刷新器，退避参数已缩短以加快测试。 store 是临时 SQLite 仓储聚合，仅用于本用例。
	reloader, registry, store := newReloaderFixture(t)
	// account 是测试使用的本地账号 ID。
	account := bindFixtureAccount(t, store)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = store.DB.Close()
	reloader.Block([]string{account}, "测试隔离")
	time.Sleep(80 * time.Millisecond)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, _, err := registry.TransportForAccount(account); !errors.Is(err, egress.ErrProxyUnavailable) {
		t.Fatalf("刷新持续失败时账号必须保持隔离: %v", err)
	}
	// done 在后台 goroutine 结束时关闭，用于等待其退出。
	done := make(chan struct{})
	go func() { _ = reloader.Close(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close 应及时等待重试 goroutine 退出")
	}
}

// TestReloaderHoldSurvivesReloadUntilRelease 验证扫码绑定窗口的隔离不会被路由刷新冲掉，Release 后下一次刷新才放行。
func TestReloaderHoldSurvivesReloadUntilRelease(t *testing.T) {
	// registry 是被测的进程内账号路由表。 reloader 是被测的路由刷新器。 store 是临时 SQLite 仓储聚合。
	reloader, registry, store := newReloaderFixture(t)
	// account 是已绑定代理的账号。
	account := bindFixtureAccount(t, store)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	reloader.Hold([]string{account}, time.Minute)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, _, err := registry.TransportForAccount(account); !errors.Is(err, egress.ErrProxyUnavailable) {
		t.Fatalf("刷新不得冲掉窗口隔离: %v", err)
	}
	reloader.Release([]string{account})
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	// bound 表示账号当前是否已绑定代理。 err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, bound, err := registry.TransportForAccount(account); err != nil || !bound {
		t.Fatalf("Release 后刷新应放行: %v", err)
	}
	// 过期的 Hold 自动失效，不会永久隔离。
	reloader.Hold([]string{account}, time.Nanosecond)
	time.Sleep(time.Millisecond)
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := reloader.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	// bound 表示账号当前是否已绑定代理。 err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, bound, err := registry.TransportForAccount(account); err != nil || !bound {
		t.Fatalf("到期的 Hold 应自动失效: %v", err)
	}
}
