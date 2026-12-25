-- +goose Up
-- 安全中心违规轮询水位：记录每个账号已见过的最高违规编号，用于检测新增违规并推送通知。
CREATE TABLE IF NOT EXISTS security_violation_watch (
    cookie_id TEXT PRIMARY KEY,
    last_seen_punish_id INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

-- +goose Down
DROP TABLE IF EXISTS security_violation_watch;
