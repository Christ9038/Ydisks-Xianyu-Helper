-- +goose Up
-- 安全中心违规轮询水位：记录每个账号已见过的最高违规编号，用于检测新增违规并推送通知。
CREATE TABLE IF NOT EXISTS security_violation_watch (
    cookie_id VARCHAR(255) PRIMARY KEY,
    last_seen_punish_id BIGINT NOT NULL DEFAULT 0,
    updated_at BIGINT NOT NULL DEFAULT 0
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE IF EXISTS security_violation_watch;
