-- +goose Up
-- +goose StatementBegin
-- 消息 Token 风控阻断（#172）：记录连续风控失败次数与冷却截止时间，跨账号重启和进程重启保持有效，
-- 防止续期后重启或容器重启立即再次请求平台。hard_blocked=1 表示连续两次风控，只能由用户手动操作解除。
-- 时间列均为 Unix 秒；表中不保存 Cookie、Token 或其他凭证内容。
CREATE TABLE IF NOT EXISTS account_token_risk (
    cookie_id       VARCHAR(255) PRIMARY KEY,
    fails           INT NOT NULL DEFAULT 0,
    last_failed_at  BIGINT NOT NULL DEFAULT 0,
    next_try_at     BIGINT NOT NULL DEFAULT 0,
    hard_blocked    INT NOT NULL DEFAULT 0,
    updated_at      TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_account_token_risk_cookie FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS account_token_risk;
-- +goose StatementEnd
