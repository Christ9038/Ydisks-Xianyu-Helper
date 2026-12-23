-- +goose Up
-- 独立保留“付款发货已产生过外部动作”的订单/账号事实；无外键，不随规则物理删除级联，不保存载荷及秘密。
-- 自动入口（兜底扫描、催发货、重复付款推送）以它为准拒绝二次发货，人工完整发货不受影响。
CREATE TABLE order_paid_deliveries (
    order_id VARCHAR(255) NOT NULL,
    cookie_id VARCHAR(255) NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY(order_id, cookie_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- 回填仍保留的历史付款运行：已成功、待人工核对，或已经发送、推进游标、保存凭证、动作在途的运行都视为已发货。
INSERT INTO order_paid_deliveries(order_id, cookie_id)
SELECT DISTINCT order_id, cookie_id FROM automation_runs
WHERE trigger_type='order_paid' AND order_id<>'' AND cookie_id<>''
  AND (status IN ('success','needs_review') OR sent_count>0 OR action_cursor>0
       OR action_started<>0 OR delivery_proof<>'');

-- +goose Down
DROP TABLE order_paid_deliveries;
