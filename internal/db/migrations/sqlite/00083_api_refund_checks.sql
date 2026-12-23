-- +goose Up
-- +goose StatementBegin
-- API 卡退款回调结果：买家在聊天中发起退款后，按 (订单, 卡密组) 回调用户配置的退款 API 一次并保存结论。
-- status 取 pending/refundable/not_refundable/failed；failed 允许新的退款事件有限次重领，其余状态不再重复回调。
-- message 是退款 API 返回、准备回复给买家的文案；message_status 取 ''/sent/failed，避免重复发送。
-- event_key 是触发本次回调的退款卡片消息 ID；同一卡片重复推送不再回调，新的退款申请（不同消息 ID）会重新回调。
-- claimed_at 是最近一次领取的 Unix 秒，与 event_key 一起作为领取凭证，迟到的旧回调不会写到新的领取上。
-- error_reason 只保存固定失败类别，不保存响应正文、请求模板或密钥；时间列均为 Unix 秒。
CREATE TABLE IF NOT EXISTS api_refund_checks (
    order_id        TEXT NOT NULL,
    card_id         INTEGER NOT NULL,
    user_id         INTEGER NOT NULL,
    cookie_id       TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'pending',
    message         TEXT NOT NULL DEFAULT '',
    message_status  TEXT NOT NULL DEFAULT '',
    http_status     INTEGER NOT NULL DEFAULT 0,
    error_reason    TEXT NOT NULL DEFAULT '',
    event_key       TEXT NOT NULL DEFAULT '',
    attempts        INTEGER NOT NULL DEFAULT 1,
    claimed_at      INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL DEFAULT 0,
    updated_at      INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (order_id, card_id),
    FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_api_refund_checks_user_order ON api_refund_checks(user_id, order_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS api_refund_checks;
-- +goose StatementEnd
