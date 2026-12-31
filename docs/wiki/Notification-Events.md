# Notification Events

[中文](通知事件参考.zh-CN) | English

This page explains what each channel on the "Notification Settings" page needs, which events you can subscribe to, when each event fires, and how notifications are delivered and retried. For the step-by-step setup see [AI, Notifications and Operations](AI-Notifications-and-Operations).

## Event categories

A channel with no event selected under "Notification content" receives every event; once you tick events, it receives only those. Notifications go only to channels that are **bound to the account** (Account Management → Edit → notification channel binding) and **enabled**.

| UI name | Code | When it fires |
| --- | --- | --- |
| Offline | `account_offline` | The account's message connection drops, goes offline, its login credential expires, or automatic recovery fails (critical level once consecutive failures reach the limit); one notification per offline episode. |
| Recovered | `account_recovered` | The account reconnects to the Xianyu message service and is online again; the body includes when it went offline. |
| Disabled | `account_disabled` | UI description: the account was stopped because of consecutive failures, wrong account password and similar. |
| Renewal (续期通知) | `token_renewal` | Problems in Cookie/token renewal and automatic recovery; sent once when scheduled API renewal has failed 3 times in a row. |
| Risk verification | `security_verification` | Xianyu asks for a slider, face or QR-code security check, including when scheduled API renewal is answered with a security-verification redirect (sent on the first occurrence, once per 10 minutes per account; the message never contains the verification link). |
| Violation detected (违规通知) | `violation_detected` | The security center polling detects a new violation record for the account (deduplicated by violation number; one notification per violation); critical level for an in-progress punishment, warning otherwise. |
| Order-created price change | `automation_order_created` | The "order-created price change" automation task reaches a success or failure end state. |
| Paid delivery | `automation_order_paid` | The "paid delivery" automation task reaches a success or failure end state (post-payment delivery of bargain orders belongs here too). |
| Review gift | `automation_buyer_reviewed` | The "review gift" automation task reaches a success or failure end state. |
| Review request | `automation_review_missing_timeout` | The "review request" automation task reaches a success or failure end state. |
| Manual delivery result | `manual_delivery_result` | Result of a manual full delivery or manual confirm-shipment on the order page; the title reads "[Manual delivery] success/failure". |
| Manual handling required | `manual_intervention_required` | An automation stopped because the outcome is uncertain, state is missing, or it cannot safely continue, and you must check the order, or an unpaid order became `cancelled`; critical level. |
| Refund (退款通知) | `order_refund` | Sent as soon as the buyer's refund request message arrives; also sent when order sync finds that an order entered `refunding`, that a paid order became `cancelled`, or, for the first time, that a completed order has a refund (skipped if a refund on that order was already notified within 24 hours). Reports of the same refund by the refund message and by order sync are merged into one alert, whichever comes first (for up to 24 hours; a refund message without a send time is merged only within 1 hour of the order-sync alert), as are several refund messages within 30 seconds; after a withdrawal, a new request at least 30 seconds later is notified again. If the order is then cancelled, that is a new development and is notified separately. This record survives restarts, so a refund message pushed again by the platform is not notified twice. If a refund message cannot yet be confirmed as belonging to an order you sold (neither the order nor the product is synced), or the alert could not be queued, the reason is logged; the program checks once a minute and sends the alert after the order is synced as `refunding`, `cancelled` or having a refund. Critical level. |
| Human agent requested (人工客服) | `chat_manual_requested` | A buyer message matched a keyword rule with "命中后通知人工" (notify a human on match) checked, or the AI judged that a human is needed (account AI setting “AI 判断需要人工时通知我”, title “AI 判断需要人工客服”); the body includes the buyer nickname, conversation, product, and the buyer's words. At most one notification per conversation every 10 minutes; warning level. |
| New message (新消息) | `chat_message_received` | A buyer message is first stored successfully; messages from the same conversation within the one-second debounce window are merged. When `XIANYU_PUBLIC_URL` is configured, the notification includes a link to that account and conversation. |
| Unanswered message (未回复消息) | `chat_unanswered` | A buyer message got no automatic reply (including when a send-once default reply has already been used). Not sent when the message just received the item first reply, matched a reply rule configured with empty content, the conversation is in a manual takeover pause, or the Agent took it over. Delivered only to agent event channels (`chat.unanswered`). |
| Bulk listing batch (批量发布) | `publish_batch_finished` | A bulk-listing batch ends on its own. Delivered only to agent event channels (`publish_batch.finished`). |
| System error | `system_error` | UI description: background task or system-level exception. |

Notes:

- When an automation run reaches the "needs manual review" state, the notification sent is "Manual handling required"; for backward compatibility, channels that subscribed only to the matching automation category (for example "Paid delivery") receive it too.
- So that no refund alert is missed, channels subscribed to "Manual handling required" or the legacy "trade" category also receive "Refund" notifications.
- The legacy combined "trade" subscription (`delivery_result`) still works: it lets through the four automation events, "Manual delivery result", "Manual handling required" and "Refund", and editing that channel in the UI expands it into those seven. "Human agent requested" is not a trade category and must be ticked separately (a channel with no category ticked receives everything).
- The first line of every notification is "[Type] success/failure" (no suffix for events without a success/failure meaning), so a phone push preview shows the event at a glance; it is followed by the level (info/warning/critical), account, time and event details.

## Agent event types

Agent event channels subscribe to the same categories as above; the `type` field of the delivered payload is converted as follows. The channel's "Test" button sends `system.test`, and categories outside this table become `system.other`.

| Category code | Event type |
| --- | --- |
| `manual_intervention_required` | `automation.needs_review` |
| `order_refund` | `order.refund` |
| `automation_order_created` | `order.created_processed` |
| `automation_order_paid` | `order.paid_processed` |
| `automation_buyer_reviewed` | `order.reviewed_processed` |
| `automation_review_missing_timeout` | `order.review_request_processed` |
| `delivery_result` | `order.delivery_result` |
| `manual_delivery_result` | `order.manual_delivery` |
| `chat_message_received` | `chat.message_received` |
| `chat_manual_requested` | `chat.manual_requested` |
| `chat_unanswered` | `chat.unanswered` |
| `security_verification` | `account.risk_blocked` |
| `violation_detected` | `account.violation_detected` |
| `token_renewal` | `account.credential_expired` |
| `account_offline` | `account.offline` |
| `account_recovered` | `account.recovered` |
| `account_disabled` | `account.disabled` |
| `publish_batch_finished` | `publish_batch.finished` |
| `system_error` | `system.error` |

## Channel types and fields

| Channel | Required | Optional |
| --- | --- | --- |
| Bark | Device Key | Bark server (leave empty for the official `https://api.day.app`), title (defaults to the first line of the notification), sound (default `default`), group (default `xianyu`) |
| DingTalk bot | Webhook URL | signing secret (generated when "sign" is ticked, starts with `SEC`) |
| Feishu bot | one of two connection methods: "Webhook link" needs a Webhook URL; "QR authorization" needs only a Feishu scan, no keys | for the Webhook method, the signature secret (generated when "signature verification" is chosen) |
| WeCom bot | Webhook URL | — |
| Telegram | Bot Token, Chat ID (`-100…` for groups, your user ID for private chat) | — |
| Email | recipient address; sender is the system SMTP, or turn on "use separate SMTP" and fill in a complete set | in separate-SMTP mode: SMTP server, port (default 587), login, password/app password and sender address are all required; sender display name is optional; STARTTLS and SSL/TLS direct are mutually exclusive |
| Custom webhook | Webhook URL | method (default POST), headers (JSON) |
| Agent event (Agent 事件) | receiver URL, signing secret of at least 16 characters | — (signed JSON events, see [AI Agent access](AI-Agent-CLI)) |

Three more points:

- DingTalk receives a Markdown message, with timestamp and signature added when a signing secret is set; Feishu receives a text message: the Webhook method signs it when a secret is set, and with QR authorization the automatically created app bot sends it to the authorizing user as a direct message; WeCom and Telegram receive text messages. Telegram always goes through `api.telegram.org`.
- A custom webhook receives a JSON body: `{"message": "...", "timestamp": "2026-01-02 15:04:05", "source": "xianyu-auto-reply"}`, always with `Content-Type: application/json` (the "headers" field can add or override headers); a status below 300 counts as success and 300+ as failure, and the response body is not inspected.
- For the other HTTP channels (Bark, DingTalk, Feishu, WeCom, Telegram) the status must be below 300 and, if the response is JSON, it must not carry a failure marker (`errcode` or `StatusCode` non-zero, `code` neither 0 nor 200, or `ok` equal to `false`); otherwise the send counts as failed.

After saving a channel, verify it with the "Test" button on the channel row. It sends a fixed test message straight to that channel, independent of event subscriptions and account bindings.

## Email and SMTP

- The system SMTP is saved by an administrator in "SMTP mail settings" at the bottom of the Notification Settings page (visible to administrators only) and is inherited in full by email channels by default; with "use separate SMTP" on, that channel uses only its own complete set, and the two sets are never mixed.
- When saving the system SMTP, server, login and password/authorization code must be filled in together (a saved password need not be re-entered) and anything missing is listed above the button; clearing everything removes the configuration. The channel dialog shows next to Save when a required field is missing or an address does not start with `http://` or `https://`.
- Sending needs at least an SMTP server, a login and a recipient; if no sender address is set, the login address is used as the sender. QQ Mail needs an authorization code, not the login password.
- STARTTLS is on by default (typical for port 587); ticking "SSL/TLS direct" (typical for port 465) switches to direct TLS, and the two options are mutually exclusive. If STARTTLS is required but the server does not support it, the send fails.
- Authentication prefers `PLAIN`; when the server offers only `LOGIN`, `LOGIN` is used automatically.
- With SendCloud, enter `API_USER` as the SMTP login and the matching `API_KEY` as the password; the sender address is entered separately.
- The subject is always "闲鱼自动发货通知" and the body is plain text, and carries `Date` and `Message-ID` headers.

## Delivery, retries and "uncertain" notifications

Business notifications are first written to the database outbox, then every 2 seconds a background worker claims a batch (up to 20) for each idle channel and sends it, so order and account handling never wait for the external network.

- Each channel sends independently and in parallel, one message at a time within a channel; a slow or failing channel does not affect the others.
- A failed send is retried at intervals starting at 5 seconds and doubling each time (capped at 640 seconds); if the 10th attempt still fails the message is marked failed (`dead`) and is not retried.
- Automation end-state notifications use "run ID + end state" as an idempotency key, so the same end state is never queued twice.
- When the external channel accepted the message but the local confirmation write failed, the notification is quarantined as *uncertain* and is **not re-sent automatically**, to avoid duplicate pushes. Administrators can list them through the admin API, see [Admin API](Admin-API).
- Creating a channel alone does not make an account use it: automation result notifications also require the account to be bound to the channel and the channel's event filter to include the matching category.

Webhook and bot tokens are usually equivalent to passwords; keep them out of screenshots, issues and chat logs.
