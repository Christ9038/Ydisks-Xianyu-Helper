package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
)

// multiDBProxyUser 在目标库创建一个测试用户并返回其 ID；名称带方言和序号，外部库重复运行不会冲突。
func multiDBProxyUser(t *testing.T, tg testTarget, label string) int64 {
	t.Helper()
	// name 是本次运行内唯一的用户名。
	name := fmt.Sprintf("%s_px_%s_%d", tg.name, label, atomic.AddUint64(&multidbCounter, 1))
	// createErr、created 是“创建用户”这一步的返回值与错误，用于断言该步骤符合预期。
	if created, createErr := tg.store.Users.Create(context.Background(), name, name+"@e.com", "pw"); createErr != nil || !created {
		t.Fatalf("创建用户 %s: created=%v err=%v", name, created, createErr)
	}
	// user 是刚创建的用户，用来取得主键。
	user, getErr := tg.store.Users.GetByUsername(context.Background(), name)
	if getErr != nil {
		t.Fatal(getErr)
	}
	return user.ID
}

// multiDBProxyAccount 为用户创建一个测试账号并返回其标识。
func multiDBProxyAccount(t *testing.T, tg testTarget, userID int64, label string) string {
	t.Helper()
	// id 是本次运行内唯一的账号标识。
	id := fmt.Sprintf("%s_pxa_%s_%d", tg.name, label, atomic.AddUint64(&multidbCounter, 1))
	// createErr 是“创建账号”这一步的返回值与错误，用于断言该步骤符合预期。
	if createErr := tg.store.Cookies.CreateOwned(context.Background(), id, "unb="+id+"; _m_h5_tk=secret", userID); createErr != nil {
		t.Fatalf("创建账号 %s: %v", id, createErr)
	}
	return id
}

// TestMultiDB_AccountProxies 在 SQLite、MySQL、PostgreSQL 上覆盖账号代理仓储：
// 创建与改名的重名冲突（依赖各方言真实的唯一约束错误码）、密码加密与保持/清空语义、解密失败时路由被隔离、
// 跨管理员隔离（他人的账号与代理对调用方等同于不存在）、批量转移的原子回滚、删除保护，
// 以及绕过应用层直接删除时由外键 ON DELETE RESTRICT 兜底。
func TestMultiDB_AccountProxies(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "multidb-proxy-key")
	// tg 是当前方言的测试数据库目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是本用例所有数据库操作共用的上下文；s 是当前方言的仓储集合。
			ctx, s := context.Background(), tg.store
			// owner、intruder 是两个互不相干的管理员；a1、a2 属于 owner，b1 属于 intruder。
			owner, intruder := multiDBProxyUser(t, tg, "owner"), multiDBProxyUser(t, tg, "intruder")
			// a1、a2、b1 是“创建代理”这一步的返回值与错误，用于断言该步骤符合预期。
			a1, a2, b1 := multiDBProxyAccount(t, tg, owner, "a1"), multiDBProxyAccount(t, tg, owner, "a2"), multiDBProxyAccount(t, tg, intruder, "b1")
			// pw 是代理密码样本，用于验证加密落库后读取时能解密回明文。
			pw := "proxy-secret-pw"
			// tokyo 是 owner 创建并转入 a1 的代理。
			tokyo, err := s.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "http", Host: "127.0.0.1", Port: 3128, Username: "u", Password: &pw}, []string{a1})
			if err != nil || tokyo.ID == 0 || tokyo.AccountCount != 1 || !tokyo.HasPassword {
				t.Fatalf("创建代理: %+v err=%v", tokyo, err)
			}

			// 创建时重名：必须映射为 ErrAccountProxyNameTaken。
			if _, dupErr := s.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "socks5", Host: "127.0.0.1", Port: 1080}, nil); !errors.Is(dupErr, ErrAccountProxyNameTaken) {
				t.Fatalf("创建重名应为 ErrAccountProxyNameTaken: %v", dupErr)
			}
			// osaka 是第二个代理；把它改名成已存在的 tokyo，Update 路径的唯一约束冲突同样必须被映射（Postgres 上还会使事务中止）。
			osaka, err := s.AccountProxies.Create(ctx, AccountProxyInput{UserID: owner, Name: "osaka", Scheme: "socks5", Host: "127.0.0.1", Port: 1080}, nil)
			if err != nil {
				t.Fatalf("创建第二个代理: %v", err)
			}
			// renameErr 是“改名为已有名称应为 ErrAccountProxyNameTaken”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, renameErr := s.AccountProxies.Update(ctx, osaka.ID, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "socks5", Host: "127.0.0.1", Port: 1080}); !errors.Is(renameErr, ErrAccountProxyNameTaken) {
				t.Fatalf("改名为已有名称应为 ErrAccountProxyNameTaken: %v", renameErr)
			}
			// 不同管理员可以使用相同名称：唯一约束按用户隔离。
			if _, otherErr := s.AccountProxies.Create(ctx, AccountProxyInput{UserID: intruder, Name: "tokyo", Scheme: "http", Host: "127.0.0.1", Port: 3128}, nil); otherErr != nil {
				t.Fatalf("不同管理员应可使用同名代理: %v", otherErr)
			}

			// 出站路由：密码解密为明文，未被隔离。
			if route, found := multiDBProxyRoute(t, s, a1); !found || route.Password != pw || route.Blocked != "" {
				t.Fatalf("a1 的出站路由缺失或密码未解密: %+v found=%v", route, found)
			}
			// 更新时空字符串密码表示保持原密码，同时主机应被更新。
			empty := ""
			// updErr 是“更新代理”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, updErr := s.AccountProxies.Update(ctx, tokyo.ID, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "http", Host: "127.0.0.2", Port: 3128, Username: "u", Password: &empty}); updErr != nil {
				t.Fatalf("更新代理: %v", updErr)
			}
			// endpointErr、kept 是“空密码应保持原密码且主机已更新”这一步的返回值与错误，用于断言该步骤符合预期。
			if kept, endpointErr := s.AccountProxies.Endpoint(ctx, owner, tokyo.ID); endpointErr != nil || kept.Password != pw || kept.Host != "127.0.0.2" {
				t.Fatalf("空密码应保持原密码且主机已更新: %+v err=%v", kept, endpointErr)
			}
			// 清空用户名必须同时清空密码，避免出现“有密码无用户名”的非法组合。
			if _, clearErr := s.AccountProxies.Update(ctx, tokyo.ID, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "http", Host: "127.0.0.2", Port: 3128, Username: ""}); clearErr != nil {
				t.Fatalf("清空用户名: %v", clearErr)
			}
			// cleared、getErr 是“清空用户名后应无密码”这一步的返回值与错误，用于断言该步骤符合预期。
			if cleared, getErr := s.AccountProxies.Get(ctx, owner, tokyo.ID); getErr != nil || cleared.HasPassword || cleared.Username != "" {
				t.Fatalf("清空用户名后应无密码: %+v err=%v", cleared, getErr)
			}
			// 重新设置用户名和密码后，再用 ClearPassword 单独清空密码但保留用户名。
			if _, resetErr := s.AccountProxies.Update(ctx, tokyo.ID, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "http", Host: "127.0.0.2", Port: 3128, Username: "u2", Password: &pw}); resetErr != nil {
				t.Fatalf("重新设置密码: %v", resetErr)
			}
			// clearErr 是“ClearPassword”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, clearErr := s.AccountProxies.Update(ctx, tokyo.ID, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "http", Host: "127.0.0.2", Port: 3128, Username: "u2", ClearPassword: true}); clearErr != nil {
				t.Fatalf("ClearPassword: %v", clearErr)
			}
			// cleared、getErr 是“ClearPassword 应只清空密码并保留用户名”这一步的返回值与错误，用于断言该步骤符合预期。
			if cleared, getErr := s.AccountProxies.Get(ctx, owner, tokyo.ID); getErr != nil || cleared.HasPassword || cleared.Username != "u2" {
				t.Fatalf("ClearPassword 应只清空密码并保留用户名: %+v err=%v", cleared, getErr)
			}
			// 恢复密码，供后面的解密失败用例使用。
			if _, resetErr := s.AccountProxies.Update(ctx, tokyo.ID, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "http", Host: "127.0.0.2", Port: 3128, Username: "u2", Password: &pw}); resetErr != nil {
				t.Fatalf("恢复密码: %v", resetErr)
			}
			// 密文损坏（例如数据密钥被换掉）：该账号的路由必须被标记为隔离且原因不含密码，而不是回落直连或带着乱码发出。
			if _, execErr := s.DB.ExecContext(ctx, `UPDATE account_proxies SET password=? WHERE id=?`, "enc:v1:corrupted", tokyo.ID); execErr != nil {
				t.Fatalf("写入损坏密文: %v", execErr)
			}
			// found、route 是“密文损坏时 a1 的路由应被隔离且不泄露密码”这一步的返回值与错误，用于断言该步骤符合预期。
			if route, found := multiDBProxyRoute(t, s, a1); !found || route.Blocked == "" || strings.Contains(route.Blocked, pw) {
				t.Fatalf("密文损坏时 a1 的路由应被隔离且不泄露密码: %+v found=%v", route, found)
			}
			// resetErr 是“重写密码”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, resetErr := s.AccountProxies.Update(ctx, tokyo.ID, AccountProxyInput{UserID: owner, Name: "tokyo", Scheme: "http", Host: "127.0.0.2", Port: 3128, Username: "u2", Password: &pw}); resetErr != nil {
				t.Fatalf("重写密码: %v", resetErr)
			}

			// 跨管理员隔离：intruder 既看不到、也改不了、删不了 owner 的代理，也不能把 owner 的账号转入自己的代理。
			// intruderProxy 是 intruder 自己的代理，用来尝试把他人账号转入。
			intruderProxy, err := s.AccountProxies.Create(ctx, AccountProxyInput{UserID: intruder, Name: "mine", Scheme: "http", Host: "127.0.0.1", Port: 3129}, []string{b1})
			if err != nil {
				t.Fatalf("创建 intruder 的代理: %v", err)
			}
			// getErr 是“读取他人代理应为 ErrNotFound”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, getErr := s.AccountProxies.Get(ctx, intruder, tokyo.ID); !errors.Is(getErr, ErrNotFound) {
				t.Fatalf("读取他人代理应为 ErrNotFound: %v", getErr)
			}
			// endpointErr 是“读取他人代理端点应为 ErrNotFound”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, endpointErr := s.AccountProxies.Endpoint(ctx, intruder, tokyo.ID); !errors.Is(endpointErr, ErrNotFound) {
				t.Fatalf("读取他人代理端点应为 ErrNotFound: %v", endpointErr)
			}
			// updErr 是“更新他人代理应为 ErrNotFound”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, updErr := s.AccountProxies.Update(ctx, tokyo.ID, AccountProxyInput{UserID: intruder, Name: "hijack", Scheme: "http", Host: "6.6.6.6", Port: 1}); !errors.Is(updErr, ErrNotFound) {
				t.Fatalf("更新他人代理应为 ErrNotFound: %v", updErr)
			}
			// delErr 是“删除他人代理应为 ErrNotFound”这一步的返回值与错误，用于断言该步骤符合预期。
			if delErr := s.AccountProxies.Delete(ctx, intruder, tokyo.ID); !errors.Is(delErr, ErrNotFound) {
				t.Fatalf("删除他人代理应为 ErrNotFound: %v", delErr)
			}
			// assignErr 是“转移他人账号应与不存在一样为 ErrNotFound”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, assignErr := s.AccountProxies.AssignAccounts(ctx, intruder, []string{a2}, &intruderProxy.ID); !errors.Is(assignErr, ErrNotFound) {
				t.Fatalf("转移他人账号应与不存在一样为 ErrNotFound: %v", assignErr)
			}
			// assignErr 是“转入他人代理应为 ErrNotFound”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, assignErr := s.AccountProxies.AssignAccounts(ctx, intruder, []string{b1}, &tokyo.ID); !errors.Is(assignErr, ErrNotFound) {
				t.Fatalf("转入他人代理应为 ErrNotFound: %v", assignErr)
			}
			// lookupErr、proxyID 是“查询他人账号的代理应为 ErrNotFound”这一步的返回值与错误，用于断言该步骤符合预期。
			if proxyID, lookupErr := s.AccountProxies.ProxyIDForAccount(ctx, intruder, a1); !errors.Is(lookupErr, ErrNotFound) || proxyID != nil {
				t.Fatalf("查询他人账号的代理应为 ErrNotFound: %v %v", proxyID, lookupErr)
			}
			// 批量转移的原子性：先合法后越权，整体回滚，合法的 a2 也不能被转入。
			if _, assignErr := s.AccountProxies.AssignAccounts(ctx, owner, []string{a2, b1}, &tokyo.ID); !errors.Is(assignErr, ErrNotFound) {
				t.Fatalf("含他人账号的批量转移应整体失败: %v", assignErr)
			}
			// lookupErr、proxyID 是“批量转移失败后 a2 应仍为直连”这一步的返回值与错误，用于断言该步骤符合预期。
			if proxyID, lookupErr := s.AccountProxies.ProxyIDForAccount(ctx, owner, a2); lookupErr != nil || proxyID != nil {
				t.Fatalf("批量转移失败后 a2 应仍为直连: %v %v", proxyID, lookupErr)
			}

			// 删除仍有账号的代理：应用层先拒绝。
			if delErr := s.AccountProxies.Delete(ctx, owner, tokyo.ID); !errors.Is(delErr, ErrAccountProxyInUse) {
				t.Fatalf("有账号时删除应为 ErrAccountProxyInUse: %v", delErr)
			}
			// 绕过应用层直接 DELETE：数据库外键（ON DELETE RESTRICT）必须兜底拒绝，不能留下悬空绑定。
			if _, execErr := s.DB.ExecContext(ctx, `DELETE FROM account_proxies WHERE id=?`, tokyo.ID); execErr == nil {
				t.Fatal("外键应拒绝删除仍被账号引用的代理")
			}
			// 转入 a2，再整体转回直连，最后可以删除。
			if changed, assignErr := s.AccountProxies.AssignAccounts(ctx, owner, []string{a2}, &tokyo.ID); assignErr != nil || len(changed) != 1 {
				t.Fatalf("转入 a2: %v %v", changed, assignErr)
			}
			// listErr、members 是“代理下应有两个账号”这一步的返回值与错误，用于断言该步骤符合预期。
			if members, listErr := s.AccountProxies.AccountIDsForProxy(ctx, owner, tokyo.ID); listErr != nil || len(members) != 2 {
				t.Fatalf("代理下应有两个账号: %v %v", members, listErr)
			}
			// assignErr 是“转回直连”这一步的返回值与错误，用于断言该步骤符合预期。
			if _, assignErr := s.AccountProxies.AssignAccounts(ctx, owner, []string{a1, a2}, nil); assignErr != nil {
				t.Fatalf("转回直连: %v", assignErr)
			}
			// lookupErr、proxyID 是“转回直连后 a1 不应有代理”这一步的返回值与错误，用于断言该步骤符合预期。
			if proxyID, lookupErr := s.AccountProxies.ProxyIDForAccount(ctx, owner, a1); lookupErr != nil || proxyID != nil {
				t.Fatalf("转回直连后 a1 不应有代理: %v %v", proxyID, lookupErr)
			}
			// delErr 是“无账号时应可删除”这一步的返回值与错误，用于断言该步骤符合预期。
			if delErr := s.AccountProxies.Delete(ctx, owner, tokyo.ID); delErr != nil {
				t.Fatalf("无账号时应可删除: %v", delErr)
			}
		})
	}
}

// multiDBProxyRoute 读取全部出站路由并返回指定账号的那一条；found 为 false 表示该账号没有代理绑定。
func multiDBProxyRoute(t *testing.T, s *Store, accountID string) (EgressRoute, bool) {
	t.Helper()
	// routes 是全部账号的出站路由。
	routes, err := s.AccountProxies.EgressRoutes(context.Background())
	if err != nil {
		t.Fatalf("读取出站路由: %v", err)
	}
	// r 是遍历路由时的当前元素。
	for _, r := range routes {
		if r.AccountID == accountID {
			return r, true
		}
	}
	return EgressRoute{}, false
}
