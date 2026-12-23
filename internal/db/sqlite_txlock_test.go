package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
)

// TestSQLiteConcurrentReadThenWriteTransactionsQueue 验证并发的先读后写事务排队执行而不是直接报锁。
// 旧 DSN 使用延迟加锁，WAL 下第二个事务在快照过期后写入会立即得到 SQLITE_BUSY。
func TestSQLiteConcurrentReadThenWriteTransactionsQueue(t *testing.T) {
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// database 是经生产 DSN 打开的 SQLite 连接池。
	database, err := sql.Open("sqlite", sqliteDSN(filepath.Join(t.TempDir(), "txlock.db"))) // err 是打开数据库的错误
	if err != nil {
		t.Fatalf("打开数据库: %v", err)
	}
	defer database.Close()
	database.SetMaxOpenConns(8)
	if /* err 是建表错误 */ _, err := database.ExecContext(ctx, `CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)`); err != nil {
		t.Fatalf("建表: %v", err)
	}
	if /* err 是初始化计数错误 */ _, err := database.ExecContext(ctx, `INSERT INTO counter (id, n) VALUES (1, 0)`); err != nil {
		t.Fatalf("初始化: %v", err)
	}
	// workers 是并发事务数。
	const workers = 8
	// start 让所有事务尽量同时开始。
	start := make(chan struct{})
	// wg 等待全部事务结束。
	var wg sync.WaitGroup
	// errs 收集事务失败。
	errs := make(chan error, workers)
	// i 是事务序号。
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			// tx、beginErr 是读写事务及开启错误。
			tx, beginErr := database.BeginTx(ctx, nil)
			if beginErr != nil {
				errs <- beginErr
				return
			}
			defer tx.Rollback()
			// n 是事务内读到的计数。
			var n int
			if /* scanErr 是事务内读取错误 */ scanErr := tx.QueryRowContext(ctx, `SELECT n FROM counter WHERE id = 1`).Scan(&n); scanErr != nil {
				errs <- scanErr
				return
			}
			if /* execErr 是事务内写入错误 */ _, execErr := tx.ExecContext(ctx, `UPDATE counter SET n = ? WHERE id = 1`, n+1); execErr != nil {
				errs <- execErr
				return
			}
			errs <- tx.Commit()
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	// txErr 是单个事务的结果。
	for txErr := range errs {
		if txErr != nil {
			t.Fatalf("并发先读后写事务不应报锁: %v", txErr)
		}
	}
	// final 是全部事务提交后的计数；排队执行时不会丢失更新。
	var final int
	if /* err 是读取最终计数错误 */ err := database.QueryRowContext(ctx, `SELECT n FROM counter WHERE id = 1`).Scan(&final); err != nil {
		t.Fatalf("读取结果: %v", err)
	}
	if final != workers {
		t.Fatalf("计数=%d，期望 %d", final, workers)
	}
}

// TestSQLiteReadOnlyTransactionDoesNotTakeWriteLock 验证只读事务不会因 immediate 模式占住写锁。
func TestSQLiteReadOnlyTransactionDoesNotTakeWriteLock(t *testing.T) {
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// database 是经生产 DSN 打开的 SQLite 连接池。
	database, err := sql.Open("sqlite", sqliteDSN(filepath.Join(t.TempDir(), "readonly.db"))) // err 是打开数据库的错误
	if err != nil {
		t.Fatalf("打开数据库: %v", err)
	}
	defer database.Close()
	if /* err 是建表错误 */ _, err := database.ExecContext(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatalf("建表: %v", err)
	}
	// readTx、beginErr 是保持打开的只读事务。
	readTx, beginErr := database.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if beginErr != nil {
		t.Fatalf("开启只读事务: %v", beginErr)
	}
	defer readTx.Rollback()
	// count 是只读事务内的查询结果。
	var count int
	if /* err 是只读查询错误 */ err := readTx.QueryRowContext(ctx, `SELECT COUNT(*) FROM t`).Scan(&count); err != nil {
		t.Fatalf("只读查询: %v", err)
	}
	// 只读事务未提交时，另一条连接仍能立即写入。
	if /* err 是只读事务期间的写入错误 */ _, err := database.ExecContext(ctx, `INSERT INTO t (id) VALUES (1)`); err != nil {
		t.Fatalf("只读事务期间写入失败: %v", err)
	}
}
