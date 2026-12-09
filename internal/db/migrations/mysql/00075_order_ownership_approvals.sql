-- +goose Up
-- 错绑订单的人工改挂确认（#159）：用户确认订单应归属同一管理员下的另一个账号后，只记录确认；
-- 目标账号下一次已售同步由平台卖家会话返回该订单时才执行迁移。expected_* 是确认时的旧归属与订单版本，
-- 不一致即视为确认失效；approved_at 为 Unix 秒。表中不保存凭证、收货信息或发货卡密。
-- 不对 orders 建外键（避免新增受 MySQL 级联缺陷影响的链路）；删除账号时 deleteCookieTx 显式删除相关确认。
CREATE TABLE order_ownership_approvals (
    order_id VARCHAR(255) PRIMARY KEY,
    user_id BIGINT NOT NULL,
    target_cookie_id VARCHAR(255) NOT NULL,
    expected_cookie_id VARCHAR(255) NOT NULL,
    expected_version INTEGER NOT NULL,
    approved_at BIGINT NOT NULL,
    CONSTRAINT fk_order_ownership_approvals_target FOREIGN KEY (target_cookie_id) REFERENCES cookies(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE INDEX idx_order_ownership_approvals_target ON order_ownership_approvals(target_cookie_id);

-- 区分同步自动恢复（sold_sync）与人工确认后的迁移（manual_approved）；历史审计均为自动恢复。
ALTER TABLE order_ownership_repairs ADD COLUMN repair_kind VARCHAR(32) NOT NULL DEFAULT 'sold_sync';

-- +goose Down
ALTER TABLE order_ownership_repairs DROP COLUMN repair_kind;
DROP TABLE order_ownership_approvals;
