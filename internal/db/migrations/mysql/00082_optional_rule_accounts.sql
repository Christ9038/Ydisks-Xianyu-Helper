-- +goose Up
-- 集成顺序为 00081 后 00082；只改变可空性，不改旧规则。
ALTER TABLE automation_rules MODIFY cookie_id VARCHAR(255) NULL;
-- +goose Down
-- 保留无账号规则，禁止回退时删除用户配置。
SELECT 1;
