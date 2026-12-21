-- +goose Up
-- 个人全局 Agent 独立保存，默认关闭，不迁移或启用历史 AI/账号 Agent 配置。
CREATE TABLE global_agent_reply_settings (
    user_id BIGINT NOT NULL PRIMARY KEY,
    enabled TINYINT(1) NOT NULL DEFAULT 0,
    endpoint_url VARCHAR(2048) NOT NULL DEFAULT '',
    auth_token TEXT NOT NULL,
    request_timeout_seconds INT NOT NULL DEFAULT 15 CHECK (request_timeout_seconds BETWEEN 5 AND 30),
    max_session_seconds INT NOT NULL DEFAULT 120 CHECK (max_session_seconds BETWEEN 10 AND 300),
    order_context_enabled TINYINT(1) NOT NULL DEFAULT 0,
    protocol VARCHAR(16) NOT NULL DEFAULT 'v1',
    model VARCHAR(255) NOT NULL DEFAULT '',
    system_prompt VARCHAR(2000) NOT NULL DEFAULT '',
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- +goose Down
DROP TABLE global_agent_reply_settings;
