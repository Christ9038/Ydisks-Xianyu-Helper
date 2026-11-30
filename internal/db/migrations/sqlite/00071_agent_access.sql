-- +goose NO TRANSACTION
-- +goose Up
-- 令牌护栏与 Agent 事件渠道（#136）：write_limit_per_hour=0 表示不限，使升级前签发的令牌保持原行为。
-- 审计表只记录方法、路径与状态码，不保存请求体；令牌撤销后记录仍保留供追查。
ALTER TABLE api_access_tokens ADD COLUMN write_limit_per_hour INTEGER NOT NULL DEFAULT 0;
CREATE TABLE api_access_token_audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    token_id TEXT NOT NULL,
    user_id INTEGER NOT NULL,
    token_prefix TEXT NOT NULL,
    method TEXT NOT NULL,
    path TEXT NOT NULL,
    status INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_api_access_token_audit_token ON api_access_token_audit (token_id, created_at);
-- SQLite 不支持修改 CHECK 约束，只能在关闭外键检查后重建渠道表。
PRAGMA foreign_keys=OFF;
CREATE TABLE notification_channels_new (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    type TEXT NOT NULL CHECK (type IN ('qq','ding_talk','dingtalk','feishu','feishu_app','lark','bark','email','webhook','wechat','telegram','agent_event')),
    config TEXT NOT NULL,
    enabled BOOLEAN DEFAULT TRUE,
    user_id INTEGER NOT NULL DEFAULT 1,
    event_types TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id)
);
INSERT INTO notification_channels_new (id, name, type, config, enabled, user_id, event_types, created_at, updated_at)
SELECT id, name, type, config, enabled, user_id, event_types, created_at, updated_at FROM notification_channels;
DROP TABLE notification_channels;
ALTER TABLE notification_channels_new RENAME TO notification_channels;
PRAGMA foreign_keys=ON;

-- +goose Down
DROP TABLE api_access_token_audit;
ALTER TABLE api_access_tokens DROP COLUMN write_limit_per_hour;
PRAGMA foreign_keys=OFF;
CREATE TABLE notification_channels_rollback (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    type TEXT NOT NULL CHECK (type IN ('qq','ding_talk','dingtalk','feishu','feishu_app','lark','bark','email','webhook','wechat','telegram')),
    config TEXT NOT NULL,
    enabled BOOLEAN DEFAULT TRUE,
    user_id INTEGER NOT NULL DEFAULT 1,
    event_types TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id)
);
INSERT INTO notification_channels_rollback (id, name, type, config, enabled, user_id, event_types, created_at, updated_at)
SELECT id, name, type, config, enabled, user_id, event_types, created_at, updated_at FROM notification_channels WHERE type <> 'agent_event';
DROP TABLE notification_channels;
ALTER TABLE notification_channels_rollback RENAME TO notification_channels;
PRAGMA foreign_keys=ON;
