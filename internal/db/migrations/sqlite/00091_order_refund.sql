-- +goose Up
-- has_refund=1 表示平台明确标注该订单交易成功后发生过退款；refunded_cents 是已退金额（分），has_refund=1 且为 0 表示平台没有给出金额。
ALTER TABLE orders ADD COLUMN has_refund INTEGER NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN refunded_cents INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE orders DROP COLUMN refunded_cents;
ALTER TABLE orders DROP COLUMN has_refund;
