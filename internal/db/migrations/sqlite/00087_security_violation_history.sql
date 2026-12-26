-- +goose Up
-- 历史界线（Unix 毫秒）：不晚于它的未见违规视为历史，不通知；-1 表示旧版本基线尚未登记历史编号，下一次扫描时补记。
ALTER TABLE security_violation_watch ADD COLUMN history_before_ms INTEGER NOT NULL DEFAULT -1;

-- +goose Down
ALTER TABLE security_violation_watch DROP COLUMN history_before_ms;
