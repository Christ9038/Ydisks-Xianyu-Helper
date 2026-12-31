-- +goose Up
-- has_refund=1 表示平台明确标注该订单交易成功后发生过退款；refunded_cents 是已退金额（分），has_refund=1 且为 0 表示平台没有给出金额；
-- cancelled_by_user=1 表示当前“已取消”由用户手动修改，而不是订单同步写入。
ALTER TABLE orders ADD COLUMN has_refund INTEGER NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN refunded_cents INTEGER NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN cancelled_by_user INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE orders DROP COLUMN cancelled_by_user;
ALTER TABLE orders DROP COLUMN refunded_cents;
ALTER TABLE orders DROP COLUMN has_refund;
