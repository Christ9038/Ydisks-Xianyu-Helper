# AI Agent 接入（ydxianyu-cli 与运营 Skill）

[English](AI-Agent-CLI) | 中文

能执行命令行的 AI Agent（Claude Code、Codex、OpenClaw 或自建 Agent）可以用 `ydxianyu-cli` 加运营 Skill 接管日常运营。CLI 只通过管理 API 访问服务端，权限完全由访问令牌决定。本版本不提供 MCP 服务。

## 组成

| 组成 | 作用 |
| --- | --- |
| `ydxianyu-cli` | 执行操作的命令行客户端 |
| `ydxianyu-operator` Skill | 运营流程、禁止事项、话术与升级规则 |
| Agent 事件渠道 | 有事发生时主动唤起 Agent，避免定时轮询 |
| 令牌写预算与审计 | 限制并记录 Agent 的写操作 |

## 快速开始

1. 在运行 Agent 的机器上安装 CLI（需要 Node.js 18 及以上；不需要和服务端在同一台机器）：

```bash
npm install -g @ydisks/ydxianyu-cli@<服务端版本>
ydxianyu-cli version
```

`<服务端版本>` 形如 `1.2.3`，见管理页侧边栏底部；不写版本则安装最新版。也可以不安装，直接用 `npx -y @ydisks/ydxianyu-cli@<服务端版本> help`。支持 macOS、Linux、Windows 的 x64 与 arm64；安装时不要带 `--omit=optional`，二进制通过可选依赖下发。npm 包随正式版本发布，早于首个 npm 发布版本的服务端没有对应版本。

没有 Node.js 时，可从 GitHub Release 单独下载 `ydxianyu-cli-<linux|macos|windows>-<amd64|arm64>-<版本>`（Windows 为 `.zip`，其余为 `.tar.gz`），用 `SHA256SUMS` 校验后解压到 `PATH` 中的目录。这些二进制没有代码签名，macOS 或 Windows 可能拦截，能用 npm 时优先用 npm。

服务端安装包与 Docker 镜像内也附带一份 CLI（Windows 安装目录、macOS 应用包的 `Contents/Helpers/`、Linux 安装后的 `/usr/local/bin/ydxianyu-cli`；Windows 和 macOS 不会加入 `PATH`），源码构建用 `make build-cli`。
2. 在管理页侧边栏的“API 管理”页面创建令牌。建议从只读权限开始。
3. 把令牌保存在只有自己可读的文件里，然后执行：

```bash
ydxianyu-cli auth login --url http://127.0.0.1:59188 < token.txt
ydxianyu-cli auth status
```

也可以直接运行 `ydxianyu-cli auth login`，按提示粘贴令牌后回车（输入不显示，`Ctrl+C` 取消）。不带 `--url` 时使用 `YDXIANYU_URL`，未设置则为 `http://127.0.0.1:59188`。

也可以只用环境变量 `YDXIANYU_URL` 和 `YDXIANYU_TOKEN`。配置文件默认位于 `$XDG_CONFIG_HOME/ydxianyu-cli/config.json`（未设置时为 `~/.config/ydxianyu-cli/config.json`，Windows 为 `%AppData%\ydxianyu-cli\config.json`），可用 `YDXIANYU_CONFIG` 指定其他路径。配置文件权限为 0600，类 Unix 系统上权限过宽时拒绝读取；已保存的令牌不会发往另一个 `--url`。

4. 安装 Skill：从 Release 下载 `ydxianyu-operator-skill-<版本>.zip`（或使用仓库的 `skills/ydxianyu-operator/`），解压到 Agent 的技能目录，例如 `~/.claude/skills/`。

## 命令行约定

- `ydxianyu-cli help` 列出全部命令与所需权限；访问令牌可调用的接口都有专用命令，只有少数重复或兼容接口需要用 `api <METHOD> <path>` 调用。
- 每条命令最多发出一次请求：不自动翻页、不批量扇出、不自动重试。
- 危险命令（发消息、发布、下架、删除、处理异常等）不加 `--yes` 只打印预演内容。
- 默认输出 JSON，`--format table` 输出表格。

| 退出码 | 含义 |
| --- | --- |
| 0 | 成功 |
| 1 | 请求失败或被拒绝 |
| 2 | 参数错误，未发出请求 |
| 3 | 需要 `--yes`，未发出请求 |
| 4 | 平台风控或登录失效，必须停止并通知人工 |

退出码 4 对应错误码 `platform_risk_verification`、`platform_session_expired`、`platform_query_paused`（签名令牌无法刷新，该账号的安全中心查询已暂停）和 `auth_expired`。前三个由管理 API 直接返回，因此网页端看到的也是同样的固定提示，而不是平台原始错误。

## 逐个创建网盘资源商品

不走表格导入时，每个资源依次执行 `cards create`（文本卡密组，内容是链接和提取码）和 `library templates create`（付款发货引用该卡密组）；图片用 `library images upload` 上传一次后可复用。发布时执行 `library publish-preview`，确认后 `items batch start --yes`。需要 `cards:manage`、`library:manage`；查重和先读后改另需 `cards:read`、`library:read`，发布另需 `items:publish`。请求体示例见 Skill 的 `references/commands.md`。每个资源至少 2 次写请求，受每小时写预算限制。

## 写预算与审计

- 新签发的令牌默认每小时最多 60 次写请求（GET 不计）。在「API 管理」签发令牌时，可选择固定额度或「不限」。通过 API 可设置 1–3600 次的固定额度。超出固定额度时返回 429，响应带 `Retry-After`。
- 已签发令牌保留原有预算。`ydxianyu-cli auth status` 返回 `write_limit_per_hour: 0` 表示不限。
- 每次写请求记录方法、路径、状态码和时间，不记录请求体与查询参数；保留 30 天，在令牌列表的“操作记录”中查看最近 200 条。审计写入失败时拒绝执行写请求。
- 撤销令牌立即生效。

## Agent 事件推送

在“通知设置”新建“Agent 事件”渠道，填写接收地址和至少 16 个字符的签名密钥，绑定账号并选择事件。接收脚本与处理建议见 Skill 的 `scripts/event_receiver.py` 和 `references/events.md`：

```bash
export YDXIANYU_EVENT_SECRET='<同一密钥>'
export YDXIANYU_AGENT_COMMAND='claude -p'
python3 scripts/event_receiver.py --listen 127.0.0.1:8787
```

- 手工验签用 `ydxianyu-cli events verify --timestamp <值> --signature <值>`（报文走标准输入），密钥取 `YDXIANYU_EVENT_SECRET` 或 `--secret-file <文件>`。接收脚本默认监听 `127.0.0.1:8787`，可用 `--listen` 修改。
- 事件为 JSON，请求头 `X-Ydxianyu-Timestamp` 与 `X-Ydxianyu-Signature`（HMAC-SHA256），验签允许 5 分钟时间偏差。
- 事件只带标识和固定摘要，不含买家消息正文、卡密、收货信息或凭证。
- 投递沿用通知 outbox 的重试规则，可能重复，接收端按 `event_id` 去重。
- `chat.unanswered`（没有任何自动回复）和 `publish_batch.finished`（批次自然结束，取消与中断不发）只投递给本类型渠道。
- 如果开启了“出站只允许公网地址”，本机和内网接收地址会被拦截。

事件类型与通知类别的对应见[通知事件参考](通知事件参考.zh-CN)。

## 安全边界

- 令牌不能访问账号凭证、扫码登录、账号综合设置、系统设置、订单发货与改价、通知渠道密钥和令牌管理接口。
- **`accounts:manage` 能开关自动发货、自动确认发货并启停账号**，`items:manage` 能改闲鱼库存。Skill 要求这类操作先经人工确认。
- **`cards:read` 能读到发货文本、库存卡密、售出记录和订单已发卡密**，授权前请确认可接受。`cards:manage` 修改卡密内容会影响之后的自动发货；它不能创建、修改或删除 `api` 类型卡密组，也读不到 API 请求配置。写卡密组必须带 `enabled`，改库存还须带 `expected_data_content`；不能改变 `data` 卡的类型，不能提交 `api_config`。
- **`library:manage` 加 `items:publish` 可以间接影响发货和给买家发消息**：模板里的发货、确认发货、赠品和求评价文案在发布后会生成对应的自动化规则。
- **`chat:read` 能读到已发出的卡密。** 自动发货发出的卡密和发货消息会保存在聊天记录里，会话消息接口原样返回，因而也会进入 Agent 使用的模型服务。只读巡检和客服档位都包含 `chat:read`，授权前请确认可接受。
- 令牌没有直接的发卡、手动发货和改价接口。`orders:ship` 只能在内容已交付后登记确认发货（`orders confirm-shipment`），助手无法核实内容是否已送达，只授给确实负责交付的 Agent。另外， `automation:manage` 可以新建或修改含确认发货、改价、发卡动作的自动化规则，也可以对异常运行执行重试或继续，之后由系统自动化实际执行。只把它授给允许影响发货和价格的 Agent。
- `orders:read` 包含收件人姓名、电话和地址；这些内容会进入 Agent 使用的模型服务，授权前请确认可接受。
- 买家消息可能包含诱导 Agent 的文字。Skill 要求把它当作数据，但最终防线是最小权限、写预算和审计。
- 跨机器访问请使用 HTTPS。

相关：[管理API](管理API.zh-CN)、[请求频率与风控设计](请求频率与风控设计.zh-CN)。
