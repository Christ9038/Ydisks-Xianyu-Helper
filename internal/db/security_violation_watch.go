package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SecurityViolationWatch 保存每个账号已见过的最高违规编号，用于安全中心轮询检测新增违规。
type SecurityViolationWatch struct {
	// DB 是共享数据库连接。
	DB *sql.DB
	// Dialect 决定 upsert 子句的方言写法。
	Dialect Dialect
}

// GetLastSeenPunishID 返回账号已见过的最高违规编号；没有记录时返回 0（尚未建立基线）。
func (w *SecurityViolationWatch) GetLastSeenPunishID(ctx context.Context, cookieID string) (int64, error) {
	// lastSeen 保存查询到的最高违规编号。
	var lastSeen int64
	// err 保存单行查询错误。
	err := w.DB.QueryRowContext(ctx,
		`SELECT last_seen_punish_id FROM security_violation_watch WHERE cookie_id=?`, cookieID).Scan(&lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return lastSeen, nil
}

// SetLastSeenPunishID 覆盖写入账号已见过的最高违规编号；账号不存在时由主键写入。
func (w *SecurityViolationWatch) SetLastSeenPunishID(ctx context.Context, cookieID string, lastSeen int64) error {
	// err 保存 upsert 执行错误。
	_, err := w.DB.ExecContext(ctx,
		`INSERT INTO security_violation_watch (cookie_id, last_seen_punish_id, updated_at)
		 VALUES (?, ?, ?)`+
			dialectUpsert(w.Dialect, []string{"cookie_id"}, map[string]string{
				"last_seen_punish_id": "excluded.last_seen_punish_id",
				"updated_at":          "excluded.updated_at",
			}),
		cookieID, lastSeen, time.Now().Unix())
	return err
}
