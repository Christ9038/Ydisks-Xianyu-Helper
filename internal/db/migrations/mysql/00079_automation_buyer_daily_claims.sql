-- +goose Up
-- 同一买家每日限一次：评价赠品与求评价规则开启限制时，按账号、买家、触发类型和北京时间自然日占位，order_id 为占位订单。
CREATE TABLE automation_buyer_daily_claims (
    cookie_id VARCHAR(191) NOT NULL,
    buyer_id VARCHAR(191) NOT NULL,
    trigger_type VARCHAR(64) NOT NULL,
    claim_day VARCHAR(10) NOT NULL,
    order_id VARCHAR(191) NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (cookie_id, buyer_id, trigger_type, claim_day),
    KEY idx_automation_buyer_daily_claims_day (claim_day)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE automation_buyer_daily_claims;
