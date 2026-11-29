-- +goose Up
-- 令牌护栏与 Agent 事件渠道（#136）：write_limit_per_hour=0 表示不限，使升级前签发的令牌保持原行为。
-- 审计表只记录方法、路径与状态码，不保存请求体；令牌撤销后记录仍保留供追查。
ALTER TABLE api_access_tokens ADD COLUMN write_limit_per_hour INTEGER NOT NULL DEFAULT 0;
CREATE TABLE api_access_token_audit (
    id BIGSERIAL PRIMARY KEY,
    token_id VARCHAR(36) NOT NULL,
    user_id BIGINT NOT NULL,
    token_prefix VARCHAR(32) NOT NULL,
    method VARCHAR(8) NOT NULL,
    path VARCHAR(512) NOT NULL,
    status INTEGER NOT NULL,
    created_at BIGINT NOT NULL
);
CREATE INDEX idx_api_access_token_audit_token ON api_access_token_audit (token_id, created_at);
ALTER TABLE notification_channels DROP CONSTRAINT IF EXISTS notification_channels_type_check;
ALTER TABLE notification_channels ADD CONSTRAINT notification_channels_type_check CHECK (type IN ('qq','ding_talk','dingtalk','feishu','feishu_app','lark','bark','email','webhook','wechat','telegram','agent_event'));

-- +goose Down
DROP TABLE api_access_token_audit;
ALTER TABLE api_access_tokens DROP COLUMN write_limit_per_hour;
DELETE FROM notification_channels WHERE type = 'agent_event';
ALTER TABLE notification_channels DROP CONSTRAINT IF EXISTS notification_channels_type_check;
ALTER TABLE notification_channels ADD CONSTRAINT notification_channels_type_check CHECK (type IN ('qq','ding_talk','dingtalk','feishu','feishu_app','lark','bark','email','webhook','wechat','telegram'));
