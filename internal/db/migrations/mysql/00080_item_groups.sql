-- +goose Up
-- 商品分组：item_groups 保存某个用户的一组商品共用的外部 Agent 配置，字段与 agent_reply_settings 对齐，
-- auth_token 以 enc:v1 加密存储（密文 owner 为分组标识）。分组按用户隔离、可跨该用户的多个账号。
-- item_group_items 是分组与商品的成员关系，主键 (cookie_id, item_id) 保证每个账号的每个商品至多属于一个分组。
-- 分组未启用或未填地址时，命中商品回退账号级 Agent 配置。
-- product_templates.item_group_id 为空表示发布后不分组；分组可能在模板保存后被删除，因此不加外键，发布预检时校验。
-- +goose StatementBegin
CREATE TABLE item_groups (
    id VARCHAR(64) NOT NULL,
    user_id BIGINT NOT NULL,
    name VARCHAR(191) NOT NULL DEFAULT '',
    enabled TINYINT(1) NOT NULL DEFAULT 0,
    endpoint_url VARCHAR(2048) NOT NULL DEFAULT '',
    auth_token TEXT NOT NULL,
    request_timeout_seconds INT NOT NULL DEFAULT 15,
    max_session_seconds INT NOT NULL DEFAULT 120,
    order_context_enabled TINYINT(1) NOT NULL DEFAULT 0,
    protocol VARCHAR(16) NOT NULL DEFAULT 'v1',
    model VARCHAR(255) NOT NULL DEFAULT '',
    system_prompt VARCHAR(2000) NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    PRIMARY KEY (id),
    CONSTRAINT chk_item_groups_request_timeout CHECK (request_timeout_seconds BETWEEN 5 AND 30),
    CONSTRAINT chk_item_groups_max_session CHECK (max_session_seconds BETWEEN 10 AND 300),
    CONSTRAINT fk_item_groups_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    KEY idx_item_groups_user_id (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE item_group_items (
    cookie_id VARCHAR(255) NOT NULL,
    item_id VARCHAR(255) NOT NULL,
    group_id VARCHAR(64) NOT NULL,
    PRIMARY KEY (cookie_id, item_id),
    CONSTRAINT fk_item_group_items_cookie FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE,
    CONSTRAINT fk_item_group_items_group FOREIGN KEY (group_id) REFERENCES item_groups(id) ON DELETE CASCADE,
    KEY idx_item_group_items_group_id (group_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
ALTER TABLE product_templates ADD COLUMN item_group_id VARCHAR(64) NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE product_templates DROP COLUMN item_group_id;
DROP TABLE item_group_items;
DROP TABLE item_groups;
-- +goose StatementEnd
