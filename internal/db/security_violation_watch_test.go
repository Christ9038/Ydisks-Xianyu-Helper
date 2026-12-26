package db

import (
	"context"
	"testing"
)

// TestDeleteCookieRemovesSecurityViolationState 验证删除账号会清理违规基线与已通知编号，重新添加同一账号不沿用旧状态。
func TestDeleteCookieRemovesSecurityViolationState(t *testing.T) {
	// store、cleanup 提供迁移后的 SQLite 测试数据库。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试共用的数据库上下文。
	ctx := context.Background()
	// cookieID 是将被删除的账号。
	_, cookieID := seedAccount(t, store)
	// err 是写入违规基线的错误。
	if err := store.SecurityViolationWatch.SetBaseline(ctx, cookieID, SecurityViolationBaseline{TimeMs: 100, HistoryBeforeMs: 50}); err != nil {
		t.Fatal(err)
	}
	// 重复登记同一编号必须幂等。
	for range 2 {
		// err 是登记已通知编号的错误。
		if err := store.SecurityViolationWatch.MarkPunishIDSeen(ctx, cookieID, "p1"); err != nil {
			t.Fatal(err)
		}
	}
	// seen、err 是删除前的已通知编号及读取错误。
	if seen, err := store.SecurityViolationWatch.SeenPunishIDs(ctx, cookieID); err != nil || len(seen) != 1 {
		t.Fatalf("seen=%v err=%v", seen, err)
	}
	// err 是删除账号的错误。
	if err := store.Cookies.Delete(ctx, cookieID); err != nil {
		t.Fatal(err)
	}
	// baseline、err 是删除后的违规基线及读取错误。
	if baseline, err := store.SecurityViolationWatch.GetBaseline(ctx, cookieID); err != nil || baseline.TimeMs != 0 || baseline.Seeded() {
		t.Fatalf("baseline=%+v err=%v", baseline, err)
	}
	// seen、err 是删除后的已通知编号及读取错误。
	if seen, err := store.SecurityViolationWatch.SeenPunishIDs(ctx, cookieID); err != nil || len(seen) != 0 {
		t.Fatalf("seen=%v err=%v", seen, err)
	}
}

// TestSeedBaselineIsAtomic 验证登记历史编号中途失败时，已写入的编号与基线一并回滚。
func TestSeedBaselineIsAtomic(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// cookieID 是已存在的账号，避免外键错误掩盖故障触发器。
	_, cookieID := seedAccount(t, store)
	// triggerErr 是创建故障触发器的错误；触发器让第二个编号写入失败。
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER fail_seen BEFORE INSERT ON security_violation_seen WHEN NEW.punish_id='b' BEGIN SELECT RAISE(ABORT, 'boom'); END`); triggerErr != nil {
		t.Fatal(triggerErr)
	}
	// baseline 是待写入的基线。
	baseline := SecurityViolationBaseline{TimeMs: 100, HistoryBeforeMs: 50}
	if store.SecurityViolationWatch.SeedBaseline(ctx, cookieID, baseline, []string{"a", "b"}) == nil {
		t.Fatal("编号写入失败时应返回错误")
	}
	// seen、seenErr 是回滚后的已见编号。
	seen, seenErr := store.SecurityViolationWatch.SeenPunishIDs(ctx, cookieID)
	// stored、storedErr 是回滚后的基线。
	stored, storedErr := store.SecurityViolationWatch.GetBaseline(ctx, cookieID)
	if seenErr != nil || storedErr != nil || len(seen) != 0 || stored.TimeMs != 0 {
		t.Fatalf("失败后应全部回滚: seen=%v baseline=%+v err=%v/%v", seen, stored, seenErr, storedErr)
	}
	// dropErr 是移除故障触发器的错误。
	if _, dropErr := store.DB.ExecContext(ctx, `DROP TRIGGER fail_seen`); dropErr != nil {
		t.Fatal(dropErr)
	}
	// seedErr 是故障排除后重新登记的错误。
	if seedErr := store.SecurityViolationWatch.SeedBaseline(ctx, cookieID, baseline, []string{"a", "b"}); seedErr != nil {
		t.Fatal(seedErr)
	}
	seen, seenErr = store.SecurityViolationWatch.SeenPunishIDs(ctx, cookieID)
	stored, storedErr = store.SecurityViolationWatch.GetBaseline(ctx, cookieID)
	if seenErr != nil || storedErr != nil || len(seen) != 2 || stored != baseline {
		t.Fatalf("重新登记应写入全部编号与基线: seen=%v baseline=%+v err=%v/%v", seen, stored, seenErr, storedErr)
	}
}
