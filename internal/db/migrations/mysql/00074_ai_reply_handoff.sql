-- +goose Up
ALTER TABLE ai_reply_settings ADD COLUMN ai_handoff_enabled BOOLEAN NOT NULL DEFAULT FALSE;

-- +goose Down
ALTER TABLE ai_reply_settings DROP COLUMN ai_handoff_enabled;
