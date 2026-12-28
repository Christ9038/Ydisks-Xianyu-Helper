-- +goose Up
-- +goose StatementBegin
-- 退款提醒登记：按 (账号, 订单) 保存最近一次退款提醒，重启后仍能识别重推的旧退款消息和已提醒过的同一次退款。
-- message_keys 是已处理的退款消息 ID（JSON 数组，仅保留最近若干个）；notified_at 为 0 表示尚未提醒。
-- status_merge_until、card_merge_until 分别是随后的订单同步、退款消息视为同一次退款的截止时间，0 表示不合并。
-- pending_at 是退款提醒待补发的登记时间（暂时无法确认为卖出订单，或未能入队），0 表示没有；pending_keys 是对应的退款消息 ID。
-- card_sent_at 是最近一次提醒所对应退款消息的平台发送时间，用于与后续消息比较先后，0 表示未知。时间列均为 Unix 毫秒。
CREATE TABLE IF NOT EXISTS order_refund_notices (
    cookie_id          VARCHAR(255) NOT NULL,
    order_id           VARCHAR(255) NOT NULL,
    message_keys       TEXT NOT NULL,
    notified_at        BIGINT NOT NULL DEFAULT 0,
    status_merge_until BIGINT NOT NULL DEFAULT 0,
    card_merge_until   BIGINT NOT NULL DEFAULT 0,
    pending_at         BIGINT NOT NULL DEFAULT 0,
    pending_keys       TEXT NOT NULL,
    card_sent_at       BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (cookie_id, order_id),
    CONSTRAINT fk_order_refund_notices_cookie FOREIGN KEY (cookie_id) REFERENCES cookies(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS order_refund_notices;
-- +goose StatementEnd
