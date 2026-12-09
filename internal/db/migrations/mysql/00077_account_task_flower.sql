-- +goose Up
-- 账号级“自动求小红花”开关；1 表示买家确认收货后自动向买家索要小红花（每单一次），默认关闭。
ALTER TABLE account_task_settings ADD COLUMN auto_flower_enabled TINYINT(1) NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE account_task_settings DROP COLUMN auto_flower_enabled;
