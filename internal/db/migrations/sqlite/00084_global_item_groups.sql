-- +goose Up
-- 商品分组全局化：item_groups 去掉 cookie_id 列及账号外键，分组不再属于某个账号，
-- 一组 Agent 配置可被任意账号的商品共用；同名组跨账号不合并，保留各自行。
-- item_group_items 不变：主键 (cookie_id, item_id) 保证每个账号的每个商品至多属于一个分组，
-- 成员可跨账号混在同一分组。SQLite 删带外键的列需重建表，两表一起重建保留全部数据。
CREATE TABLE item_groups_new (
    id TEXT NOT NULL PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 0,
    endpoint_url TEXT NOT NULL DEFAULT '' CHECK (length(endpoint_url) <= 2048),
    auth_token TEXT NOT NULL DEFAULT '',
    request_timeout_seconds INTEGER NOT NULL DEFAULT 15 CHECK (request_timeout_seconds BETWEEN 5 AND 30),
    max_session_seconds INTEGER NOT NULL DEFAULT 120 CHECK (max_session_seconds BETWEEN 10 AND 300),
    order_context_enabled INTEGER NOT NULL DEFAULT 0,
    protocol TEXT NOT NULL DEFAULT 'v1',
    model TEXT NOT NULL DEFAULT '',
    system_prompt TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT INTO item_groups_new (id, name, enabled, endpoint_url, auth_token, request_timeout_seconds,
    max_session_seconds, order_context_enabled, protocol, model, system_prompt, created_at, updated_at)
SELECT id, name, enabled, endpoint_url, auth_token, request_timeout_seconds,
    max_session_seconds, order_context_enabled, protocol, model, system_prompt, created_at, updated_at
FROM item_groups;
CREATE TABLE item_group_items_new (
    cookie_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    group_id TEXT NOT NULL,
    PRIMARY KEY (cookie_id, item_id),
    FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE,
    FOREIGN KEY (group_id) REFERENCES item_groups_new(id) ON DELETE CASCADE
);
INSERT INTO item_group_items_new (cookie_id, item_id, group_id)
SELECT cookie_id, item_id, group_id FROM item_group_items;
DROP TABLE item_group_items;
DROP TABLE item_groups;
ALTER TABLE item_groups_new RENAME TO item_groups;
ALTER TABLE item_group_items_new RENAME TO item_group_items;
CREATE INDEX idx_item_group_items_group_id ON item_group_items(group_id);

-- +goose Down
-- 回滚恢复账号隔离形态：cookie_id 可空，优先填该组任一成员的账号（取最小值保证确定性），
-- 无成员的分组留 NULL（旧版按账号查询看不到它，但数据不丢；再次升级时原样保留）。
-- 跨账号成员在回滚后仍指向同一分组，旧版路由按账号过滤会看不到其他账号的成员关系。
CREATE TABLE item_groups_rollback (
    id TEXT NOT NULL PRIMARY KEY,
    cookie_id TEXT,
    name TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 0,
    endpoint_url TEXT NOT NULL DEFAULT '' CHECK (length(endpoint_url) <= 2048),
    auth_token TEXT NOT NULL DEFAULT '',
    request_timeout_seconds INTEGER NOT NULL DEFAULT 15 CHECK (request_timeout_seconds BETWEEN 5 AND 30),
    max_session_seconds INTEGER NOT NULL DEFAULT 120 CHECK (max_session_seconds BETWEEN 10 AND 300),
    order_context_enabled INTEGER NOT NULL DEFAULT 0,
    protocol TEXT NOT NULL DEFAULT 'v1',
    model TEXT NOT NULL DEFAULT '',
    system_prompt TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE
);
INSERT INTO item_groups_rollback (id, cookie_id, name, enabled, endpoint_url, auth_token, request_timeout_seconds,
    max_session_seconds, order_context_enabled, protocol, model, system_prompt, created_at, updated_at)
SELECT id,
    (SELECT MIN(cookie_id) FROM item_group_items WHERE group_id = item_groups.id),
    name, enabled, endpoint_url, auth_token, request_timeout_seconds,
    max_session_seconds, order_context_enabled, protocol, model, system_prompt, created_at, updated_at
FROM item_groups;
CREATE TABLE item_group_items_rollback (
    cookie_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    group_id TEXT NOT NULL,
    PRIMARY KEY (cookie_id, item_id),
    FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE,
    FOREIGN KEY (group_id) REFERENCES item_groups_rollback(id) ON DELETE CASCADE
);
INSERT INTO item_group_items_rollback (cookie_id, item_id, group_id)
SELECT cookie_id, item_id, group_id FROM item_group_items;
DROP TABLE item_group_items;
DROP TABLE item_groups;
ALTER TABLE item_groups_rollback RENAME TO item_groups;
ALTER TABLE item_group_items_rollback RENAME TO item_group_items;
CREATE INDEX idx_item_groups_cookie_id ON item_groups(cookie_id);
CREATE INDEX idx_item_group_items_group_id ON item_group_items(group_id);
