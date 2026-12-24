-- +goose Up
-- 售出记录来源：auto 为自动发货写入，manual 为用户手动补录；只用于展示与导出，不参与发货判断。
ALTER TABLE card_sale_records ADD COLUMN source VARCHAR(16) NOT NULL DEFAULT 'auto';
-- 售出成本修改留痕：每次修改逐条保存旧值与新值（分）；不含卡密内容，created_at 为 Unix 秒。
CREATE TABLE IF NOT EXISTS card_sale_cost_changes (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    record_id BIGINT NOT NULL,
    old_cost_cents BIGINT NOT NULL,
    new_cost_cents BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    INDEX idx_card_sale_cost_changes_record (user_id, record_id, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE IF EXISTS card_sale_cost_changes;
ALTER TABLE card_sale_records DROP COLUMN source;
