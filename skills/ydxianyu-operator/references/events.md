# Agent 事件

## 配置

1. 生成至少 16 个字符的随机密钥。
2. 在 Agent 所在机器启动接收脚本（需要 Python 3 和 `ydxianyu-cli`）：

```bash
export YDXIANYU_EVENT_SECRET='<密钥>'
export YDXIANYU_AGENT_COMMAND='claude -p'   # 事件说明会作为最后一个参数追加
python3 scripts/event_receiver.py --listen 127.0.0.1:8787
```

3. 管理页“通知设置”新建“Agent 事件”渠道，填接收地址与同一密钥，绑定账号并选择事件。

接收脚本默认只监听本机地址 `127.0.0.1:8787`（可用 `--listen` 修改，不建议对外监听）。跨机器部署请放在带 TLS 的反向代理或隧道后面。
headless Agent 需要预先授权它运行 `ydxianyu-cli`；写操作权限由访问令牌控制。

## 报文

请求头 `X-Ydxianyu-Timestamp`、`X-Ydxianyu-Signature`（对“时间戳.报文”的 HMAC-SHA256）。

```json
{"version":1,"event_id":"…","type":"order.paid_processed","occurred_at":"2026-01-01T00:00:00Z","account_id":"…","level":"info","summary":"…","ref":{"run_id":"…"}}
```

同一事件可能重复投递，按 `event_id` 去重。报文不含买家消息正文。

## 类型与建议动作

| 类型 | 建议动作 |
| --- | --- |
| `automation.needs_review` | 读 `automation issues` 与订单现状，给人工处理建议 |
| `order.refund` | 买家申请退款、订单退款中或已付款订单取消；读订单与会话后通知人工，不要代为同意退款 |
| `order.created_processed` / `order.paid_processed` / `order.reviewed_processed` / `order.review_request_processed` | 对应自动化已执行完，按需用 `automation audit` 核对结果 |
| `order.delivery_result` / `order.manual_delivery` | 核对结果，失败时升级 |
| `chat.unanswered` | 读会话后回复或升级；空内容规则造成的静默和人工介入期内不会推送 |
| `chat.manual_requested` | 通知人工，不要代答 |
| `chat.message_received` | 通常无需处理，避免与自动回复重复 |
| `account.risk_blocked` / `account.credential_expired` / `account.disabled` | 停止该账号的一切写操作，通知人工 |
| `account.offline` / `account.recovered` | 记录并汇总 |
| `publish_batch.finished` | `items batch get` 查看失败行，汇报后再决定是否重试 |
| `system.error` / `system.test` / `system.other` | 记录；错误持续时通知人工 |
