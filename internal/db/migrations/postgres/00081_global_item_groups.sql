-- +goose Up
-- 商品分组全局化：item_groups 去掉 cookie_id 列（账号外键与索引随列一并删除），
-- 分组不再属于某个账号，一组 Agent 配置可被任意账号的商品共用；同名组跨账号不合并，保留各自行。
-- item_group_items 不变：主键 (cookie_id, item_id) 保证每个账号的每个商品至多属于一个分组，
-- 成员可跨账号混在同一分组。
ALTER TABLE item_groups DROP COLUMN cookie_id;

-- +goose Down
-- 回滚恢复账号隔离形态：cookie_id 可空，优先填该组任一成员的账号（取最小值保证确定性），
-- 无成员的分组留 NULL（旧版按账号查询看不到它，但数据不丢；再次升级时原样保留）。
-- 跨账号成员在回滚后仍指向同一分组，旧版路由按账号过滤会看不到其他账号的成员关系。
ALTER TABLE item_groups ADD COLUMN cookie_id TEXT REFERENCES cookies(id) ON DELETE CASCADE;
UPDATE item_groups SET cookie_id = (SELECT MIN(cookie_id) FROM item_group_items WHERE group_id = item_groups.id);
CREATE INDEX idx_item_groups_cookie_id ON item_groups(cookie_id);
