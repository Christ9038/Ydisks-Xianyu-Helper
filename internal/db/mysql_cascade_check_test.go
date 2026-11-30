package db

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// TestUnsafeMySQLForeignKeyMode 验证只有关闭原生外键的取值被判定为不安全。
func TestUnsafeMySQLForeignKeyMode(t *testing.T) {
	// value、want 是变量取值与预期判断。
	for value, want := range map[string]bool{"OFF": true, "off": true, "0": true, "ON": false, "1": false, "": false} {
		if unsafeMySQLForeignKeyMode(value) != want {
			t.Errorf("取值 %q 应判定为 %v", value, want)
		}
	}
}

// TestWarnUnsafeMySQLCascadeIgnoresQueryFailure 验证查询不到变量时不记录警告。
func TestWarnUnsafeMySQLCascadeIgnoresQueryFailure(t *testing.T) {
	// database、err 是不支持 SHOW VARIABLES 的 SQLite 连接。
	database, err := sql.Open("sqlite", sqliteDSN(t.TempDir()+"/warn.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if captureWarning(t, database) != "" {
		t.Fatal("查询失败时不应记录警告")
	}
}

// TestMultiDB_MySQLCascadeWarningMatchesServer 验证警告与 MySQL 实际外键模式一致。
func TestMultiDB_MySQLCascadeWarningMatchesServer(t *testing.T) {
	if os.Getenv("TEST_MYSQL_URL") == "" {
		if os.Getenv("REQUIRE_MULTIDB") == "1" {
			t.Fatal("REQUIRE_MULTIDB=1 但缺少 TEST_MYSQL_URL")
		}
		t.Skip("未配置 TEST_MYSQL_URL")
	}
	// database、_、err 是 MySQL 连接。
	database, _, err := Open(context.Background(), os.Getenv("TEST_MYSQL_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	// unsafe 是服务器是否由 SQL 层处理外键；旧版本没有该变量时保持 false。
	var name, value string
	// queryErr 在变量不存在时非空。
	queryErr := database.QueryRow(`SHOW GLOBAL VARIABLES LIKE 'innodb_native_foreign_keys'`).Scan(&name, &value)
	// unsafe 是依据查询结果得出的预期判断。
	unsafe := queryErr == nil && unsafeMySQLForeignKeyMode(value)
	if strings.Contains(captureWarning(t, database), "innodb_native_foreign_keys") != unsafe {
		t.Fatalf("警告与实际外键模式不一致: value=%q err=%v", value, queryErr)
	}
}

// captureWarning 返回检查过程中写出的日志文本。
func captureWarning(t *testing.T, database *sql.DB) string {
	t.Helper()
	// output 收集日志。
	var output bytes.Buffer
	// previous 是原默认日志器。
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	defer slog.SetDefault(previous)
	warnUnsafeMySQLCascade(context.Background(), database)
	return output.String()
}
