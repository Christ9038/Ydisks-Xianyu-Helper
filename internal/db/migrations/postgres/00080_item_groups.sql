-- +goose Up
-- 商品分组：item_groups 保存某个用户的一组商品共用的外部 Agent 配置，字段与 agent_reply_settings 对齐，
-- auth_token 以 enc:v1 加密存储（密文 owner 为分组标识）。分组按用户隔离、可跨该用户的多个账号。
-- item_group_items 是分组与商品的成员关系，主键 (cookie_id, item_id) 保证每个账号的每个商品至多属于一个分组。
-- 分组未启用或未填地址时，命中商品回退账号级 Agent 配置。
-- product_templates.item_group_id 为空表示发布后不分组；分组可能在模板保存后被删除，因此不加外键，发布预检时校验。
CREATE TABLE item_groups (
    id TEXT NOT NULL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 0,
    endpoint_url TEXT NOT NULL DEFAULT '' CHECK (char_length(endpoint_url) <= 2048),
    auth_token TEXT NOT NULL DEFAULT '',
    request_timeout_seconds INTEGER NOT NULL DEFAULT 15 CHECK (request_timeout_seconds BETWEEN 5 AND 30),
    max_session_seconds INTEGER NOT NULL DEFAULT 120 CHECK (max_session_seconds BETWEEN 10 AND 300),
    order_context_enabled INTEGER NOT NULL DEFAULT 0,
    protocol VARCHAR(16) NOT NULL DEFAULT 'v1',
    model VARCHAR(255) NOT NULL DEFAULT '',
    system_prompt VARCHAR(2000) NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX idx_item_groups_user_id ON item_groups(user_id);
CREATE TABLE item_group_items (
    cookie_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    group_id TEXT NOT NULL,
    PRIMARY KEY (cookie_id, item_id),
    FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE,
    FOREIGN KEY (group_id) REFERENCES item_groups(id) ON DELETE CASCADE
);
CREATE INDEX idx_item_group_items_group_id ON item_group_items(group_id);
ALTER TABLE product_templates ADD COLUMN item_group_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE product_templates DROP COLUMN item_group_id;
DROP TABLE item_group_items;
DROP TABLE item_groups;
