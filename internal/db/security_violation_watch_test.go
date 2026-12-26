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
