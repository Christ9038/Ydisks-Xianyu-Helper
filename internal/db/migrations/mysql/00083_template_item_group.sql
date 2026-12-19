-- +goose Up
-- 商品模板可绑定商品分组：item_group_id 为空表示发布后不分组，非空时发布成功后把新商品写入该分组。
-- 模板按用户隔离、分组按账号隔离，同一模板可发布到多个账号，因此这里不加外键：
-- 保存时只存标识，发布预检按目标账号校验分组归属，不属于目标账号的行直接报错、不发布。
ALTER TABLE product_templates ADD COLUMN item_group_id VARCHAR(64) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE product_templates DROP COLUMN item_group_id;
