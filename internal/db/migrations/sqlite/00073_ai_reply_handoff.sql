-- +goose Up
ALTER TABLE ai_reply_settings ADD COLUMN ai_handoff_enabled INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE ai_reply_settings DROP COLUMN ai_handoff_enabled;
