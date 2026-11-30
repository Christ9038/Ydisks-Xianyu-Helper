-- +goose Up
-- sessions 用户外键在本方言已存在，这里只做数据修正，编号与 SQLite 对齐。
-- 账号已删除的待补偿记录无法再完成，停止重试但保留记录供人工核对。
UPDATE order_reconciliations SET status='abandoned', updated_at=CURRENT_TIMESTAMP
WHERE status='pending' AND NOT EXISTS (SELECT 1 FROM cookies c WHERE c.id=order_reconciliations.cookie_id);

-- +goose Down
UPDATE order_reconciliations SET status='pending', updated_at=CURRENT_TIMESTAMP WHERE status='abandoned';
