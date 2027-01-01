# 管理 API

## 会话接管（入站管理 API）

产品内示例入口：**外部 API 管理 → 会话接管 API 文档**。查询复用 `GET /api/v1/chat/sessions?account_id=example-account`（`chat:read`），在原本地分页会话摘要的 `handoff` 中返回 `paused`、`explicit`、`scope`、`resume_at`（Unix 秒）和不透明 `version`；不增加专门 GET，不使用消息查询刷新门禁，不传 `refresh=1`，不会新增 MTOP 请求。必须按真实 `account_id + chat_id` 匹配；`handoff` 缺失表示运行时不可用。

明确转人工和交回 AI 复用 `PUT /api/v1/chat/sessions/handoff`（`chat:takeover`），请求分别为 `{"account_id":"example-account","chat_id":"example-chat","mode":"human","version":"从查询原样取得"}` 和 `{"account_id":"example-account","chat_id":"example-chat","mode":"ai","version":"从最新响应原样取得"}`。两者均返回 `{"session":{...原会话摘要,"handoff":{"paused":true,"explicit":true,"scope":"all","resume_at":0,"version":"新版本"}}}`，交回后 `paused/explicit=false`、`scope=""`。完整可执行 JSON 示例在产品文档面板。

沿用登录 Cookie 或 Bearer 令牌，只允许当前属主账号下的可见会话；重复 chat_id 不跨账号共享门禁。转人工暂停该会话全部自动回复，沿用账号暂停分钟数；0 只关闭自动触发，显式操作仍生效并显示“手动恢复”，到用户交回或账号运行时重建结束。状态只存内存，服务重启清除。交回只清除本会话人工门禁，不开启未配置或禁用的 Agent，不清除其他账号/安全暂停，不改变优先级，不发送或重放。未暂停不保证一定回复。

尚未提交的轮次按原合同取消；已提交且不可中断的发送可能完成。请求建议等待最多 30 秒，超时或客户端取消不表示服务器未执行，应重新读取确认，不自动反向操作。400 参数无效、401 未认证、403 越权或缺少 scope、404 本账号会话不存在、409 版本变化或同时接管的会话过多（`handoff_capacity_reached`，需先交回部分会话）、503 运行时不可用、500 本地读取失败；错误沿用统一 `error` 信封。409 必须读取新版本并由用户明确重试。此入站控制接口与现有 Agent 工作流协议方向不同，不替代其文档。

[English](Admin-API) | 中文

这些接口**没有对应的后台页面**，面向运维人员和脚本。唯一的契约来源是 `api/openapi.yaml`；调用前需要先通过 `POST /api/v1/session/login` 登录并携带会话 Cookie（`cookieAuth`），错误统一使用标准错误响应。未登录返回 401；除“只含调用者自己的渠道”的通知列表外，下表接口都要求管理员，非管理员返回 403。

| 接口 | 方法 | 作用 |
| --- | --- | --- |
| `/api/v1/admin/stats` | GET | 汇总数：`total_users`、`total_cookies` / `active_cookies`（`active_cookies` 为未被停用的账号数）、`total_cards`（卡密组）、`total_keywords`、`total_orders`（不含已删除订单）。 |
| `/api/v1/admin/users` | GET | 用户列表（按 `id` 升序）：`id`、`username`、`email`、`is_active`、`is_admin`、`created_at`、`cookie_count`。 |
| `/api/v1/admin/users/{user_id}` | DELETE | 删除用户。`user_id` 不是整数或删除当前登录用户都会返回 400；删除前会先停止该用户名下所有账号的运行实例，任一账号停止失败则返回 500 且不删除。 |
| `/api/v1/admin/cookies` | GET | 跨用户的账号摘要（按 `created_at` 倒序）：`id`、`user_id`、`remark`、`owner`（所属用户名）、`enabled`、`created_at`，**不会返回 Cookie 或 Token 内容**；没有账号时响应为 `null`。 |
| `/api/v1/admin/tasks` | GET | 当前服务进程记录的后台任务（按开始时间倒序；`limit` 可选，1–128，默认 128，超出范围返回 400）：`id`（进程内标识，不是数据库主键）、`name`、`state`（`running` / `succeeded` / `failed` / `canceled` / `timed_out`）、`started_at`，以及可能缺省的 `finished_at`、`deadline_at`。只保存名称、时间和状态，历史有上限，服务重启后清空。 |
| `/api/v1/admin/notifications/outbox/uncertain` | GET | 全部用户被隔离为“不确定”的通知，按 `uncertain_at` 倒序：`total` 与 `items`（`id`、`channel_id`、`owner_user_id`、`event_type`、`attempt_count`、`uncertain_at`（Unix 秒）、`has_error`），不暴露正文和错误文本。可选 `limit`（`api/openapi.yaml` 未声明），默认 50，小于 1 或大于 100 时按 20 处理。 |
| `/api/v1/notifications/outbox/uncertain` | GET | 同一份列表，但任何已登录用户都可调用，只包含调用者自己渠道的记录，且不含 `owner_user_id`；`limit` 默认 20，范围规则同上。 |
| `/api/v1/admin/password` | POST | 修改当前管理员的密码，请求体 `current_password`、`new_password`（至少 8 个字符，否则 400）；当前密码错误返回 401。成功后清除会话 Cookie，响应 `requires_relogin: true`，需重新登录。（后台页面使用 `/api/v1/session/password` 与 `/api/v1/session/credentials`。） |

说明：

- “不确定”通知表示外部服务大概率已收到，但本地确认失败。它们不会自动重发，请先到目标渠道核对再决定，见[通知事件参考](通知事件参考.zh-CN)。
- 任务接口可与[运行日志](运行日志.zh-CN)配合，判断后台任务是否卡住。

相关：[配置参考](配置参考.zh-CN)、[系统与AI](系统设置.zh-CN)。

## 外部 API 访问令牌

控制台主导航新增独立的「API 管理」页面。令牌代表当前 Ydisks 用户，不包含闲鱼 Cookie，也不会获得管理员权限。

- `GET /api/v1/access-tokens`：读取当前用户已签发令牌的摘要。
- `POST /api/v1/access-tokens` 签发令牌。请求字段为 `name`、`scopes` 和可选的 `expires_in_days`（默认 90 天，范围 1–365 天）、`write_limit_per_hour`（每小时写请求预算，范围 1–3600，传 0 或省略时默认 60）。签发不限预算的令牌时，将 `unlimited_writes` 设为 `true`，并省略 `write_limit_per_hour` 或将其设为 0。
- `DELETE /api/v1/access-tokens/{token_id}`：撤销当前用户拥有的令牌。撤销后，新请求立即失效。
- `GET /api/v1/access-tokens/{token_id}/audit`：读取某令牌最近 200 条写请求记录（保留 30 天）。
- `GET /api/v1/token-info`：携带 Bearer 令牌调用，返回该令牌的前缀、权限和写预算，不要求任何 scope。
- 明文令牌只在签发响应中返回一次；服务端只保存 SHA-256 摘要。列表不返回明文或摘要。

调用时使用标准 Bearer 请求头：

```http
Authorization: Bearer ydk_live_…
```

所有令牌的写请求均纳入审计。使用有限预算的令牌超出每小时额度时，返回 429 与 `Retry-After`。令牌响应中的 `write_limit_per_hour` 为 0 表示不限。命令行接入见[AI Agent 接入](AI-Agent-CLI.zh-CN)。

### 快速调用示例

先在控制台「API 管理」页面签发令牌，并只把明文保存在调用方的 Secret 管理位置：

```bash
export YDISKS_BASE_URL="https://your-ydisks-host"
export YDISKS_API_TOKEN="ydk_live_..."
export COOKIE_ID="your-account-id"

# 读取当前用户的账号摘要
curl -fsS "$YDISKS_BASE_URL/api/v1/accounts/details" -H "Authorization: Bearer $YDISKS_API_TOKEN"

# 查询账号会话；refresh=1 会调用现有平台联系人刷新链路
curl -fsS "$YDISKS_BASE_URL/api/v1/chat/sessions?account_id=$COOKIE_ID&refresh=1" -H "Authorization: Bearer $YDISKS_API_TOKEN"

# 下架一个商品；这是平台状态变更，不是本地删除
curl -fsS -X POST "$YDISKS_BASE_URL/api/v1/items/$COOKIE_ID/your-item-id/unpublish" -H "Authorization: Bearer $YDISKS_API_TOKEN"
```

配置现有外部 Agent 回复（需要 `replies:manage`）：

```bash
curl -fsS -X PUT "$YDISKS_BASE_URL/api/v1/agent-replies/$COOKIE_ID" -H "Authorization: Bearer $YDISKS_API_TOKEN" -H "Content-Type: application/json" -d '{"enabled":true,"endpoint_url":"https://agent.example.com/xianyu","request_timeout_seconds":10,"max_session_seconds":60,"order_context_enabled":true,"token":{"action":"replace","value":"AGENT_ENDPOINT_TOKEN"}}'
```

保存前应先用 `POST /api/v1/agent-replies/{cookie_id}/test` 测试 Agent 地址和协议响应。上面的 `AGENT_ENDPOINT_TOKEN` 是你自己的 Agent 服务访问令牌，不是 Ydisks API 令牌。

令牌管理接口只接受浏览器登录 Cookie，不接受 Bearer Token。修改登录密码不会吊销已签发的令牌，怀疑泄露时请逐个吊销。登录、初始化、会话验证/退出、密码和账号凭据接口也拒绝 Bearer Token。

### 权限范围

| Scope | 能力 |
| --- | --- |
| `accounts:read` | 读取当前用户的账号 ID、非敏感摘要和单账号详情；不返回 Cookie 或登录密码。 |
| `items:read` | 读取商品、同步商品列表、读取平台库存、请求发布类目候选、读取批量发布结果。同步与库存读取会请求闲鱼。 |
| `items:publish` | 单商品发布、批量发布预检/启动、取消批次和重试失败行。批量里的远程图片 URL 由服务端下载，出站范围遵循“限制出站请求只能访问公网”开关（默认关闭）；把该权限交给不可信方时建议开启。 |
| `items:unpublish` | 将当前用户拥有的商品从闲鱼平台下架；不删除平台商品或本地记录。 |
| `orders:read` | 读取订单列表和详情，**包含订单已有的收件人姓名、电话和地址**；已发卡密接口需要 `cards:read`。 |
| `orders:ship` | 仅用于 `POST /api/v1/orders/{order_id}/confirm-shipment`：内容已交付买家后登记确认发货。**助手无法核实内容是否已送达，由调用方保证。** 不含手动发货、改价和删除订单。 |
| `chat:read` | 读取聊天会话、消息正文、商品上下文、快捷回复和买家备注。**消息正文包含已发给买家的卡密和发货内容。** |
| `chat:send` | 通过现有聊天应用发送普通文本消息。 |
| `chat:takeover` | 仅修改人工回复后的暂停时长和范围，不允许写入账号凭据或 Cookie。 |
| `replies:manage` | 管理 AI/商品 AI 设置、关键词、商品首次回复、默认回复和外部 Agent 回复配置。 |
| `automation:read` | 读取自动化规则、异常、自动化审计事件、账号任务设置和运行记录。 |
| `automation:manage` | 管理自动化规则和发货模板，更新/手动触发现有账号任务，处理待处理运行和任务。 |
| `cards:read` | 读取卡密组列表、详情、售出记录和订单已发卡密，**包含发货文本与卡密明文**；不含 API 卡请求配置。 |
| `cards:manage` | 创建、修改和删除卡密组，向 `data` 卡密组追加库存。不能创建、修改或删除 `api` 类型卡密组；写入须带 `enabled`，改库存须带 `expected_data_content`，且不能改变 `data` 卡的类型、不能提交 `api_config`；更新时省略说明和延时沿用原值。 |
| `library:read` | 读取资源库图片列表和商品模板。 |
| `library:manage` | 上传资源库图片，创建、修改和删除商品模板（写入须带完整的 `automation`），按模板生成发布预检。模板中的自动发货（含确认发货）、赠品和求评价消息会在发布后生效。 |
| `accounts:manage` | 读取和修改账号的 `auto_confirm`（自动发货总开关）、`auto_consign`（自动确认发货）、自动化处理暂停时长、备注和启停状态。不能读写 Cookie、登录密码或其他账号设置。 |
| `items:manage` | 修改闲鱼商品库存、替换商品图片、管理本地多规格开关。多数量发货标记接口已弃用：发货始终按购买数量执行，不读取该标记。 |
| `chat:manage` | 保存买家备注，新增和删除快捷回复；不能向买家发消息。 |
| `analytics:read` | 读取仪表盘、销售与订单统计、有效订单明细。 |
| `notifications:read` | 读取账号与通知渠道的绑定摘要，不含渠道地址和密钥。 |

**升级提示**：已签发的令牌会随权限范围扩展自动获得新能力，无需重新签发：`cards:read` 可读取全部售出记录和订单已发卡密（明文，含买家 ID），`cards:manage` 可追加库存，`items:read` 可读取平台库存（会请求闲鱼）。请复核现有令牌，撤销不再需要的。

授权由 HTTP 方法和路径共同决定。未明确加入白名单的接口即使属于同一用户，也会返回 403。浏览器 Cookie 会话行为不变。API 令牌不能调用管理员接口、账号登录/凭据更新、账号综合设置（`/accounts/{cid}/settings`、长登录）、系统设置与代理、卡密的批量导入/导出与 API 请求编辑器、订单刷新/手动发货/改价/补发赠品/归属审批、聊天发图/商品卡片/已读/删除会话、资源库图片原图与删除、资源库表格导入、批次删除、商品本地修改与删除、通知渠道与绑定修改或令牌管理接口。已经通过聊天发出的卡密仍可用 `chat:read` 从消息记录读到；`automation:manage` 虽没有直接的发货与改价接口，但能通过自动化规则和异常处理间接触发发卡、确认发货和改价；`accounts:manage` 能开关自动发货和启停账号。

### 账号详情与账号任务

- `GET /api/v1/accounts/{cid}`：读取当前用户拥有的单账号非敏感详情。
- `GET/PUT /api/v1/account-tasks/{cid}`：读取/更新现有账号任务设置。
- `GET /api/v1/account-tasks/{cid}/runs`：读取账号任务运行记录。
- `POST /api/v1/account-tasks/{cid}/run`：手动触发现有自动擦亮/自动评价任务；任务在后台执行，立即返回 `summary.in_progress=true`，用 `GET .../runs` 的 `manual_tasks` 查询结果，擦亮结果另见运行记录的 `status`、`error_message`；这不是商品定时上架。

### 商品发布与下架

- 单商品发布和批量发布复用现有 `POST /api/v1/items/publish`、`POST /api/v1/items/publish-batches/preview`、`POST /api/v1/items/publish-batches`。
- 批次可读取状态和结果、取消或重试失败行。批量预检使用 `multipart/form-data`，具体字段以 `api/openapi.yaml` 为准。
- 当前没有专门的延迟/定时商品发布接口或调度 Owner。本次不新建第二套发布队列；批量发布仍由现有预检、启动和批次管理链路执行。
- 平台下架使用独立的 `POST /api/v1/items/{cookie_id}/{item_id}/unpublish` 和 `items:unpublish` 权限。它只在闲鱼平台下架商品，不删除平台商品或本地商品记录；现有 `DELETE /api/v1/items/{cookie_id}/{item_id}` 仍只删除本地记录。
- **请求频率**：每次下架调用只对一个商品发出一次平台请求，没有批量形式，也没有备用接口。请求与其他平台调用一样经过账号级节流器（同一账号请求起点间隔至少 2 秒并附加随机抖动），因此循环调用会被拉慢但不会被禁止。请不要循环下架：收到 `502` 或平台要求安全验证后必须停止后续请求，先刷新商品状态确认，不要自动重试。
- 下架接口一次处理一个商品；当前没有批量下架端点，外部调用方如需批量处理，应逐个调用并逐项核对结果。
- 下架协议依据公开 PC 商品详情页抓包资料接入，但尚未使用真实账号完成外部验收；本地 Mock 测试不能证明真实平台已下架。本任务没有执行生产下架或发布操作。

### AI 客服与 Agent 回复

- `GET/PUT /api/v1/settings/network-access`（管理员会话）：读取/保存桌面版“允许局域网访问”开关。响应含 `configurable`、`allow_lan_access`、`listen_addr`、`restart_required`；部署不支持切换时保存返回 `409`。通用系统设置接口不读写该键。
- `GET/PUT /api/v1/settings/ai-reply/{cookie_id}`：读取/更新账号 AI 回复配置。
- `GET/PUT /api/v1/agent-replies/{cookie_id}`：读取/更新账号外部 Agent 回复配置；配置另含 `protocol`（`v1` 默认、`openai`、`anthropic`、`dify`、`fastgpt`；后两者的 `endpoint_url` 是用户自定义的平台地址，令牌是应用 API Key）、`model` 与 `system_prompt`（写入时省略表示保留已存值）。`POST /api/v1/settings/ai-models` 与 `/ai-test` 可选携带 `protocol`（`openai`/`anthropic`，缺省取已保存的 `ai_api_protocol`），测试请求可携带 `protocol` 与 `model`。API 地址为空或格式错误、未选择模型时这两个接口返回 `400` 并附原因；调用 AI 服务失败时返回 `502` 并附原因；本地设置读取或审计写入失败时返回 `500`。
- `POST /api/v1/agent-replies/{cookie_id}/test`：按提交的地址和令牌草稿测试 Agent 连接。令牌写入支持 `retain`、`replace`、`clear`；读取响应只返回 `token_configured`，不会返回令牌明文。
- 商品分组（仅登录会话，不接受访问令牌）：`GET/POST /api/v1/item-groups`、`PUT/DELETE /api/v1/item-groups/{group_id}`、`PUT /api/v1/item-groups/{group_id}/name`、`PUT /api/v1/items/{cookie_id}/{item_id}/group`、`PUT /api/v1/items/group/batch`。只能访问当前用户的分组与账号，读取响应只返回 `token_configured`。
- 现有回复优先级和 Agent 协议见[自动化发货与回复](自动化发货与回复.zh-CN)。本次只通过 API 暴露现有 AI/关键词/Agent 能力，不创建第二套回复 Worker。

### 交付后确认发货

- `POST /api/v1/orders/{order_id}/confirm-shipment`（`orders:ship`，无请求体）：外部系统把内容交付给买家后调用。成功返回 `202` 和 `{"order_id":"…","status":"queued"}`，只表示已登记；稍后用 `GET /api/v1/orders/{order_id}`（需要 `orders:read`）查看订单是否已发货。重复调用不会重复确认。
- 订单不存在或不属于当前用户时返回 `404`。条件不满足时返回 `409`，错误码为：`order_already_shipped`（已发货或已完成）、`order_not_pending_shipment`（不是已付款待发货）、`order_amount_invalid`（成交金额缺失或不大于 0）、`bargain_not_ready`（砍价订单未到待发货阶段）、`auto_consign_disabled`（账号未开启自动确认发货）、`account_disabled`（账号已停用）、`shipment_needs_review`（上次确认的结果无法确定，请先在自动化异常中核对）。
- 配套的规则设置和执行条件见[自动化发货与回复](自动化发货与回复.zh-CN)。

```bash
curl -fsS -X POST "$YDISKS_BASE_URL/api/v1/orders/your-order-id/confirm-shipment" -H "Authorization: Bearer $YDISKS_API_TOKEN"
```

### 消息查询、发送与人工接管

- `GET /api/v1/chat/sessions?account_id={cookie_id}`：读取账号会话；需要刷新平台联系人时可传 `refresh=1`。
- `GET /api/v1/chat/messages?account_id={cookie_id}&chat_id={chat_id}`：读取消息历史。
- `POST /api/v1/chat/messages`：发送文本消息，请求至少包含 `account_id`、`chat_id`、`peer_user_id`、`text`。该接口走普通外发路径，会沿用现有人工消息识别；当账号设置了人工接管暂停时，可能暂停 AI/Agent 自动回复。
- `PUT /api/v1/chat/manual-takeover/{cookie_id}`：只更新人工介入暂停设置，字段为 `manual_takeover_minutes`（0–1440）、`manual_takeover_scope`（`ai` 或 `all`）和 `reply_merge_seconds`（买家消息合并等待秒数，1–10）。
- `chat:read` 提供 HTTP 会话/消息查询，不开放 WebSocket 实时订阅。外部调用方应按需查询，不要高频刷新平台历史。
- 外部机器人自动回复应配置现有 Agent 回复接口（`agent-replies`）并遵循既有 Agent 协议；不要把 `chat:send` 当作自动回复发送端，否则会被人工外发识别。

### 自动化审计边界

`GET /api/v1/automation-audit-events` 返回现有自动化规则行为审计摘要，不含消息正文、卡密正文或凭证。聊天消息历史可用于核对已保存的收发消息；当前没有单独的逐条 AI/Agent 回复来源审计接口，不能把自动化规则审计误认为完整的 AI 回复审计。

### 安全与验收边界

- 所有资源操作仍按当前令牌所属用户进行账号归属校验；未授权的路径/方法默认拒绝。
- `orders:read` 会返回订单 DTO 中已有的收件人姓名、电话和地址，签发该权限前应确认外部系统确有读取这些个人信息的必要。
- 下架真实平台结果仍待真实账号验收；不得以本地 Mock PASS 代替平台验收。
### 替换商品图片

`PUT /api/v1/items/{cookie_id}/{item_id}/images` 接收 1–9 个 multipart `images` 文件，每张最多 10 MiB。按上传顺序替换原商品的整组图片，首张设为封面。账号必须属于当前用户，访问令牌需要 `items:manage`。

助手顺序上传图片，读取最新可编辑快照，再提交一次编辑。需要在闲鱼 App 编辑的商品类目返回 422。编辑结果待确认时，先在闲鱼查看原商品，再决定是否重新提交。
