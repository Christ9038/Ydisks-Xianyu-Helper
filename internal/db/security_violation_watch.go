package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// SecurityViolationWatch 保存每个账号的安全中心违规轮询基线，并记录已通知过的违规编号，
// 用于检测新增违规。基线按违规时间（毫秒）判断，不依赖 punish_id 的单调性。
type SecurityViolationWatch struct {
	// DB 是共享数据库连接。
	DB *sql.DB
	// Dialect 决定 upsert 子句的方言写法。
	Dialect Dialect
}

// GetBaselineTime 返回账号的违规基线时间（Unix 毫秒）；没有记录时返回 0（尚未建立基线）。
func (w *SecurityViolationWatch) GetBaselineTime(ctx context.Context, cookieID string) (int64, error) {
	// baseline 保存查询到的基线时间。
	var baseline int64
	// err 保存单行查询错误。
	err := w.DB.QueryRowContext(ctx,
		`SELECT baseline_time_ms FROM security_violation_watch WHERE cookie_id=?`, cookieID).Scan(&baseline)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return baseline, nil
}

// SetBaselineTime 覆盖写入账号的违规基线时间；账号不存在时由主键写入。
func (w *SecurityViolationWatch) SetBaselineTime(ctx context.Context, cookieID string, baselineTimeMs int64) error {
	// err 保存 upsert 执行错误。
	_, err := w.DB.ExecContext(ctx,
		`INSERT INTO security_violation_watch (cookie_id, baseline_time_ms, updated_at)
		 VALUES (?, ?, ?)`+
			dialectUpsert(w.Dialect, []string{"cookie_id"}, map[string]string{
				"baseline_time_ms": "excluded.baseline_time_ms",
				"updated_at":       "excluded.updated_at",
			}),
		cookieID, baselineTimeMs, time.Now().Unix())
	return err
}

// SeenPunishIDs 返回账号已通知过的违规编号集合，用于本轮判断是否重复通知。
func (w *SecurityViolationWatch) SeenPunishIDs(ctx context.Context, cookieID string) (map[string]struct{}, error) {
	// rows 保存该账号已通知违规编号的查询结果集。
	rows, err := w.DB.QueryContext(ctx,
		`SELECT punish_id FROM security_violation_seen WHERE cookie_id=?`, cookieID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// seen 保存已通知违规编号集合。
	seen := make(map[string]struct{})
	for rows.Next() {
		// punishID 是当前遍历到的违规编号。
		var punishID string
		// scanErr 表示当前行无法读取违规编号的原因。
		if scanErr := rows.Scan(&punishID); scanErr != nil {
			return nil, scanErr
		}
		seen[punishID] = struct{}{}
	}
	return seen, rows.Err()
}

// MarkPunishIDSeen 记录某个违规编号已通知，冲突时忽略（幂等）。
func (w *SecurityViolationWatch) MarkPunishIDSeen(ctx context.Context, cookieID, punishID string) error {
	// err 保存插入执行错误。
	_, err := w.DB.ExecContext(ctx,
		dialectInsertIgnorePrefix(w.Dialect)+
			` INTO security_violation_seen (cookie_id, punish_id) VALUES (?, ?)`+
			dialectInsertIgnore(w.Dialect, []string{"cookie_id", "punish_id"}),
		cookieID, punishID)
	return err
}
