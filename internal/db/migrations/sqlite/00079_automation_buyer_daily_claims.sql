-- +goose Up
-- 同一买家每日限一次：评价赠品与求评价规则开启限制时，按账号、买家、触发类型和北京时间自然日占位，order_id 为占位订单。
CREATE TABLE automation_buyer_daily_claims (
    cookie_id TEXT NOT NULL,
    buyer_id TEXT NOT NULL,
    trigger_type TEXT NOT NULL,
    claim_day TEXT NOT NULL,
    order_id TEXT NOT NULL,
    created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (cookie_id, buyer_id, trigger_type, claim_day)
);
CREATE INDEX idx_automation_buyer_daily_claims_day ON automation_buyer_daily_claims(claim_day);

-- +goose Down
DROP TABLE automation_buyer_daily_claims;
