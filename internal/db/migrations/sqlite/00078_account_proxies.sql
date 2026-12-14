-- +goose Up
-- 账号级 IP 代理：account_proxies 保存每个管理员配置的 HTTP/HTTPS/SOCKS5 代理，password 以 enc:v1 加密存储。
-- cookies.proxy_id 为空表示直连；外键 ON DELETE RESTRICT 由数据库保证“代理下仍有账号时不可删除”，杜绝并发删除与转移留下悬空绑定。
-- last_check_at 为 Unix 秒，0 表示从未检测。
CREATE TABLE account_proxies (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    name TEXT NOT NULL,
    scheme TEXT NOT NULL,
    host TEXT NOT NULL,
    port INTEGER NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    password TEXT NOT NULL DEFAULT '',
    last_check_at BIGINT NOT NULL DEFAULT 0,
    last_check_ok INTEGER NOT NULL DEFAULT 0,
    last_check_ip TEXT NOT NULL DEFAULT '',
    last_check_latency_ms INTEGER NOT NULL DEFAULT 0,
    last_check_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    UNIQUE (user_id, name)
);
ALTER TABLE cookies ADD COLUMN proxy_id INTEGER NULL REFERENCES account_proxies(id) ON DELETE RESTRICT;
CREATE INDEX idx_cookies_proxy_id ON cookies(proxy_id);

-- +goose Down
DROP INDEX idx_cookies_proxy_id;
ALTER TABLE cookies DROP COLUMN proxy_id;
DROP TABLE account_proxies;
