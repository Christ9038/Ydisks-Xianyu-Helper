package server

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
)

// serverDialectTarget 是一种可用的数据库方言及其测试服务器构造方式。
type serverDialectTarget struct {
	// name 是子测试名称。
	name string
	// environment 是外部库地址环境变量；SQLite 为空。
	environment string
}

// serverDialectTargets 返回本次可测的方言：SQLite 恒在，外部库按环境变量追加；
// REQUIRE_MULTIDB=1 时缺少任一外部地址直接失败，避免静默跳过。
func serverDialectTargets(t *testing.T) []serverDialectTarget {
	t.Helper()
	// targets 以 SQLite 起始。
	targets := []serverDialectTarget{{name: "sqlite"}}
	// external 是候选外部方言。
	for _, external := range []serverDialectTarget{{"mysql", "TEST_MYSQL_URL"}, {"postgres", "TEST_POSTGRES_URL"}} {
		if os.Getenv(external.environment) != "" {
			targets = append(targets, external)
		} else if os.Getenv("REQUIRE_MULTIDB") == "1" {
			t.Fatalf("REQUIRE_MULTIDB=1 但缺少 %s", external.environment)
		}
	}
	return targets
}

// newServer 在目标方言的一次性数据库上装配测试服务器，并注册清理。
func (target serverDialectTarget) newServer(t *testing.T, buildCenter func(*db.Store) *automation.Center) (*Server, *db.Store) {
	t.Helper()
	if target.environment == "" {
		// srv、store、cleanup 是 SQLite 测试服务器。
		srv, store, cleanup := newTestServerWithCenter(t, buildCenter)
		t.Cleanup(cleanup)
		return srv, store
	}
	// ctx 是建库上下文。
	ctx := context.Background()
	// base 是外部库管理连接地址。
	base := os.Getenv(target.environment)
	// name 是一次性数据库名。
	name := fmt.Sprintf("srv_test_%d", time.Now().UnixNano())
	// admin、_、err 是管理连接。
	admin, _, err := db.Open(ctx, base)
	if err != nil {
		t.Fatalf("连接 %s: %v", target.name, err)
	}
	// err 是建库错误。
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("创建临时库: %v", err)
	}
	t.Cleanup(func() {
		// err 是删库错误。
		if _, err := admin.ExecContext(context.Background(), "DROP DATABASE "+name); err != nil {
			t.Logf("删除临时库 %s: %v", name, err)
		}
		_ = admin.Close()
	})
	// database、dialect、openErr 是已迁移的临时库连接。
	database, dialect, openErr := db.Open(ctx, replaceDatabaseName(t, base, name))
	if openErr != nil {
		t.Fatalf("打开临时库: %v", openErr)
	}
	// seedErr 是写入基础用户与账号的错误。
	if seedErr := seedServerTestTemplate(database, dialect); seedErr != nil {
		_ = database.Close()
		t.Fatal(seedErr)
	}
	// srv、store、cleanup 是外部库测试服务器。
	srv, store, cleanup := newTestServerOnStore(t, database, dialect, buildCenter)
	// 清理按注册逆序执行，先关闭服务连接再删库。
	t.Cleanup(cleanup)
	return srv, store
}

// replaceDatabaseName 将连接地址中的库名替换为 name，保留认证与查询参数。
func replaceDatabaseName(t *testing.T, raw, name string) string {
	t.Helper()
	if strings.HasPrefix(raw, "mysql://") {
		// base、query 是库名前后两部分；MySQL 地址含 tcp(...) 不能按标准 URL 解析。
		base, query, _ := strings.Cut(raw, "?")
		// slash 是库名分隔位置。
		slash := strings.LastIndex(base, "/")
		if query != "" {
			query = "?" + query
		}
		return base[:slash+1] + name + query
	}
	// parsed、err 是 PostgreSQL 地址。
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal("解析外部库地址失败")
	}
	parsed.Path = "/" + name
	return parsed.String()
}
