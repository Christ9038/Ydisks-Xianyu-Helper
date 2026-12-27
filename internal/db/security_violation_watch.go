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

// historyUnseeded 表示基线由旧版本写入，尚未登记第 1 页的历史编号；与迁移 00087 的列默认值一致。
const historyUnseeded = -1

// SecurityViolationBaseline 是账号的违规轮询基线，时间均为 Unix 毫秒。
type SecurityViolationBaseline struct {
	// TimeMs 是首次成功读取的时间；0 表示尚未建立基线。
	TimeMs int64
	// HistoryBeforeMs 是历史界线：不晚于它的未见违规视为历史；负值表示尚未登记历史编号。
	HistoryBeforeMs int64
}

// Seeded 判断基线是否已建立并登记过第 1 页的历史编号。
func (b SecurityViolationBaseline) Seeded() bool { return b.TimeMs != 0 && b.HistoryBeforeMs >= 0 }

// GetBaseline 返回账号的违规基线；没有记录时返回 TimeMs 为 0 的未登记基线。
func (w *SecurityViolationWatch) GetBaseline(ctx context.Context, cookieID string) (SecurityViolationBaseline, error) {
	// baseline 保存查询到的基线。
	baseline := SecurityViolationBaseline{HistoryBeforeMs: historyUnseeded}
	// err 保存单行查询错误。
	err := w.DB.QueryRowContext(ctx,
		`SELECT baseline_time_ms, history_before_ms FROM security_violation_watch WHERE cookie_id=?`, cookieID).Scan(&baseline.TimeMs, &baseline.HistoryBeforeMs)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return SecurityViolationBaseline{}, err
	}
	return baseline, nil
}

// SeedBaseline 在同一事务内登记历史违规编号并写入基线：中途失败时全部回滚，不会留下看似已登记完成的部分编号。
func (w *SecurityViolationWatch) SeedBaseline(ctx context.Context, cookieID string, baseline SecurityViolationBaseline, punishIDs []string) error {
	// tx、err 是本次登记的事务及其创建错误。
	tx, err := w.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// punishID 是待登记的历史违规编号。
	for _, punishID := range punishIDs {
		// markErr 是单个编号的写入错误。
		if markErr := w.markPunishIDSeen(ctx, tx, cookieID, punishID); markErr != nil {
			return markErr
		}
	}
	// setErr 是基线写入错误。
	if setErr := w.setBaseline(ctx, tx, cookieID, baseline); setErr != nil {
		return setErr
	}
	return tx.Commit()
}

// watchExecutor 是数据库连接与事务共有的写入能力。
type watchExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// SetBaseline 覆盖写入账号的违规基线；账号不存在时由主键写入。
func (w *SecurityViolationWatch) SetBaseline(ctx context.Context, cookieID string, baseline SecurityViolationBaseline) error {
	return w.setBaseline(ctx, w.DB, cookieID, baseline)
}

// setBaseline 用 executor 覆盖写入账号的违规基线。
func (w *SecurityViolationWatch) setBaseline(ctx context.Context, executor watchExecutor, cookieID string, baseline SecurityViolationBaseline) error {
	// err 保存 upsert 执行错误。
	_, err := executor.ExecContext(ctx,
		`INSERT INTO security_violation_watch (cookie_id, baseline_time_ms, history_before_ms, updated_at)
		 VALUES (?, ?, ?, ?)`+
			dialectUpsert(w.Dialect, []string{"cookie_id"}, map[string]string{
				"baseline_time_ms":  "excluded.baseline_time_ms",
				"history_before_ms": "excluded.history_before_ms",
				"updated_at":        "excluded.updated_at",
			}),
		cookieID, baseline.TimeMs, baseline.HistoryBeforeMs, time.Now().Unix())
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
	return w.markPunishIDSeen(ctx, w.DB, cookieID, punishID)
}

// markPunishIDSeen 用 executor 记录已见编号，冲突时忽略。
func (w *SecurityViolationWatch) markPunishIDSeen(ctx context.Context, executor watchExecutor, cookieID, punishID string) error {
	// err 保存插入执行错误。
	_, err := executor.ExecContext(ctx,
		dialectInsertIgnorePrefix(w.Dialect)+
			` INTO security_violation_seen (cookie_id, punish_id) VALUES (?, ?)`+
			dialectInsertIgnore(w.Dialect, []string{"cookie_id", "punish_id"}),
		cookieID, punishID)
	return err
}
