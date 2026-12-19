-- +goose Up
-- 商品分组：item_groups 保存账号内一组商品共用的外部 Agent 配置，字段与 agent_reply_settings 对齐，
-- auth_token 以 enc:v1 加密存储；item_group_items 是分组与商品的成员关系，
-- 主键 (cookie_id, item_id) 保证同一账号下每个商品最多属于一个分组。
-- 买家消息带商品标识且命中分组时使用分组 Agent；分组禁用或地址为空时 Agent 不接手，不回退账号级配置。
CREATE TABLE item_groups (
    id TEXT NOT NULL PRIMARY KEY,
    cookie_id TEXT NOT NULL,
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
CREATE INDEX idx_item_groups_cookie_id ON item_groups(cookie_id);
CREATE TABLE item_group_items (
    cookie_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    group_id TEXT NOT NULL,
    PRIMARY KEY (cookie_id, item_id),
    FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE,
    FOREIGN KEY (group_id) REFERENCES item_groups(id) ON DELETE CASCADE
);
CREATE INDEX idx_item_group_items_group_id ON item_group_items(group_id);

-- +goose Down
DROP TABLE item_group_items;
DROP TABLE item_groups;
