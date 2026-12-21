package db

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

// TestCookiesListOwnedEnabledIDs 验证已启用账号查询覆盖启用、停用、无状态行默认启用及跨用户隔离。
func TestCookiesListOwnedEnabledIDs(t *testing.T) {
	// ctx 是单测上下文。
	ctx := context.Background()
	// database、dialect、openErr 保存临时 SQLite 测试库。
	database, dialect, openErr := Open(ctx, filepath.Join(t.TempDir(), "enabled-ids.db"))
	if openErr != nil {
		t.Fatalf("打开测试库失败: %v", openErr)
	}
	t.Cleanup(func() { _ = database.Close() })
	// store 是测试仓储聚合。
	store := NewStore(database, dialect)

	// insertErr 是预置测试用户 1 和 2 以满足外键约束的错误。
	for _, user := range []struct {
		id       int64
		username string
		email    string
	}{
		{id: 1, username: "u1", email: "u1@example.test"},
		{id: 2, username: "u2", email: "u2@example.test"},
	} {
		// execErr 表示写入测试用户记录失败。
		if _, execErr := database.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (?, ?, ?, 'hash')`, user.id, user.username, user.email); execErr != nil {
			t.Fatalf("预置用户 %d 失败: %v", user.id, execErr)
		}
	}

	// saveEntries 定义待预置的账号及其所属用户与 Cookie。
	for _, entry := range []struct {
		id     string
		userID int64
	}{
		{id: "acc-enabled", userID: 1},
		{id: "acc-disabled", userID: 1},
		{id: "acc-no-status", userID: 1},
		{id: "acc-other-user", userID: 2},
	} {
		// saveErr 是保存测试账号时的数据库错误。
		if saveErr := store.Cookies.Save(ctx, entry.id, "unb="+entry.id, entry.userID); saveErr != nil {
			t.Fatalf("保存账号 %s 失败: %v", entry.id, saveErr)
		}
	}
	// errEnable 是显式标记启用账号状态时的错误。
	if errEnable := store.Cookies.SetStatus(ctx, "acc-enabled", true); errEnable != nil {
		t.Fatalf("设置启用状态失败: %v", errEnable)
	}
	// errDisable 是显式标记停用账号状态时的错误。
	if errDisable := store.Cookies.SetStatus(ctx, "acc-disabled", false); errDisable != nil {
		t.Fatalf("设置停用状态失败: %v", errDisable)
	}
	// errOther 是显式标记其他用户账号启用状态时的错误。
	if errOther := store.Cookies.SetStatus(ctx, "acc-other-user", true); errOther != nil {
		t.Fatalf("设置他户状态失败: %v", errOther)
	}

	// got、err 保存用户 1 查询出的已启用账号标识列表及错误。
	got, err := store.Cookies.ListOwnedEnabledIDs(ctx, 1)
	if err != nil {
		t.Fatalf("ListOwnedEnabledIDs 失败: %v", err)
	}
	// want 是预期按 ID 排序返回的用户 1 已启用账号（含无状态行的默认启用账号）。
	want := []string{"acc-enabled", "acc-no-status"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
	// _, invalidErr 验证非法用户 ID 被拒绝。
	if _, invalidErr := store.Cookies.ListOwnedEnabledIDs(ctx, 0); invalidErr == nil {
		t.Fatal("userID=0 应返回错误")
	}
}
