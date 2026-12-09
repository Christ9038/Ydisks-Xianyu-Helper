-- +goose Up
-- 卡密组单位成本（分）；0 表示未设置。只用于成本与毛利统计，不参与发货。
ALTER TABLE cards ADD COLUMN unit_cost_cents INTEGER NOT NULL DEFAULT 0;
-- 售出时卡密组单位成本的快照（分）；之后修改成本不影响历史记录，升级前的记录为 0。
ALTER TABLE card_sale_records ADD COLUMN cost_cents INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE card_sale_records DROP COLUMN cost_cents;
ALTER TABLE cards DROP COLUMN unit_cost_cents;
