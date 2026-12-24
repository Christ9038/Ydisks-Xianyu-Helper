-- +goose Up
-- 售出记录来源：auto 为自动发货写入，manual 为用户手动补录；只用于展示与导出，不参与发货判断。
ALTER TABLE card_sale_records ADD COLUMN source TEXT NOT NULL DEFAULT 'auto';
-- 售出成本修改留痕：每次修改逐条保存旧值与新值（分）；不含卡密内容，created_at 为 Unix 秒。
CREATE TABLE IF NOT EXISTS card_sale_cost_changes (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER NOT NULL,
    record_id INTEGER NOT NULL,
    old_cost_cents INTEGER NOT NULL,
    new_cost_cents INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_card_sale_cost_changes_record ON card_sale_cost_changes(user_id, record_id, id);

-- +goose Down
DROP TABLE IF EXISTS card_sale_cost_changes;
ALTER TABLE card_sale_records DROP COLUMN source;
