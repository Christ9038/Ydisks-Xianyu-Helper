package db

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
)

// TestMultiDB_AccountProxies 在 SQLite、MySQL、PostgreSQL 上覆盖账号代理仓储：
// 创建（含转入账号）、重名冲突映射、更新时空密码保持、转移、删除保护、数据库外键对悬空绑定的兜底，
// 以及出站路由读取时密码被正确解密。重名冲突依赖各方言真实的唯一约束错误码，只能在真实数据库上验证。
func TestMultiDB_AccountProxies(t *testing.T) {
	t.Setenv("XIANYU_DATA_KEY", "multidb-proxy-key")
	// tg 是当前方言的测试数据库目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是本用例所有数据库操作共用的上下文；s 是当前方言的仓储集合。
			ctx, s := context.Background(), tg.store
			// seq 是本次运行内唯一的后缀，避免外部数据库重复运行时冲突。
			seq := atomic.AddUint64(&multidbCounter, 1)
			// uname 是本用例独占的用户名。
			uname := fmt.Sprintf("%s_proxy_user_%d", tg.name, seq)
			// err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。 ok 表示创建是否成功。
			if ok, err := s.Users.Create(ctx, uname, uname+"@e.com", "pw"); err != nil || !ok {
				t.Fatalf("创建用户: ok=%v err=%v", ok, err)
			}
			// user 是代理与账号共同的所属用户。
			user, err := s.Users.GetByUsername(ctx, uname)
			if err != nil {
				t.Fatal(err)
			}
			// a1、a2 是用户名下的两个测试账号。
			a1, a2 := fmt.Sprintf("%s_px_a1_%d", tg.name, seq), fmt.Sprintf("%s_px_a2_%d", tg.name, seq)
			// id 是遍历账号标识时的当前元素。
			for _, id := range []string{a1, a2} {
				// err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
				if err := s.Cookies.CreateOwned(ctx, id, "unb="+id+"; _m_h5_tk=secret", user.ID); err != nil {
					t.Fatalf("创建账号 %s: %v", id, err)
				}
			}
			// pw 是代理密码样本，用于验证加密落库与读取时解密。
			pw := "proxy-secret-pw"
			// created 是创建并转入 a1 的代理。
			created, err := s.AccountProxies.Create(ctx, AccountProxyInput{UserID: user.ID, Name: "tokyo", Scheme: "http", Host: "127.0.0.1", Port: 3128, Username: "u", Password: &pw}, []string{a1})
			if err != nil || created.ID == 0 || created.AccountCount != 1 || !created.HasPassword {
				t.Fatalf("创建代理: %+v err=%v", created, err)
			}
			// 重名：必须映射为 ErrAccountProxyNameTaken，依赖各方言真实的唯一约束错误。
			if _, err := s.AccountProxies.Create(ctx, AccountProxyInput{UserID: user.ID, Name: "tokyo", Scheme: "socks5", Host: "127.0.0.1", Port: 1080}, nil); !errors.Is(err, ErrAccountProxyNameTaken) {
				t.Fatalf("重名应为 ErrAccountProxyNameTaken: %v", err)
			}
			// 出站路由：密码应解密为明文，绑定账号带上代理端点。
			routes, err := s.AccountProxies.EgressRoutes(ctx)
			if err != nil {
				t.Fatalf("读取出站路由: %v", err)
			}
			// found 记录 a1 的路由是否被读到并带有正确的明文密码。
			found := false
			// r 是遍历出站路由时的当前路由。
			for _, r := range routes {
				if r.AccountID == a1 && r.Password == pw && r.Blocked == "" {
					found = true
				}
			}
			if !found {
				t.Fatalf("a1 的出站路由缺失或密码未解密: %+v", routes)
			}
			// 更新时空字符串密码表示保持原密码。
			empty := ""
			// err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			if _, err := s.AccountProxies.Update(ctx, created.ID, AccountProxyInput{UserID: user.ID, Name: "tokyo", Scheme: "http", Host: "127.0.0.2", Port: 3128, Username: "u", Password: &empty}); err != nil {
				t.Fatalf("更新代理: %v", err)
			}
			// ep 是读回的代理出站参数。 err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			if ep, err := s.AccountProxies.Endpoint(ctx, user.ID, created.ID); err != nil || ep.Password != pw || ep.Host != "127.0.0.2" {
				t.Fatalf("空密码应保持原密码且主机已更新: %+v err=%v", ep, err)
			}
			// 删除仍有账号的代理：应用层返回 ErrAccountProxyInUse。
			if err := s.AccountProxies.Delete(ctx, user.ID, created.ID); !errors.Is(err, ErrAccountProxyInUse) {
				t.Fatalf("有账号时删除应为 ErrAccountProxyInUse: %v", err)
			}
			// 绕过应用层直接 DELETE：数据库外键（ON DELETE RESTRICT）必须兜底拒绝，不能留下悬空绑定。
			if _, err := s.DB.ExecContext(ctx, `DELETE FROM account_proxies WHERE id=?`, created.ID); err == nil {
				t.Fatal("外键应拒绝删除仍被账号引用的代理")
			}
			// 转移 a2 进入该代理，再整体转回直连。
			if changed, err := s.AccountProxies.AssignAccounts(ctx, user.ID, []string{a2}, &created.ID); err != nil || len(changed) != 1 {
				t.Fatalf("转入 a2: %v %v", changed, err)
			}
			// err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。 ids 是读回的代理下账号标识列表。
			if ids, err := s.AccountProxies.AccountIDsForProxy(ctx, user.ID, created.ID); err != nil || len(ids) != 2 {
				t.Fatalf("代理下应有两个账号: %v %v", ids, err)
			}
			// err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			if _, err := s.AccountProxies.AssignAccounts(ctx, user.ID, []string{a1, a2}, nil); err != nil {
				t.Fatalf("转回直连: %v", err)
			}
			// err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。 pid 是账号当前绑定的代理标识，nil 表示直连。
			if pid, err := s.AccountProxies.ProxyIDForAccount(ctx, user.ID, a1); err != nil || pid != nil {
				t.Fatalf("转回直连后 a1 不应有代理: %v %v", pid, err)
			}
			// 没有账号后可以删除。
			if err := s.AccountProxies.Delete(ctx, user.ID, created.ID); err != nil {
				t.Fatalf("无账号时应可删除: %v", err)
			}
		})
	}
}
