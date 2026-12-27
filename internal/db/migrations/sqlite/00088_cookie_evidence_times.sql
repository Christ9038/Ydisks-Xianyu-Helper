-- +goose Up
-- 最近一次登录续期成功、用户重新登录（扫码或手动保存 Cookie）与确认登录有效的检查发起的时间（Unix 纳秒，0 表示没有记录）；只用于解除平台阻断，不属于凭证内容，也不影响凭证版本号。
ALTER TABLE cookies ADD COLUMN session_renewed_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cookies ADD COLUMN manual_updated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cookies ADD COLUMN login_confirmed_at INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE cookies DROP COLUMN login_confirmed_at;
ALTER TABLE cookies DROP COLUMN manual_updated_at;
ALTER TABLE cookies DROP COLUMN session_renewed_at;
