package db

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
)

// TestMultiDB_AccountTokenRisk 覆盖风控阻断记录在三种方言下的读取、覆盖写入、清除与删除账号级联清理。
func TestMultiDB_AccountTokenRisk(t *testing.T) {
	// tg 是当前方言的测试数据库目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是本用例所有数据库操作共用的上下文；s 是当前方言的仓储集合。
			ctx, s := context.Background(), tg.store
			// uid 是本用例独占的用户名，避免外部数据库重复运行时冲突。
			uid := fmt.Sprintf("%s_risk_user_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			if // ok、err 表示创建测试用户是否成功以及创建错误。
			ok, err := s.Users.Create(ctx, uid, uid+"@e.com", "pw"); err != nil || !ok {
				t.Fatalf("create user: ok=%v err=%v", ok, err)
			}
			// user 是账号外键需要的所属用户。
			user, _ := s.Users.GetByUsername(ctx, uid)
			// cid 是被测账号标识，风控记录通过外键依附于它。
			cid := fmt.Sprintf("%s_risk_cookie_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.Cookies.Save(ctx, cid, "cv", user.ID); err != nil {
				t.Fatalf("save cookie: %v", err)
			}

			if // found、err 表示阻断记录是否存在以及查询错误。
			_, found, err := s.TokenRisks.Get(ctx, cid); err != nil || found {
				t.Fatalf("初始不应有记录 found=%v err=%v", found, err)
			}
			// first 是首次风控后的软冷却记录。
			first := AccountTokenRisk{CookieID: cid, Fails: 1, LastFailedAt: 1000, NextTryAt: 2800}
			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.TokenRisks.Save(ctx, first); err != nil {
				t.Fatalf("save first: %v", err)
			}
			// got、found、err 是读回的记录、是否存在与查询错误。
			got, found, err := s.TokenRisks.Get(ctx, cid)
			if err != nil || !found || got != first {
				t.Fatalf("读回首次记录 got=%+v found=%v err=%v", got, found, err)
			}
			// second 是第二次风控后的硬阻断记录，验证 upsert 覆盖全部字段。
			second := AccountTokenRisk{CookieID: cid, Fails: 2, LastFailedAt: 3000, HardBlocked: true}
			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.TokenRisks.Save(ctx, second); err != nil {
				t.Fatalf("save second: %v", err)
			}
			if got, found, err = s.TokenRisks.Get(ctx, cid); err != nil || !found || got != second {
				t.Fatalf("读回硬阻断记录 got=%+v found=%v err=%v", got, found, err)
			}
			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.TokenRisks.Clear(ctx, cid); err != nil {
				t.Fatalf("clear: %v", err)
			}
			if _, found, err = s.TokenRisks.Get(ctx, cid); err != nil || found {
				t.Fatalf("清除后不应有记录 found=%v err=%v", found, err)
			}
			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.TokenRisks.Clear(ctx, cid); err != nil {
				t.Fatalf("重复清除应幂等: %v", err)
			}

			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.TokenRisks.Save(ctx, second); err != nil {
				t.Fatalf("save before delete: %v", err)
			}
			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.Cookies.Delete(ctx, cid); err != nil {
				t.Fatalf("delete cookie: %v", err)
			}
			if _, found, err = s.TokenRisks.Get(ctx, cid); err != nil || found {
				t.Fatalf("删除账号后风控记录应被清理 found=%v err=%v", found, err)
			}
			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.TokenRisks.Save(ctx, AccountTokenRisk{CookieID: "no-such-account", Fails: 1}); err == nil {
				t.Fatal("不存在的账号应被外键拒绝")
			}
			if // err 保存本步骤调用返回的错误，用于断言预期的成功或失败路径。
			err := s.TokenRisks.Save(ctx, AccountTokenRisk{CookieID: " "}); err == nil {
				t.Fatal("空账号标识应被拒绝")
			}
		})
	}
}
