-- +goose Up
-- 安全中心违规轮询基线：记录账号首次成功读取的基线时间（Unix 毫秒），用于检测新增违规。
-- 已通知过的违规编号单独落表去重，避免 punish_id 不随时间单调递增导致漏报。
CREATE TABLE IF NOT EXISTS security_violation_watch (
    cookie_id TEXT PRIMARY KEY,
    baseline_time_ms INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS security_violation_seen (
    cookie_id TEXT NOT NULL,
    punish_id TEXT NOT NULL,
    PRIMARY KEY (cookie_id, punish_id)
);

-- +goose Down
DROP TABLE IF EXISTS security_violation_seen;
DROP TABLE IF EXISTS security_violation_watch;
