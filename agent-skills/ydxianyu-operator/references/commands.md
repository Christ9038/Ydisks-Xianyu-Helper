# 命令清单

`ydxianyu-cli help` 的输出是权威来源。`*` 表示需要 `--yes`；方括号内是需要的权限。

```text
ydxianyu-cli：Ydisks 闲鱼助手管理命令行

配置: YDXIANYU_URL、YDXIANYU_TOKEN 环境变量，或 auth login [--url 地址] < 令牌文件
全局: --format json|table  --url 地址  --yes（确认危险操作）
退出码: 0 成功，1 失败，2 用法错误，3 需要 --yes，4 风控或登录失效（必须停止）

命令（* 表示需要 --yes）:
  auth login                                从标准输入保存访问令牌
  events verify --timestamp T --signature S  校验事件签名（报文走标准输入）
  api <METHOD> <path> [--file body.json]    直接调用管理 API（非 GET 需要 --yes）
  auth status
      查看当前令牌的前缀、权限和写预算 [任意]
  accounts list
      账号列表 [accounts:read]
  accounts status
      账号在线状态 [accounts:read]
  accounts get <cid>
      单个账号摘要 [accounts:read]
  orders list [--cookie_id] [--status] [--search] [--page] [--page_size]
      订单分页列表 [orders:read]
  orders get <order_id>
      订单详情 [orders:read]
  chat sessions [--account_id] [--cursor] [--stored_cursor] [--limit]
      会话列表（需要 --account_id） [chat:read]
  chat messages [--account_id] [--chat_id] [--cursor] [--before_id] [--limit]
      会话消息（需要 --account_id --chat_id） [chat:read]
* chat send --account_id --chat_id --peer_user_id --text [--item_id]
      向买家发送一条文字消息 [chat:send]
  chat takeover <cookie_id> [--minutes] [--scope] [--merge_seconds]
      调整账号级人工介入暂停设置 [chat:takeover]
  items list [--cookie_id]
      本地商品列表 [items:read]
  items get <cookie_id> <item_id>
      商品详情 [items:read]
* items publish
      发布单个商品（--field k=v --attach images=文件） [items:publish]
* items unpublish <cookie_id> <item_id>
      平台下架一个商品 [items:unpublish]
  items category --cookie_id --keyword
      推荐发布类目（会请求一次闲鱼） [items:read]
  items batch preview
      上传表格预览批量铺货（--attach file=表格） [items:publish]
* items batch start --file F
      启动已预览的批次 [items:publish]
  items batch list [--limit]
      批次列表 [items:read]
  items batch get <batch_id>
      批次进度 [items:read]
* items batch cancel <batch_id>
      取消批次 [items:publish]
* items batch retry-failed <batch_id>
      重试批次失败行 [items:publish]
  items ai-settings get <cookie_id> <item_id>
      读取商品 AI 设置 [replies:manage]
  items ai-settings set <cookie_id> <item_id> --file F
      保存商品 AI 设置 [replies:manage]
  replies keywords list <cid>
      关键词规则列表 [replies:manage]
  replies keywords add <cid> --file F
      新增关键词规则 [replies:manage]
  replies keywords update <cid> <id> --file F
      修改关键词规则 [replies:manage]
* replies keywords delete <cid> <id>
      删除关键词规则 [replies:manage]
  replies greetings list [--cookie_id]
      商品首次回复列表 [replies:manage]
  replies greetings add --file F
      新增商品首次回复 [replies:manage]
  replies greetings update <id> --file F
      修改商品首次回复 [replies:manage]
* replies greetings delete <id>
      删除商品首次回复 [replies:manage]
  replies default get <cid>
      读取默认回复 [replies:manage]
  replies default set <cid> --file F
      保存默认回复 [replies:manage]
  automation issues
      待处理的自动化异常 [automation:read]
  automation audit [--cookie_id] [--status] [--trigger_type] [--run_id] [--search] [--page] [--page_size]
      自动化审计记录 [automation:read]
* automation resolve run <run_id> [--file F]
      处理一条异常运行 [automation:manage]
* automation resolve task <task_id> [--file F]
      处理一条待定任务 [automation:manage]
  automation rules list [--page] [--page_size] [--cookie_id] [--trigger_type] [--enabled] [--search]
      自动化规则列表 [automation:read]
  automation rules create --file F
      新建自动化规则 [automation:manage]
  automation rules update <rule_id> --file F
      修改自动化规则 [automation:manage]
* automation rules delete <rule_id>
      删除自动化规则 [automation:manage]
  automation templates list
      发货模板列表 [automation:read]
  automation templates get <template_id>
      发货模板详情 [automation:read]
  automation templates create --file F
      新建发货模板 [automation:manage]
  automation templates update <template_id> --file F
      修改发货模板 [automation:manage]
* automation templates delete <template_id>
      删除发货模板 [automation:manage]
  automation tasks get <cid>
      账号任务设置 [automation:read]
  automation tasks set <cid> --file F
      保存账号任务设置 [automation:manage]
  automation tasks runs <cid>
      账号任务运行记录 [automation:read]
* automation tasks run <cid> --task_type
      立即执行评价或擦亮（会请求闲鱼；--task_type auto_rate|auto_polish） [automation:manage]
```

默认输出服务端原始 JSON；加 `--format table` 便于阅读。`--file -` 从标准输入读 JSON。

## 请求体示例

字段的完整定义以仓库 `api/openapi.yaml` 为准。修改类接口通常需要完整对象：先读取现状，改动后整体提交。

发送消息：

```bash
ydxianyu-cli chat send --account_id A --chat_id C --peer_user_id U --text '您好，在的。'
```

新增关键词规则：

```bash
ydxianyu-cli replies keywords add <账号> --file - <<'JSON'
{"keyword":"发货","expressions":["发货","多久到"],"match_type":"contains","reply":"付款后系统自动发货。","item_id":"","item_ids":[],"type":"text","image_url":"","notify_manual":false}
JSON
```

默认回复：

```json
{"enabled":true,"reply_content":"您好，稍后回复您。","reply_image_url":"","reply_once":true}
```

发布单个商品（先预演，价格单位为元）：

```bash
ydxianyu-cli items publish \
  --field cookie_id=A --field title='标题' --field description='描述' \
  --field price=9.90 --field original_price=19.90 --field quantity=1 \
  --field postage_mode=<邮费模式> --field postage=0 \
  --attach images=./1.jpg
```

`postage_mode` 的取值与多规格字段（`item_properties`、`item_sku_list`）见 `api/openapi.yaml` 的 `ItemPublishRequest`；不确定时让人工在网页端确认。

批量上架分两步，预览结果经人工确认后再启动：

```bash
ydxianyu-cli items batch preview --field default_cookie_id=A --attach file=./items.xlsx
echo '{"preview_id":"<预览返回的 ID>"}' | ydxianyu-cli items batch start --file - --yes
ydxianyu-cli items batch get <batch_id>
```

处理异常运行（先看 `automation issues` 返回的 `allowed_resolutions`）：

```bash
echo '{"resolution":"cancel"}' | ydxianyu-cli automation resolve run <run_id> --file -
echo '{"resolution":"dismiss"}' | ydxianyu-cli automation resolve task <task_id> --file -
```
