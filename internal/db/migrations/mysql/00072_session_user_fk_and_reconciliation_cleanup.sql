-- +goose Up
-- sessions 用户外键在本方言已存在，这里只做数据修正，编号与 SQLite 对齐。
-- 账号已删除的待补偿记录无法再完成，停止重试但保留记录供人工核对。
UPDATE order_reconciliations SET status='abandoned', updated_at=CURRENT_TIMESTAMP
WHERE status='pending' AND NOT EXISTS (SELECT 1 FROM cookies c WHERE c.id=order_reconciliations.cookie_id);

-- 清理此前删除账号时因 MySQL 上游缺陷 #121367 遗留的规则动作；变量绑定随动作级联删除。
DELETE FROM automation_rule_actions WHERE rule_id NOT IN (SELECT id FROM automation_rules);

-- +goose Down
UPDATE order_reconciliations SET status='pending', updated_at=CURRENT_TIMESTAMP WHERE status='abandoned';
