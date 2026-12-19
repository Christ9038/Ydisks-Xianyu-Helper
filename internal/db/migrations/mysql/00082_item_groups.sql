-- +goose Up
-- +goose StatementBegin
-- 商品分组：item_groups 保存账号内一组商品共用的外部 Agent 配置，字段与 agent_reply_settings 对齐，
-- auth_token 以 enc:v1 加密存储；item_group_items 是分组与商品的成员关系，
-- 主键 (cookie_id, item_id) 保证同一账号下每个商品最多属于一个分组。
-- 买家消息带商品标识且命中分组时使用分组 Agent；分组禁用或地址为空时 Agent 不接手，不回退账号级配置。
CREATE TABLE item_groups (
    id VARCHAR(64) NOT NULL,
    cookie_id VARCHAR(255) NOT NULL,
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
    CONSTRAINT fk_item_groups_cookie FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE,
    KEY idx_item_groups_cookie_id (cookie_id)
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
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE item_group_items;
DROP TABLE item_groups;
-- +goose StatementEnd
