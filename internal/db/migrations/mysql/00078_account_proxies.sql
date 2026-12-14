-- +goose Up
-- +goose StatementBegin
-- 账号级 IP 代理：account_proxies 保存每个管理员配置的 HTTP/HTTPS/SOCKS5 代理，password 以 enc:v1 加密存储。
-- cookies.proxy_id 为空表示直连；外键 ON DELETE RESTRICT 由数据库保证“代理下仍有账号时不可删除”，杜绝并发删除与转移留下悬空绑定。
-- last_check_at 为 Unix 秒，0 表示从未检测。
CREATE TABLE account_proxies (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    name VARCHAR(191) NOT NULL,
    scheme VARCHAR(16) NOT NULL,
    host VARCHAR(255) NOT NULL,
    port INTEGER NOT NULL,
    username VARCHAR(255) NOT NULL DEFAULT '',
    password TEXT NOT NULL,
    last_check_at BIGINT NOT NULL DEFAULT 0,
    last_check_ok INTEGER NOT NULL DEFAULT 0,
    last_check_ip VARCHAR(64) NOT NULL DEFAULT '',
    last_check_latency_ms INTEGER NOT NULL DEFAULT 0,
    last_check_error TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    CONSTRAINT fk_account_proxies_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    UNIQUE KEY uk_account_proxies_name (user_id, name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
ALTER TABLE cookies ADD COLUMN proxy_id BIGINT NULL;
ALTER TABLE cookies ADD CONSTRAINT fk_cookies_proxy FOREIGN KEY (proxy_id) REFERENCES account_proxies(id) ON DELETE RESTRICT;
CREATE INDEX idx_cookies_proxy_id ON cookies(proxy_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE cookies DROP FOREIGN KEY fk_cookies_proxy;
DROP INDEX idx_cookies_proxy_id ON cookies;
ALTER TABLE cookies DROP COLUMN proxy_id;
DROP TABLE account_proxies;
-- +goose StatementEnd
