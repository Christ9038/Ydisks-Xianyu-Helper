-- +goose Up
-- SQLite 的 sessions 缺少另外两种方言已有的用户级联外键；重建表补齐，无主会话直接丢弃。
CREATE TABLE sessions_new (
    session_id TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL,
    username TEXT NOT NULL,
    is_admin INTEGER DEFAULT 0,
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
INSERT INTO sessions_new (session_id,user_id,username,is_admin,expires_at,created_at) SELECT session_id,user_id,username,is_admin,expires_at,created_at FROM sessions WHERE user_id IN (SELECT id FROM users);
DROP TABLE sessions;
ALTER TABLE sessions_new RENAME TO sessions;
CREATE INDEX idx_sessions_user_id ON sessions(user_id);
-- 账号已删除的待补偿记录无法再完成，停止重试但保留记录供人工核对。
UPDATE order_reconciliations SET status='abandoned', updated_at=CURRENT_TIMESTAMP
WHERE status='pending' AND NOT EXISTS (SELECT 1 FROM cookies c WHERE c.id=order_reconciliations.cookie_id);

-- +goose Down
UPDATE order_reconciliations SET status='pending', updated_at=CURRENT_TIMESTAMP WHERE status='abandoned';
CREATE TABLE sessions_rollback (
    session_id TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL,
    username TEXT NOT NULL,
    is_admin INTEGER DEFAULT 0,
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
INSERT INTO sessions_rollback (session_id,user_id,username,is_admin,expires_at,created_at) SELECT session_id,user_id,username,is_admin,expires_at,created_at FROM sessions;
DROP TABLE sessions;
ALTER TABLE sessions_rollback RENAME TO sessions;
CREATE INDEX idx_sessions_user_id ON sessions(user_id);
