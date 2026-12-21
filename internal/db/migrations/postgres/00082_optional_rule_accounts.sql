-- +goose Up
-- 集成顺序为 00081 后 00082；只改变可空性，不改旧规则。
ALTER TABLE automation_rules ALTER COLUMN cookie_id DROP NOT NULL;
ALTER TABLE automation_rules ALTER COLUMN cookie_id DROP DEFAULT;
-- +goose Down
-- 保留无账号规则，禁止回退时删除用户配置。
SELECT 1;
