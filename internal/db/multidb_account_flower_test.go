package db

import (
	"context"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

// TestMultiDB_AccountTaskFlower 在 SQLite、MySQL、Postgres 上验证迁移 00077 的求小红花开关与候选查询：
// 开关的插入与 ON CONFLICT 更新、只开启求花的账号进入启用列表，以及按确认收货时间倒序、窗口过滤和运行记录排除的候选订单。
func TestMultiDB_AccountTaskFlower(t *testing.T) {
	// tg 是当前验证的数据库目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是本目标所有数据库调用共用的上下文。
			ctx := context.Background()
			// s 是当前数据库目标的存储。
			s := tg.store
			// suffix 区分同一数据库内多次运行的测试数据。
			suffix := fmt.Sprintf("%d", atomic.AddUint64(&multidbCounter, 1))
			// username 是本次测试的唯一用户名。
			username := tg.name + "_flower_" + suffix
			if ok, err := s.Users.Create(ctx, username, username+"@e.com", "pw"); err != nil || !ok { // ok、err 是用户创建结果。
				t.Fatalf("create user: ok=%v err=%v", ok, err)
			}
			// user 是账号归属用户。
			user, _ := s.Users.GetByUsername(ctx, username)
			// cookieID 是本次测试的账号标识。
			cookieID := tg.name + "_flower_cookie_" + suffix
			if err := s.Cookies.Save(ctx, cookieID, "unb=1; _m_h5_tk=token_1", user.ID); err != nil { // err 是账号保存错误。
				t.Fatal(err)
			}

			// 首次插入：只开启求花。
			if err := s.AccountTasks.Upsert(ctx, AccountTaskSettings{CookieID: cookieID, AutoFlowerEnabled: true}); err != nil { // err 是插入错误。
				t.Fatalf("insert flower settings: %v", err)
			}
			// stored、err 是插入后的设置。
			stored, err := s.AccountTasks.Get(ctx, cookieID)
			if err != nil || !stored.AutoFlowerEnabled || stored.AutoRateEnabled || stored.AutoPolishEnabled {
				t.Fatalf("flower-only settings=%+v err=%v", stored, err)
			}
			// enabled、enabledErr 是启用任务列表；只开启求花的账号必须在列。
			enabled, enabledErr := s.AccountTasks.Enabled(ctx)
			// found 表示启用列表里是否有本账号且求花开关为开。
			found := false
			// row 是启用列表中的一条设置。
			for _, row := range enabled {
				if row.CookieID == cookieID && row.AutoFlowerEnabled {
					found = true
				}
			}
			if enabledErr != nil || !found {
				t.Fatalf("flower-only account should be enabled: %+v err=%v", enabled, enabledErr)
			}
			// 保留模式：旧客户端未携带求花开关，只改评价；ON CONFLICT 不得覆盖已开启的求花列。
			if err := s.AccountTasks.Upsert(ctx, AccountTaskSettings{CookieID: cookieID, AutoRateEnabled: true, KeepAutoFlower: true}); err != nil { // err 是保留模式写入错误。
				t.Fatalf("keep flower upsert: %v", err)
			}
			if stored, err = s.AccountTasks.Get(ctx, cookieID); err != nil || !stored.AutoFlowerEnabled || !stored.AutoRateEnabled {
				t.Fatalf("keep flower settings=%+v err=%v", stored, err)
			}
			// 冲突更新：关闭求花、开启评价，验证 ON CONFLICT 会更新求花列。
			if err := s.AccountTasks.Upsert(ctx, AccountTaskSettings{CookieID: cookieID, AutoRateEnabled: true}); err != nil { // err 是更新错误。
				t.Fatalf("update settings: %v", err)
			}
			if stored, err = s.AccountTasks.Get(ctx, cookieID); err != nil || stored.AutoFlowerEnabled || !stored.AutoRateEnabled {
				t.Fatalf("updated settings=%+v err=%v", stored, err)
			}

			// now 是窗口计算使用的固定当前时间。
			now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
			// seed 写入一个已确认收货订单及其确认收货时间文本。
			seed := func(orderID, completedAt string) {
				t.Helper()
				if err := s.Orders.Upsert(ctx, orderID, OrderUpsertOpts{CookieID: cookieID, OrderStatus: "completed"}); err != nil { // err 是订单写入错误。
					t.Fatal(err)
				}
				if _, err := s.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`, completedAt, orderID); err != nil { // err 是时间写入错误。
					t.Fatal(err)
				}
			}
			// prefix 让订单号在共享数据库中唯一。
			prefix := tg.name + "-" + suffix + "-"
			seed(prefix+"old", now.Add(-73*time.Hour).Format(time.RFC3339Nano))
			seed(prefix+"recent-1", now.Add(-2*time.Hour).Format(time.RFC3339Nano))
			seed(prefix+"recent-2", now.Add(-1*time.Hour).Format(time.RFC3339Nano))
			seed(prefix+"done", now.Add(-30*time.Minute).Format(time.RFC3339Nano))
			// done 订单已有成功的求花运行记录，不应再成为候选。
			doneRun := AccountTaskRun{RunKey: "flower:" + cookieID + ":" + prefix + "done", CookieID: cookieID, TaskType: "auto_flower", TargetID: prefix + "done"}
			if claimed, err := s.AccountTasks.ClaimRun(ctx, doneRun, 100); err != nil || !claimed { // claimed、err 是运行抢占结果。
				t.Fatalf("claim done run=%v err=%v", claimed, err)
			}
			if err := s.AccountTasks.FinishRun(ctx, doneRun.RunKey, "success", 1, 0, "", 0); err != nil { // err 是运行收口错误。
				t.Fatal(err)
			}

			// candidates、candidatesErr 是求花候选及查询错误。
			candidates, candidatesErr := s.AccountTasks.DueAutoFlowerOrderIDs(ctx, cookieID, 200, now)
			// want 是期望候选：窗口内、未求过，按确认收货时间倒序。
			want := []string{prefix + "recent-2", prefix + "recent-1"}
			if candidatesErr != nil || !reflect.DeepEqual(candidates, want) {
				t.Fatalf("flower candidates=%v want=%v err=%v", candidates, want, candidatesErr)
			}
			// rateCandidates、rateErr 验证共享查询重构后自动评价候选仍按时间升序、且不受求花运行记录影响。
			rateCandidates, rateErr := s.AccountTasks.DueAutoRateOrderIDs(ctx, cookieID, 200)
			// wantRate 是期望的评价候选。
			wantRate := []string{prefix + "old", prefix + "recent-1", prefix + "recent-2", prefix + "done"}
			if rateErr != nil || !reflect.DeepEqual(rateCandidates, wantRate) {
				t.Fatalf("rate candidates=%v want=%v err=%v", rateCandidates, wantRate, rateErr)
			}
		})
	}
}
