package db

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// proxyTestUser 创建测试管理员并返回其 ID。
func proxyTestUser(t *testing.T, store *Store, name string) int64 {
	t.Helper()
	// id 是 int64 类型的待填充变量，由后续流程写入。
	var id int64
	// err 保存其失败原因，非空表示 store.DB.QueryRowContext 调用失败。
	if err := store.DB.QueryRowContext(context.Background(),
		`INSERT INTO users (username,email,password_hash) VALUES (?,?,?) RETURNING id`, name, name+"@example.com", "hash").Scan(&id); err != nil {
		t.Fatalf("创建用户: %v", err)
	}
	return id
}

// TestAccountProxyLifecycle 覆盖创建（含转入账号）、读取、更新密码语义、转移、删除保护与出站路由。
func TestAccountProxyLifecycle(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "proxy-test-key")
	// cleanup、store 保存 newTestDB 的返回值。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 保存 context.Background 的返回值。
	ctx := context.Background()
	// other、owner 保存 proxyTestUser 的返回值。
	owner, other := proxyTestUser(t, store, "proxy-owner"), proxyTestUser(t, store, "proxy-other")
	// id、uid 是遍历 map[string]int64{"a1": owner, "a2": owner, "x1": other} 时的当前元素，只在本次循环体内使用。
	for id, uid := range map[string]int64{"a1": owner, "a2": owner, "x1": other} {
		// err 保存其失败原因，非空表示 store.Cookies.CreateOwned 调用失败。
		if err := store.Cookies.CreateOwned(ctx, id, "unb="+id+"-uid; _m_h5_tk=secret", uid); err != nil {
			t.Fatal(err)
		}
	}
	// password 是代理口令样本，用于断言加密落库与响应不泄露。
	password := "p@ss"
	// created 保存 store.AccountProxies.Create 的返回值；err 保存其失败原因，非空表示 store.AccountProxies.Create 调用失败。
	created, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "日本", Scheme: "socks5", Host: "10.0.0.1", Port: 1080, Username: "u", Password: &password}, []string{"a1"})
	if err != nil {
		t.Fatal(err)
	}
	// list 保存 store.AccountProxies.List 的返回值；err 保存其失败原因，非空表示 store.AccountProxies.List 调用失败。
	if list, err := store.AccountProxies.List(ctx, owner); err != nil || len(list) != 1 || len(list[0].AccountIDs) != 1 || list[0].AccountIDs[0] != "a1" {
		t.Fatalf("列表应带出绑定账号: %+v %v", list, err)
	}
	if !created.HasPassword || created.AccountCount != 1 {
		t.Fatalf("创建结果不符: %+v", created)
	}
	// stored 是 string 类型的待填充变量，由后续流程写入。
	var stored string
	// err 保存其失败原因，非空表示 store.DB.QueryRow 调用失败。
	if err := store.DB.QueryRow(`SELECT password FROM account_proxies WHERE id=?`, created.ID).Scan(&stored); err != nil || strings.Contains(stored, password) || !strings.HasPrefix(stored, "enc:v1:") {
		t.Fatalf("密码必须加密落库: %q %v", stored, err)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.Create 调用失败。
	if _, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "日本", Scheme: "http", Host: "h", Port: 1}, nil); !errors.Is(err, ErrAccountProxyNameTaken) {
		t.Fatalf("重名应返回 ErrAccountProxyNameTaken: %v", err)
	}
	// 创建时转入他人账号必须整体失败，且不留下代理。
	if _, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "越权", Scheme: "http", Host: "h", Port: 1}, []string{"x1"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("转入他人账号应被拒绝: %v", err)
	}
	// list 保存 store.AccountProxies.List 的返回值。
	if list, _ := store.AccountProxies.List(ctx, owner); len(list) != 1 {
		t.Fatalf("失败的创建不应留下代理: %+v", list)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.Get 调用失败。
	if _, err := store.AccountProxies.Get(ctx, other, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨用户读取应为 ErrNotFound: %v", err)
	}

	// 路由：仅返回已绑定账号，密码为解密后的明文。
	routes, err := store.AccountProxies.EgressRoutes(ctx)
	if err != nil || len(routes) != 1 || routes[0].AccountID != "a1" || routes[0].Blocked != "" || routes[0].Password != password {
		t.Fatalf("路由不符: %+v %v", routes, err)
	}

	// 更新：不传密码保持原值；清空密码生效；更新会重置检测结果。
	if err := store.AccountProxies.RecordCheck(ctx, owner, created.ID, AccountProxyCheck{OK: true, IP: "1.2.3.4", LatencyMS: 50}); err != nil {
		t.Fatal(err)
	}
	// updated 保存 store.AccountProxies.Update 的返回值；err 保存其失败原因，非空表示 store.AccountProxies.Update 调用失败。
	updated, err := store.AccountProxies.Update(ctx, created.ID, AccountProxyInput{UserID: owner, Name: "日本2", Scheme: "socks5", Host: "10.0.0.2", Port: 1081, Username: "u"})
	if err != nil || !updated.HasPassword || updated.LastCheckAt != 0 || updated.Host != "10.0.0.2" {
		t.Fatalf("更新应保持密码并重置检测: %+v %v", updated, err)
	}
	// cleared 保存 store.AccountProxies.Update 的返回值；err 保存其失败原因，非空表示 store.AccountProxies.Update 调用失败。
	cleared, err := store.AccountProxies.Update(ctx, created.ID, AccountProxyInput{UserID: owner, Name: "日本2", Scheme: "socks5", Host: "10.0.0.2", Port: 1081, ClearPassword: true})
	if err != nil || cleared.HasPassword {
		t.Fatalf("清空密码失败: %+v %v", cleared, err)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.Update 调用失败。
	if _, err := store.AccountProxies.Update(ctx, created.ID, AccountProxyInput{UserID: other, Name: "x", Scheme: "http", Host: "h", Port: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨用户更新应为 ErrNotFound: %v", err)
	}

	// 转移：重复转入不算变化；转他人账号失败且整体回滚；转回直连。
	changed, err := store.AccountProxies.AssignAccounts(ctx, owner, []string{"a1", "a2", "a2"}, &created.ID)
	if err != nil || len(changed) != 1 || changed[0] != "a2" {
		t.Fatalf("只有 a2 应发生变化: %v %v", changed, err)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.AssignAccounts 调用失败。
	if _, err := store.AccountProxies.AssignAccounts(ctx, owner, []string{"a1", "x1"}, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("含他人账号应整体失败: %v", err)
	}
	// id 保存 store.AccountProxies.ProxyIDForAccount 的返回值；err 保存其失败原因，非空表示 store.AccountProxies.ProxyIDForAccount 调用失败。
	if id, err := store.AccountProxies.ProxyIDForAccount(ctx, owner, "a1"); err != nil || id == nil || *id != created.ID {
		t.Fatalf("回滚后 a1 仍应绑定: %v %v", id, err)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.AssignAccounts 调用失败。
	if _, err := store.AccountProxies.AssignAccounts(ctx, owner, []string{"a1"}, ptr(int64(9999))); !errors.Is(err, ErrNotFound) {
		t.Fatalf("目标代理不存在应为 ErrNotFound: %v", err)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.AssignAccounts 调用失败。
	if _, err := store.AccountProxies.AssignAccounts(ctx, other, []string{"x1"}, &created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("他人代理不可用: %v", err)
	}
	// ids 保存 store.AccountProxies.AccountIDsForProxy 的返回值；err 保存其失败原因，非空表示 store.AccountProxies.AccountIDsForProxy 调用失败。
	ids, err := store.AccountProxies.AccountIDsForProxy(ctx, owner, created.ID)
	if err != nil || len(ids) != 2 {
		t.Fatalf("绑定账号应为 2 个: %v %v", ids, err)
	}

	// 删除保护。
	if err := store.AccountProxies.Delete(ctx, owner, created.ID); !errors.Is(err, ErrAccountProxyInUse) {
		t.Fatalf("有账号时不得删除: %v", err)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.AssignAccounts 调用失败。
	if _, err := store.AccountProxies.AssignAccounts(ctx, owner, []string{"a1", "a2"}, nil); err != nil {
		t.Fatal(err)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.Delete 调用失败。
	if err := store.AccountProxies.Delete(ctx, other, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨用户删除应为 ErrNotFound: %v", err)
	}
	// err 保存其失败原因，非空表示 store.AccountProxies.Delete 调用失败。
	if err := store.AccountProxies.Delete(ctx, owner, created.ID); err != nil {
		t.Fatal(err)
	}
	// routes 保存 store.AccountProxies.EgressRoutes 的返回值。
	if routes, _ := store.AccountProxies.EgressRoutes(ctx); len(routes) != 0 {
		t.Fatalf("删除后不应再有路由: %+v", routes)
	}
}

// ptr 返回值的指针，便于传入可空参数。
func ptr[T any](v T) *T { return &v }

// TestLegacyProxyPasswordsEncrypted 验证明文代理密码在启用密钥后被加密且仍可解密。
func TestLegacyProxyPasswordsEncrypted(t *testing.T) {
	// cleanup、store 保存 newTestDB 的返回值。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 保存 context.Background 的返回值。
	ctx := context.Background()
	// owner 保存 proxyTestUser 的返回值。
	owner := proxyTestUser(t, store, "legacy-owner")
	// err 保存其失败原因，非空表示 store.Cookies.CreateOwned 调用失败。
	if err := store.Cookies.CreateOwned(ctx, "old", "unb=legacy-uid", owner); err != nil {
		t.Fatal(err)
	}
	// pw 是历史明文口令样本，用于断言启动迁移后被加密。
	pw := "plain-pass"
	// proxy 保存 store.AccountProxies.Create 的返回值；err 保存其失败原因，非空表示 store.AccountProxies.Create 调用失败。
	proxy, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "p", Scheme: "http", Host: "h", Port: 3128, Username: "u", Password: &pw}, []string{"old"})
	if err != nil {
		t.Fatal(err)
	}
	// 启用密钥后启动迁移：加密明文密码。
	t.Setenv("XIANYU_DATA_KEY", "late-key")
	// keyed 保存 NewStore 的返回值。
	keyed := NewStore(store.DB, store.Dialect)
	// err 保存其失败原因，非空表示 keyed.EncryptLegacySecrets 调用失败。
	if err := keyed.EncryptLegacySecrets(ctx); err != nil {
		t.Fatal(err)
	}
	// stored 是库中保存的代理密码文本。
	var stored string
	_ = store.DB.QueryRow(`SELECT password FROM account_proxies WHERE id=?`, proxy.ID).Scan(&stored)
	if !strings.HasPrefix(stored, "enc:v1:") {
		t.Fatalf("迁移结果不符: stored=%q", stored)
	}
	// endpoint 保存 keyed.AccountProxies.Endpoint 的返回值；err 保存其失败原因，非空表示 keyed.AccountProxies.Endpoint 调用失败。
	endpoint, err := keyed.AccountProxies.Endpoint(ctx, owner, proxy.ID)
	if err != nil || endpoint.Password != pw {
		t.Fatalf("加密后应能解密: %+v %v", endpoint, err)
	}
	// err 保存其失败原因，非空表示 keyed.AccountProxies.Endpoint 调用失败。
	if _, err := keyed.AccountProxies.Endpoint(ctx, owner+999, proxy.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("跨用户读取端点应为 ErrNotFound: %v", err)
	}
}

// TestEgressRoutesIsolatePerAccount 验证单个账号的绑定无法使用时只隔离该账号，其余路由照常返回，整体不失败。
func TestEgressRoutesIsolatePerAccount(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "proxy-test-key")
	// store、cleanup 是测试数据库聚合及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本用例共用的请求上下文。
	ctx := context.Background()
	// owner 是拥有账号与代理的本地用户。
	owner := proxyTestUser(t, store, "route-owner")
	// id 是被检查的账号 ID。
	for _, id := range []string{"good", "badpw"} {
		// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
		if err := store.Cookies.CreateOwned(ctx, id, "foo=bar", owner); err != nil {
			t.Fatal(err)
		}
	}
	// pw 是代理口令样本；goodProxy 与 badProxy 是两个代理。
	pw := "pw"
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。 goodProxy 是密码可正常解密的代理。
	goodProxy, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "good", Scheme: "http", Host: "h", Port: 1, Username: "u", Password: &pw}, []string{"good"})
	if err != nil {
		t.Fatal(err)
	}
	// badProxy 是密码被破坏、解密必失败的代理。 err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	badProxy, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "bad", Scheme: "http", Host: "h", Port: 2, Username: "u", Password: &pw}, []string{"badpw"})
	if err != nil {
		t.Fatal(err)
	}
	// 破坏第二个代理的密文，模拟解密失败。
	if _, err := store.DB.ExecContext(ctx, `UPDATE account_proxies SET password='enc:v1:garbage' WHERE id=?`, badProxy.ID); err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。 routes 是路由刷新替身，记录刷新与隔离调用并可注入失败。
	routes, err := store.AccountProxies.EgressRoutes(ctx)
	if err != nil || len(routes) != 2 {
		t.Fatalf("坏账号不得让整体失败: %+v %v", routes, err)
	}
	// byID 按账号索引路由。
	byID := map[string]EgressRoute{}
	// r 是单个账号的路由结果行。
	for _, r := range routes {
		byID[r.AccountID] = r
	}
	if byID["good"].Blocked != "" || byID["good"].Password != pw || byID["good"].ProxyID != goodProxy.ID {
		t.Fatalf("正常账号路由应可用: %+v", byID["good"])
	}
	if byID["badpw"].Blocked == "" {
		t.Fatalf("密码无法解密的账号必须被隔离: %+v", byID["badpw"])
	}
}

// TestDeleteProxyWithAccountsRestricted 验证有账号绑定时删除代理被拒绝（含外键兜底），转回直连后可删除。
func TestDeleteProxyWithAccountsRestricted(t *testing.T) {
	// cleanup 是释放临时库的函数。 store 是临时 SQLite 仓储聚合，仅用于本用例。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本用例共用的请求上下文。
	ctx := context.Background()
	// owner 是拥有账号与代理的本地用户 ID。
	owner := proxyTestUser(t, store, "del-owner")
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := store.Cookies.CreateOwned(ctx, "acc", "foo=bar", owner); err != nil {
		t.Fatal(err)
	}
	// created 是新建的代理视图。 err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	created, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "p", Scheme: "http", Host: "h", Port: 1}, []string{"acc"})
	if err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := store.AccountProxies.Delete(ctx, owner, created.ID); !errors.Is(err, ErrAccountProxyInUse) {
		t.Fatalf("有账号时删除应被拒绝: %v", err)
	}
	// 绕过仓储直接删除代理行，数据库外键必须拒绝，杜绝悬空绑定。
	if _, err := store.DB.ExecContext(ctx, `DELETE FROM account_proxies WHERE id=?`, created.ID); err == nil {
		t.Fatal("外键应拒绝删除仍被账号引用的代理")
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if _, err := store.AccountProxies.AssignAccounts(ctx, owner, []string{"acc"}, nil); err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。
	if err := store.AccountProxies.Delete(ctx, owner, created.ID); err != nil {
		t.Fatalf("转回直连后应可删除: %v", err)
	}
}

// TestAccountProxyUpdateAndLookupEdgeCases 覆盖更新重名、空密码保持原密码、清空用户名同步清空密码、转入不存在/他人的代理或账号、以及各查询的未找到分支。
func TestAccountProxyUpdateAndLookupEdgeCases(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "proxy-test-key")
	// cleanup 释放临时测试库，由 defer 调用。 store 是临时 SQLite 仓储聚合，仅用于本用例。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本用例使用的请求上下文。
	ctx := context.Background()
	// owner 是拥有账号与代理的本地用户 ID。
	owner := proxyTestUser(t, store, "edge-owner")
	// other 是另一个用户，用于验证越权访问被拒绝。
	other := proxyTestUser(t, store, "edge-other")
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := store.Cookies.CreateOwned(ctx, "mine", "foo=bar", owner); err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := store.Cookies.CreateOwned(ctx, "theirs", "foo=bar", other); err != nil {
		t.Fatal(err)
	}
	// password 是初始代理密码。
	password := "secret"
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 first 是第一个测试代理。
	first, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "a", Scheme: "http", Host: "h", Port: 1, Username: "u", Password: &password}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 second 是第二个测试代理，用于制造名称冲突。
	second, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "b", Scheme: "http", Host: "h", Port: 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 更新为已存在的名称：映射为名称重复。
	if _, err := store.AccountProxies.Update(ctx, second.ID, AccountProxyInput{UserID: owner, Name: "a", Scheme: "http", Host: "h", Port: 2}); !errors.Is(err, ErrAccountProxyNameTaken) {
		t.Fatalf("更新为重名应报 ErrAccountProxyNameTaken: %v", err)
	}
	// 非 nil 的空密码表示保持原密码，只有 ClearPassword 才清空。
	empty := ""
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。 kept 是更新后的代理视图，用来断言原密码被保留。
	kept, err := store.AccountProxies.Update(ctx, first.ID, AccountProxyInput{UserID: owner, Name: "a", Scheme: "http", Host: "h", Port: 1, Username: "u", Password: &empty})
	if err != nil || !kept.HasPassword {
		t.Fatalf("空密码应保持原密码: %+v %v", kept, err)
	}
	// endpoint 是指向本地测试代理的端点参数。 err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if endpoint, err := store.AccountProxies.Endpoint(ctx, owner, first.ID); err != nil || endpoint.Password != password {
		t.Fatalf("原密码应保持不变: %v", err)
	}
	// 清空用户名同步清空密码，避免“有密码无用户名”的非法组合。
	cleared, err := store.AccountProxies.Update(ctx, first.ID, AccountProxyInput{UserID: owner, Name: "a", Scheme: "http", Host: "h", Port: 1})
	if err != nil || cleared.HasPassword {
		t.Fatalf("清空用户名应同步清空密码: %+v %v", cleared, err)
	}
	// 转入不存在的代理、他人的账号、不存在的账号。
	missing := int64(99999)
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := store.AccountProxies.AssignAccounts(ctx, owner, []string{"mine"}, &missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("转入不存在的代理应报 ErrNotFound: %v", err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := store.AccountProxies.AssignAccounts(ctx, owner, []string{"theirs"}, &first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("转入他人账号应与不存在的账号一样报 ErrNotFound: %v", err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := store.AccountProxies.AssignAccounts(ctx, owner, []string{"ghost"}, &first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("转入不存在账号应报 ErrNotFound: %v", err)
	}
	// 未找到分支。
	if _, err := store.AccountProxies.ProxyIDForAccount(ctx, owner, "ghost"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ProxyIDForAccount 未知账号应报 ErrNotFound: %v", err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if _, err := store.AccountProxies.ProxyIDForAccount(ctx, owner, "theirs"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ProxyIDForAccount 他人账号不得泄露存在性: %v", err)
	}
	// bound 表示账号是否绑定了代理。 err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if bound, err := store.AccountProxies.ProxyIDForAccount(ctx, owner, "mine"); err != nil || bound != nil {
		t.Fatalf("直连账号应返回 nil: %v %v", bound, err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := store.AccountProxies.RecordCheck(ctx, owner, missing, AccountProxyCheck{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RecordCheck 未知代理应报 ErrNotFound: %v", err)
	}
	// err 保存本语句调用的失败原因；测试按预期成功或失败对它断言。
	if err := store.AccountProxies.RecordCheck(ctx, other, first.ID, AccountProxyCheck{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RecordCheck 他人代理应报 ErrNotFound: %v", err)
	}
}

// TestIsNameConflict 验证名称冲突判断只认唯一约束：MySQL 1062、Postgres 23505、SQLite UNIQUE；外键等其他约束失败不算。
func TestIsNameConflict(t *testing.T) {
	// cases 是错误及其期望判断。
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"MySQL 重复键", &mysql.MySQLError{Number: 1062}, true},
		{"MySQL 其他错误", &mysql.MySQLError{Number: 1452}, false},
		{"Postgres 唯一冲突", &pgconn.PgError{Code: "23505"}, true},
		{"Postgres 外键", &pgconn.PgError{Code: "23503"}, false},
		{"SQLite 唯一冲突", errors.New("UNIQUE constraint failed: account_proxies.user_id, account_proxies.name"), true},
		{"SQLite 外键失败", errors.New("FOREIGN KEY constraint failed"), false},
		{"SQLite 非空失败", errors.New("NOT NULL constraint failed: account_proxies.host"), false},
		{"无关错误", errors.New("disk I/O error"), false},
	}
	// c 是表驱动用例中的当前条目，含输入与期望。
	for _, c := range cases {
		// got 是被测函数的实际输出，用来与期望值比较。
		if got := isNameConflict(c.err); got != c.want {
			t.Errorf("%s: isNameConflict = %v, 期望 %v", c.name, got, c.want)
		}
	}
}

// TestAssignAccountsRejectsBlankIDs 回归：空白账号标识不能被静默跳过后返回成功；
// 仓储层必须报错且整个批次回滚，已出现在同一批次里的合法账号也不能被改动。
func TestAssignAccountsRejectsBlankIDs(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "proxy-test-key")
	// store、cleanup 是临时库与释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是夹具与调用共用的上下文；owner 是测试管理员。
	ctx, owner := context.Background(), proxyTestUser(t, store, "blank-owner")
	// err 是创建夹具账号时的失败原因，非空说明前置条件无法建立。
	if err := store.Cookies.CreateOwned(ctx, "blank-a1", "unb=blank-a1; _m_h5_tk=secret", owner); err != nil {
		t.Fatal(err)
	}
	// proxy 是用来转入账号的代理。
	proxy, err := store.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "blank", Scheme: "http", Host: "h", Port: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// ids 是各种含空白标识的列表，合法账号在前，验证整批回滚。
	for _, ids := range [][]string{{""}, {"blank-a1", ""}, {"blank-a1", "  \t"}} {
		// assignErr 是转移含空白标识的批次时的错误，必须是 ErrNotFound。
		if _, assignErr := store.AccountProxies.AssignAccounts(ctx, owner, ids, &proxy.ID); !errors.Is(assignErr, ErrNotFound) {
			t.Errorf("%q 应返回 ErrNotFound: %v", ids, assignErr)
		}
	}
	// bound 是回滚后 blank-a1 的代理绑定，必须仍是直连。
	if bound, lookupErr := store.AccountProxies.ProxyIDForAccount(ctx, owner, "blank-a1"); lookupErr != nil || bound != nil {
		t.Fatalf("被拒绝的批次不应改动合法账号: %v %v", bound, lookupErr)
	}
}
