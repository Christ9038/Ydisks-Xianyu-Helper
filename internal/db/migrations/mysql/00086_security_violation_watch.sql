-- +goose Up
-- 安全中心违规轮询基线：记录账号首次成功读取的基线时间（Unix 毫秒），用于检测新增违规。
-- 已通知过的违规编号单独落表去重，避免 punish_id 不随时间单调递增导致漏报。
CREATE TABLE IF NOT EXISTS security_violation_watch (
    cookie_id VARCHAR(255) PRIMARY KEY,
    baseline_time_ms BIGINT NOT NULL DEFAULT 0,
    updated_at BIGINT NOT NULL DEFAULT 0
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS security_violation_seen (
    cookie_id VARCHAR(255) NOT NULL,
    punish_id VARCHAR(255) NOT NULL,
    PRIMARY KEY (cookie_id, punish_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE IF EXISTS security_violation_seen;
DROP TABLE IF EXISTS security_violation_watch;
