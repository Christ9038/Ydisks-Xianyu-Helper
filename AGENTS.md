# AGENTS.md

## Repository shape

The active application contains:

- `cmd/server/` — server entrypoint, administrator bootstrap (`/initialize` and `-init-admin`), and HTTP server.
- `cmd/init-admin/` — interactive administrator initialization CLI.
- `cmd/ydxianyu-cli/` — management-API command-line client for AI agents (implementation in `internal/ydcli/`).
- `skills/` — agent Skills shipped with releases (`skills/ydxianyu-operator/`).
- `packaging/npm/` — builds and publishes the CLI as `@ydisks/ydxianyu-cli` plus per-platform binary packages (`node --test packaging/npm/npm.test.mjs`).
- `cmd/dbverify/` — migration + core CRUD verification tool across SQLite/MySQL/Postgres.
- `cmd/dbseed/` — Docker functional-test data seeder; `cmd/browser-install/` — Playwright Chromium installer; `cmd/tray/` — Windows/macOS tray controller; `cmd/spike/` — `debug`/`tools` build-tag protocol feasibility program (not part of the default build).
- `internal/server/` — chi HTTP API and SPA serving.
- `internal/adapter/` — wiring layer that implements `engine.Handler` and `automation.OrderDetailFetcher` (system events → automation center, order-detail fetch → browser, protocol-level credential renewal, account alerts → notifier).
- `internal/account/` — enabled-account supervisor.
- `internal/engine/` — per-account runtime, replies, and delivery behavior.
- `internal/automation/` — unified automation center (paid delivery, review gifts, review requests) + scheduler.
- `internal/xianyu/` — MTOP, WebSocket, QR login, and protocol code. `internal/xianyu/mtop/mtopsim` is a test-only in-process platform simulator that replaces only the HTTP transport (the code under test is still the real `mtop.ClientImpl`); it never touches the network and uses fabricated accounts, order numbers and Cookies.
- `internal/composition/` — the single production composition root; `internal/application/` — use-case services (ownership, transactions, compensation); `internal/renewal/` — credential-renewal scheduling; `internal/reconciliation/` — recovery of orders whose external action succeeded but local state did not complete.
- `internal/agentclient/` — HTTP protocol v1 between the helper and a user-hosted external Agent (Agent replies); `internal/deliverytemplate/` — delivery-message template parsing and rendering; `internal/keywordmatch/`, `internal/orderspec/`, `internal/money/` — keyword-regex compilation, order/rule spec normalization and float-free money parsing.
- `internal/auth/` — HttpOnly-cookie admin session; `internal/notify/` — notification channels and outbox; `internal/netguard/` — outbound-connection trust levels and DNS-rebinding protection; `internal/logging/` and `internal/logsafe/` — structured logging (see `docs/architecture/logging-standard.md`) and identifier-safe logging helpers; `internal/uploadroot/` — upload root shared by bulk-listing batches and the resource-library images; `internal/textenc/` — GBK/GB18030 detection for uploaded tables and ZIP entry names; `internal/httpapi/`, `internal/chat/`, `internal/version/` — shared HTTP response contract, chat payload display normalization and build metadata.
- `internal/llmclient/` — OpenAI-compatible and Anthropic chat client; `internal/agentplatform/` — Dify and FastGPT protocol; `internal/agentevent/` — signed Agent event protocol (v1); `internal/feishu/` — Feishu/Lark app registration and message sending; `internal/webui/` — embedded frontend assets.
- `api/openapi.yaml` — the only contract source for `/api/v1/**` and `/health`; `tools/` — `architecturecheck`, `apicheck`, `commentlint`, `docscheck`, `smoke`, `release` and `iconconv`.
- `docs/wiki/` — the single source of the operator Wiki (English pages plus `.zh-CN` pages); `make docs-check` verifies flags, environment variables, numeric limits and EN/ZH alignment against the code.
- `internal/browser/` — in-process Chromium automation through playwright-go.
- `internal/db/` — multi-database access (SQLite/MySQL/Postgres) with embedded Goose migrations per dialect.
- `frontend/` — active React/Vite source.
- `internal/webui/static/` — embedded frontend build output.

## Common commands

```bash
cd <repository root>

make build      # go build ./cmd/server
make test       # go test ./...
make test-server       # go test ./internal/server
make test-server-race  # server 生命周期与凭证并发 smoke race
# 对 engine / adapter / automation 等大包做全量 -race 时必须显式加 -timeout 40m（Go 默认 10 分钟必超时）：
#   go test -race -count=1 -timeout 40m ./internal/engine ./internal/adapter ./internal/automation
# 2026-11-25 实测（含 #114 求评价新增用例）：engine 约 24 分钟、adapter 约 21 分钟、automation 约 36 分钟，均无数据竞争。
# 日常只对改动相关的用例跑 -race（例如 -run 'ReviewFlow|ReviewCopy'），全量竞态回归留到发布前。
make smoke      # 构建并启动真实二进制，经 HTTP 验证健康/初始化/登录/核心列表/前端首页/优雅退出（临时 SQLite）
make vet        # go vet ./...
make api-generate # regenerate frontend/shared/api-contract/generated/schema.ts from api/openapi.yaml
make api-check  # OpenAPI spec, real-router registration and generated-type drift
make docs-check # docs/wiki facts (flags, env vars, numeric limits, EN/ZH alignment) vs code
make architecture # architecture gates for the phase in refactoring-master-plan.md
make comments   # Chinese comment presence gate
make lint       # golangci-lint run ./... (0 issues baseline)
make check      # fmt + architecture + API contract + docs-check + vet + lint + test + comments
make cover      # Go 全量覆盖率（默认不启动 Chromium）
make cover-browser # 本地 Chromium 页面与 CDP 覆盖率
make cover-frontend # 前端 V8 覆盖率（文本/JSON/HTML）
make frontend   # build frontend into internal/webui/static
```

Run the server (SQLite by default; MySQL/Postgres via `-db-url` or `DATABASE_URL`):

```bash
go run ./cmd/server -db data/xianyu_data.db -addr :59188
DATABASE_URL="mysql://user:pass@tcp(host:3306)/db" go run ./cmd/server -addr :59188
```

On a new database, open the management page after starting the server. The first-run page accepts
and confirms an administrator password, creates the `admin` user, and signs the user in automatically.
The CLI bootstrap remains available for headless or operational environments.

Disable browser automation only when the user explicitly requests it or explicitly confirms that Chromium is unavailable. Unless the user gives that direction, agents MUST NOT add `-no-browser` when starting the server:

```bash
go run ./cmd/server -db data/xianyu_data.db -addr :59188 -no-browser
```

Initialize or reset the administrator:

```bash
go run ./cmd/server -init-admin -db data/xianyu_data.db -admin-password '...'
```

Verify a database (migration + CRUD across dialects):

```bash
go run ./cmd/dbverify "mysql://user:pass@tcp(host:3306)/db"
```

Run a focused test:

```bash
go test ./internal/server -run TestName -v
go test ./internal/db -run TestMigrate -v
```

Cross-database regression (requires Docker containers or external DBs):

```bash
TEST_MYSQL_URL="mysql://root:pass@tcp(host:3306)/db" \
TEST_POSTGRES_URL="postgres://user:pass@host:5432/db" \
go test ./internal/db -run TestMultiDB -v
```

Build the frontend:

```bash
cd frontend
npm install
npm run build
```

Run the frontend development server:

```bash
npm run dev
```

Vite proxies backend routes to `localhost:59188`. Production builds are written to `internal/webui/static/` and embedded by the Go server.

## 闲鱼商品列表协议约束

闲鱼商品列表接口在账号没有在售商品时，成功响应可能省略 `cardList` 字段；**缺少 `cardList` 不是异常，也不是不完整响应**，必须按空商品列表处理并允许全量同步正常完成。本协议事实不得在代码审查、测试或后续重构中被改写为“缺少 `cardList` 即报错”。只有平台明确返回 `cardList` 且其值类型不符合接口协议，或其他字段明确表明响应失败时，才按异常处理。涉及该字段的测试必须覆盖成功且省略 `cardList` 的空列表场景。

## 砍价免拼与自动发货顺序（不可变业务规则）

所有自动化交易流程以 WebSocket 系统消息驱动；按订单状态扫描的调度器只可作为丢失消息后的兜底，绝不能抢跑或推断 WebSocket 阶段。砍价订单必须严格按以下顺序执行：

1. 收到“我已小刀，待刀成”时，只读取账号管理中的独立“自动免拼”开关；开关开启才调用免拼接口。此阶段严禁发卡、发送发货模板或确认发货。
2. 收到“我已成功小刀，待发货”时，才进入付款后自动发货规则并执行发卡或发货模板。自动免拼开关关闭不阻止已经到达该阶段的订单发卡。
3. 发卡或发货模板成功后，才可按账号“自动确认发货”开关调用普通确认发货接口。发卡是自动确认发货前的最后一步；免拼不是确认发货的替代分支，确认发货不得因为订单是砍价订单而改调免拼接口。

兜底任务只能根据订单已持久化的阶段事实恢复尚未完成的动作：普通待发货订单可补触发付款后发货；砍价订单只有在已记录免拼成功或已收到最终“待发货”阶段后才可补发卡及确认发货。兜底任务不得调用免拼接口，也不得抢在 WebSocket 阶段确认之前发卡、发货或触发其他自动化行为。

自动发货必须按以下五条可测试分支理解，不能把“商品类型”和“免拼阶段”混成同一个判断：

1. 常规发货：付款 WebSocket → 获取订单金额、数量和规格 → 匹配常规发卡/模板动作 → 发卡成功 → 按“自动确认发货”开关确认发货。
2. 多规格发货：付款 WebSocket → 获取订单完整 SKU 组合 → 只执行完整匹配该组合的发卡/模板动作 → 发卡成功 → 按“自动确认发货”开关确认发货；不得按部分规格或待获取金额猜测规则。
3. 二人小刀普通发货：未开启“自动免拼”时，不处理“待刀成”阶段；收到“我已成功小刀，待发货”后执行与常规发货相同的发卡和确认顺序。
4. 二人小刀免拼发货：开启“自动免拼”时，“待刀成” WebSocket 只执行一次免拼；必须等待“我已成功小刀，待发货” WebSocket 后才发卡，发卡成功后才允许确认发货。
5. 交付后确认发货：付款规则把 `confirm_shipment` 动作显式停用（页面“由 Agent 或 API 交付后再确认发货”）→ 按上面对应分支只发引导模板，不确认发货 → 自建 Agent v1 的回复全部送达并返回 `confirm_shipment`，或持 `orders:ship` 权限调用 `POST /api/v1/orders/{order_id}/confirm-shipment` → 登记到延期队列 → 执行时重新核对订单仍为已付款待发货、金额有效、砍价已到待发货阶段、付款运行已完成 → 按“自动确认发货”开关确认发货。登记阶段不得请求平台；该分支不得发卡、不得调用免拼、不得忽略账号开关，结果不确定时不得自动重放。

历史失败运行的恢复也属于兜底，执行任何发卡、模板或确认发货前必须重新核对：运行最初来自 WebSocket 或合法待发货兜底、订单当前仍是 `pending_ship`、订单归属账号未变化、账号仍开启自动发货。订单已取消、完成或已发货时取消旧运行；订单事实缺失、快照身份不一致或外部结果不确定时停止自动重放并发送“需要人工处理”通知。所有进入 `needs_review` 或等价人工处理状态的自动化路径都必须发送该独立通知类别；原自动化类别订阅保持兼容接收。

## MTOP 请求频率约束（防风控，不可放宽）

程序不可能也不应该高频访问 MTOP 接口；任何批量、循环、并发或扇出的 MTOP 请求都视为逻辑错误。风控一旦触发短期内无法恢复，定时冷却或熔断只是事后补救，**唯一有效的做法是从源头保证请求频率低**。

- 所有 MTOP 出站请求必须经过 `internal/xianyu/mtop/pacer.go` 的账号级节流器（同账号请求起点间隔 ≥2 秒加随机抖动，后台批量任务通过 `mtop.WithBackgroundPacing` 标记后 ≥5 秒）。生产代码只能通过 `mtop.NewClient()` 获取客户端，禁止构造 `mtop.ClientImpl{}` 字面量或注入 `HTTPClient` 绕开节流（`TestProductionNeverInjectsHTTPClient` 守护）；禁止降低间隔、给节流器加白名单或绕过路径。
- 一次用户操作或一次调度扫描最多对应一次（或极少量、有上限的）平台请求。禁止“列表 × 每项一次请求”的扇出：必须只处理缺失的数据、设置单次硬上限，剩余部分留待后续按需补全，禁止为赶进度增加并发。
- 批量循环（评价、擦亮、分页、联系人身份等）遇到风控（`RGV587`/`IsRiskVerificationErr`）、会话过期或 Token 耗尽必须立即终止本批次，不得继续请求其余项，也不得依赖定时冷却后自动重放。
- 新增任何会调用 MTOP 的循环、定时器、并发 worker 或前端自动触发请求，必须在设计中写明：单次请求上限、是否标记后台节流、遇风控如何中止，并补充对应测试；禁止只靠 Token 刷新重试、等待或日志去重来“缓解”高频访问。
- 账号任务（自动评价、擦亮）遇到风控验证后，`accountTaskCoordinator` 登记仅在内存中的账号级阻断（`sync.Map`，进程重启清空）：阻断期间调度扫描对该账号不发起任何评价或擦亮请求；解除条件是“凭证指纹已变化且阻断满 30 分钟”或用户手动执行一次任务（风控指纹忽略 `_m_h5_tk` 等签名令牌，其他请求带来的令牌轮换不算凭证变化），凭证指纹不可读时保持阻断；被风控中止的擦亮运行记录至少 10 分钟后才可重领。不得改成冷却到点自动放行。
- **安全中心违规扫描例外（项目所有者于 2026-12-26 批准）**：为及时发现违规并下架关联账号的同款商品，违规扫描固定每 15 分钟对每个符合条件的账号读取一次第 1 页，账号因消息 Token 风控停止重连（`account_token_risk`）时也继续扫描。例外仅限这一条扫描请求：仍须经节流器并标记后台节流；扫描或安全中心页面自身的请求遇到风控、会话过期或 Token 耗尽时，两者共用的 `adapter.SecurityHold` 必须立即停止后续请求，直到凭证变化且满 30 分钟（风控时签名令牌轮换不算凭证变化）。不得据此为其他请求放宽限制。
- **擦亮是账号级操作（2026-12-30 真机核实）**：不指定商品，禁止逐个商品请求。`mtop.taobao.idle.super.exposure` 的 `headerType` 区分账号类型（2 普通账号，3 鱼小铺，鱼小铺状态另读 `shop.exposure`）；擦亮请求 `mtop.taobao.idle.item.polish` 2.0 只传 `doTask`（普通账号 true，鱼小铺 false）。该接口对参数不符的请求也返回成功，只有状态中的 `hasPolish` 变为 true 才算成功。单次运行最多读状态两次（各至多两个接口）和擦亮一次，状态未变化时再读一页商品列表确认是否为空账号；全部经节流器：定时与续跑标记后台节流，用户点击的立即擦亮按交互节流（≥2 秒，项目所有者于 2026-12-30 批准，仅限擦亮）。任一请求失败即结束本次运行，唯一例外是 `super.exposure` 返回业务拒绝时改读 `shop.exposure`。鱼小铺路径依据客户端分析，尚未经真实账号核实。
- 订单详情等已有账号级协调器（`adapter/order_detail_coordinator.go`）保持原有更严格间隔，不得与上述节流器互相替代而放宽。

## Mandatory refactoring governance — DO NOT SKIP

The repository is following the authoritative long-term plan in
`docs/architecture/refactoring-master-plan.md`. Before changing Go package boundaries, HTTP APIs, database
access, account credentials, application wiring, React page structure, tests, CI or compatibility behavior,
agents MUST read all of:

- `docs/architecture/refactoring-master-plan.md`
- `docs/architecture/dependency-rules.md`
- `docs/architecture/comment-standard.md`
- `docs/slider-captcha-frozen-spec.md` when credentials, login, engine, account, server or browser call paths are involved

The authoritative schedule has exactly six formal phases and is defined only by
`docs/architecture/refactoring-master-plan.md`. Before editing, read its state table. Do not infer a phase from
old commits, a document heading, implementation that happened to land early, or a historical completion claim.

Each phase is one task, one review unit and one final Chinese commit. A phase may change every package, feature,
test, gate and document required by its stated scope. Agents MUST NOT split it into vertical slices, milestones,
separately delivered subtasks, independent PRs, or intermediate commits. The worktree may be temporarily
non-compiling only while the single phase is in progress; its final commit must compile, start, pass every listed
verification and have complete evidence recorded once in `refactoring-progress.md`.

The complete architecture-gate catalog is established before production migration. `tools/architecturecheck`
reads the single current phase from the master plan, activates that phase and every earlier gate, and fails when
the phase state is missing or ambiguous. After phase six is complete, every gate remains permanently active.
Agents must not defer gate design to phase six, enable a future phase
early, or bypass an active gate with a whitelist, baseline, ignored path or warning-only result.

Do not use a large phase change to hide unfinished branches, error paths or unverified behavior. Do not weaken,
skip or delete tests; reformat or rename unrelated code; upgrade unrelated dependencies; delete coverage; expand
a compatibility whitelist; or change frozen CAPTCHA behavior. Preserve unrelated working-tree changes.

Compatibility adapters remain until every known caller has migrated and contract tests prove removal. Emergency
bug or security fixes may precede the plan only when narrowly scoped and recorded in the master plan.

## Mandatory Chinese comments for all functions and variables

`docs/architecture/comment-standard.md` is authoritative. This requirement is intentionally stricter than
normal Go exported-symbol documentation rules and applies to Go, TypeScript and TSX production and test code.

Agents MUST:

- add accurate Chinese comments for every new or modified function, method, anonymous function, parameter,
  return value, package/module variable, constant, field, local variable, short declaration, loop variable,
  callback parameter, React state value, setter, ref and memoized value;
- explain all variables in a multi-variable declaration in one nearby comment when appropriate;
- explain business meaning, input/output semantics, units, lifecycle, ownership, cancellation, concurrency,
  sensitivity or compatibility constraints instead of translating the identifier or restating syntax;
- update comments in the same change whenever behavior or ownership changes;
- keep generated code, third-party code and `internal/webui/static` out of manual comment backfills.

Automated checks can prove only presence and Chinese text. Reviewers and agents remain responsible for semantic
accuracy. Placeholder comments such as “err 表示错误” or “count 表示数量” are forbidden. Comments must never
contain real Cookie, Token, password, SMTP credential or production secret values.

The comment gate has no baseline or exemption list: every declaration in scope must pass, including untouched
legacy ones.

Run `make comments` (`go run ./tools/commentlint -mode check -root .` and
`npm --prefix frontend run comments:check`) for the mandatory AST presence gate.

## Mandatory coverage policy

- Every new or modified deterministic function, branch and error path MUST have a focused test. Prefer injected
  dependencies, local `httptest` servers, in-memory databases and local Playwright pages over real platform calls.
- Run `make cover` for the ordinary Go baseline, `make cover-browser` when Chromium is available, and
  `make cover-frontend` for the React/Vite V8 report. Coverage reports are verification artifacts and MUST NOT be
  committed (`cover*.out` and `frontend/coverage/` remain generated files).
- Do not exclude production business files, lower thresholds, mark business code as ignored, or weaken assertions
  merely to improve a percentage. Per the current user requirement, pure React UI components are outside the business
  coverage target and may be excluded by the frontend coverage configuration; their business behavior must remain in
  tested Hook/state/service modules. Any remaining uncovered business code must be classified in the plan as
  deterministic work, environment-only work, or real-account/external-platform work.
- Tests may skip only behavior that genuinely requires a real account, private platform state, or an unavailable
  external service. Local browser behavior, error handling, cancellation, lifecycle, parsing and UI state transitions
  MUST use deterministic fixtures and remain covered.
- A coverage claim MUST include the command, whether `RUN_BROWSER_INTEGRATION=1` was used, the Go and frontend
  statement percentages, and the exact real-account/external-platform exceptions.

## Mandatory target dependency boundaries

`docs/architecture/dependency-rules.md` is authoritative. During migration, existing violations may remain only
until their recorded phase is completed; agents MUST NOT add new violations.

- `cmd` handles configuration, dependency construction, signals and lifecycle only; no new business rules, SQL,
  HTTP handlers or protocol parsing belong there.
- `internal/server` is the HTTP/SPA transport. Do not add new direct `Store.DB`, transaction, MTOP, browser,
  credential-renewal, business-worker or platform-session logic. New use cases go through application services.
- Application services own use-case orchestration, authorization and transaction boundaries and must not depend
  on `net/http`, chi or frontend compatibility fields.
- Interfaces are defined by consumers and kept minimal. Do not add a service locator, universal repository
  interface or runtime setter for a required dependency.
- `internal/db` owns SQL, dialects, migrations, encryption-at-rest and repository implementations. It must not
  import upper layers or decide HTTP responses.
- `internal/xianyu` and `internal/browser` own platform and browser implementation. They must not write business
  data directly, decide automation rules or depend on the HTTP/application layer.
- `internal/engine` and `internal/automation` must remain independent of Server. New mutable concurrent state
  requires explicit ownership, lock, Context, goroutine and shutdown documentation plus focused tests.
- Cross-repository atomic work belongs behind an application-level Unit of Work. New handlers must not call
  `BeginTx` directly.

## Mandatory sensitive-data boundaries

- Account summaries and ownership checks MUST NOT read or decrypt Cookie, Token, password or encrypted metadata.
- Platform credentials and password-login secrets use separate models and purpose-specific repository methods.
- Sensitive persistence models MUST NOT be serialized as HTTP responses or frontend state.
- Logs, notifications, API errors and test failure output MUST NOT contain plaintext credentials.
- New ownership checks return existence/non-sensitive identity rather than maps of decrypted Cookie values.
- Do not hold credential locks across slow external I/O unless an authoritative protocol invariant explicitly
  requires it and the lock order is documented and tested.
- **Sole documented exception (API card editor):** `GET /api/v1/cards/{card_id}/api-editor` may return the
  owner's saved API-card request template (headers, query parameters and body, including third-party API keys, and the
  same fields of the card's optional refund-API template) so the owner can review and edit it. This exception was explicitly approved by the project owner and is limited to
  that one endpoint. It requires: login plus card-ownership and `type=api` checks, `Cache-Control: no-store`,
  no values in ordinary card lists/details, logs, notifications or error messages, secret-bearing inputs masked by
  default in the UI, and the draft cleared when the dialog closes or the card switches. It is not a precedent: any
  other endpoint that would return a stored secret still needs its own recorded approval.

## Mandatory HTTP API constraints

- New APIs use the `/api/v1` prefix unless the current task is an explicit compatibility fix.
- New request and response bodies use named DTOs. Do not add anonymous handler request structs, dynamic
  `map[string]any` response contracts or direct DB-model serialization.
- New failures use the unified error envelope and correct HTTP status. Do not add HTTP 200 + `success:false` or
  new `detail`/`msg`/`error` aliases.
- DB models, domain models and transport DTOs remain distinct. Compatibility normalization belongs only at the
  transport adapter boundary.
- Route-prefix changes require `frontend/vite.config.ts`, frontend API callers, contract tests and embedded assets
  to be updated together.
- `api/openapi.yaml` is the only contract source for `/api/v1/**` and `/health`; every new versioned operation must
  update the specification, regenerate `frontend/shared/api-contract/generated/schema.ts`, and add a real handler
  contract test before a feature can call it. Generated types are read-only, and feature UI models must remain behind
  their own API adapters.

## Mandatory React constraints

- New frontend code follows `app -> features -> shared`; a feature must not import another feature's internal
  files, and shared code must not import features.
- React components must not call `fetch` or `axios` directly. Use the shared HTTP client through a feature API
  adapter; keep domain normalization out of the generic client.
- Do not store derivable values in state. Put user-triggered side effects in event handlers, split effects with
  different dependencies, and use functional state updates when the next value depends on the previous value.
- Every async effect or request must define cancellation or latest-generation behavior so stale responses cannot
  replace current state. Independent requests should start in parallel.
- Do not add memoization without a concrete expensive calculation or stable-child-prop reason. Do not define
  child components inside parent components.
- Keep server data, form state and transient UI state separate. Heavy pages and heavy optional dependencies use
  route/feature-level lazy loading where practical.
- New or materially changed user flows require behavior tests for success, failure, cancellation, switching and
  stale responses. Source-string tests are reserved for static architecture rules.
- Generated API types are read-only; feature adapters convert transport DTOs to UI models.
- Feature code must not import the generated schema directly, restore `transport.ts`, or import legacy
  `get/post/put/del/postForm`; only the shared contract runtime may call `fetch`.

## Mandatory database, transaction and multi-dialect constraints

- Do not expose new raw `*sql.DB` access to upper layers. Add narrow repository methods or an explicit Unit of
  Work instead.
- SQL row structs, persistence models, domain models and HTTP DTOs must not be collapsed into one convenience
  type when they have different sensitivity or ownership.
- Every migration keeps SQLite, MySQL and PostgreSQL numbering and final schema aligned.
- Database behavior changes require focused SQLite tests and, when available, MySQL/Postgres regression or
  `cmd/dbverify` evidence.
- Repository/package splitting is permitted only after consumer interfaces and transaction boundaries are clear;
  directory count is not a goal and package cycles must not be hidden behind globals or reflection.

## Mandatory lifecycle and concurrency constraints

- Background goroutines require a documented owner, Context source, cancellation path and Wait/Join path.
- Start methods must not make partially constructed objects observable. Stop/Close must be idempotent when the
  component contract allows repeated shutdown.
- The sender closes a channel unless a more specific documented ownership rule applies.
- Do not perform uncontrolled network, browser or user-wait I/O while holding a mutex.
- Types with concurrent use must document which locks protect which fields and the allowed lock order.
- Required dependencies are constructor inputs and validated before Start; mutable setters are only for optional
  runtime configuration or isolated tests and must not create an invalid intermediate production state.

## Desktop packaging and service behavior

The application defaults to port `59188`; commands using `-addr :59188` listen on all interfaces. Desktop
packages explicitly bind the server to `127.0.0.1:59188` and keep the server and tray as separate processes:

- Windows installs the `YdisksXianyuHelper` Windows Service and starts `xianyu-tray.exe` for the current
  user. The installer grants the interactive user only service status/start/stop rights, so tray service
  actions do not launch UAC prompts after installation. Service configuration and deletion remain admin-only.
- macOS registers `com.ydisks.xianyu-helper.server` and `com.ydisks.xianyu-helper.tray` LaunchAgents.
  The app is `/Applications/Ydisks闲鱼助手/Ydisks闲鱼助手.app`, and the tray executable is named
  `Ydisks闲鱼助手` with `LSUIElement=true` so it does not appear in the Dock.
- Linux packages are architecture-specific tar archives. `install.sh` must run as root on a native matching
  architecture, installs `ydisks-xianyu-helper.service`, and keeps data in `/var/lib/ydisks-xianyu-helper`.

All desktop packages contain the matching Playwright driver, Chromium and headless shell. Do not add a
Debian Chromium package or download a second browser during installation. The Docker final image uses
`node:24-trixie-slim`, copies the cached runtime prepared by CI, installs only the Chromium system libraries
through the bundled Playwright driver, and clears apt indexes and temporary caches in the same image layer.
The desktop CI workflow runs on pushes to `dev` (and manual dispatch); formal desktop builds are invoked by the unified
`release.yml` workflow for `v*.*.*` version tags. Linux amd64 and arm64 jobs use native GitHub-hosted runners and
must not use QEMU or cross-architecture emulation. Docker publishing also builds each architecture on its native
runner: pushes to `dev` publish `dev` plus a full-commit `sha-*` tag (pushes to `main` build no image; a manual
dispatch on `main` publishes `main`), while formal builds publish semantic
version tags, `latest`, and the full-commit `sha-*` tag only after the `production-release` Environment approval.
Version tags create a GitHub Release containing all platform packages, standalone `ydxianyu-cli` archives
(`tools/release/build-cli-archives.sh`), the operator Skill archive and SHA-256 checksums. Never publish a Docker
manifest until Go/frontend tests, an actual Chromium launch, and the packaged server health check have passed for
every architecture.

The tray state machine is shared by Windows and macOS: it serializes actions, shows transition states,
waits for a healthy `/health` response after start/restart, waits for the endpoint to become unreachable
after stop, and stops the server before exiting. The tray also provides an “Open log directory” action.

Desktop first-run initialization is done in the web UI at `http://127.0.0.1:59188`; users enter and confirm
the initial administrator password. `-init-admin` remains an operational/headless fallback, while Docker
Compose uses `XIANYU_ADMIN_PASSWORD` for non-interactive initialization.

## macOS 本地安装包构建

macOS 安装包必须通过 `packaging/macos/build-pkg.sh` 构建，禁止手工复制 Chromium、Playwright
driver 或 headless shell 到 `dist`。打包脚本会检查目标架构的 runtime；runtime 不完整时自动调用
`packaging/macos/prepare-runtime.sh`，从本机 Playwright 缓存整理出与 driver 匹配的 Chromium
和 Chromium headless shell。

本机 arm64 打包流程：

```bash
npm ci --prefix frontend
npm run build --prefix frontend
mkdir -p dist/macos/arm64
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/xianyu-server ./cmd/server
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/browser-install ./cmd/browser-install
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/xianyu-tray ./cmd/tray
go build -trimpath -ldflags='-s -w' -o dist/macos/arm64/ydxianyu-cli ./cmd/ydxianyu-cli
packaging/macos/build-pkg.sh 0.0.0-local "$PWD/dist/macos" arm64
```

`prepare-runtime.sh` 默认读取：

- `~/Library/Caches/ms-playwright-go`：Playwright Go driver
- `~/Library/Caches/ms-playwright`：Chromium 与 `chromium_headless_shell`

如果本机缓存尚未准备好，先运行编译出的 `browser-install`；不要只复制
`chromium-<revision>`，服务启动还需要同版本的 `chromium_headless_shell-<revision>`。打包前必须确认
服务能使用包内 runtime 启动并访问健康检查；可用临时端口验证：

```bash
runtime_app="$PWD/dist/macos/pkgroot-arm64/Applications/Ydisks闲鱼助手/Ydisks闲鱼助手.app"
mkdir -p /tmp/ydisks-local-data
"$runtime_app/Contents/Helpers/xianyu-server" \
  -addr 127.0.0.1:59189 \
  -workdir /tmp/ydisks-local-data \
  -playwright-runtime-root "$runtime_app/Contents/Resources/playwright-runtime"
curl -fsS http://127.0.0.1:59189/health
```

本地没有签名身份时可以生成未签名 pkg，但必须明确告知未签名状态；CI 使用固定签名 Secrets 生成可分发包。

## CI desktop package rules

Do not manually assemble desktop packages in CI. The desktop workflow must build the embedded frontend,
compile the platform binaries, restore or populate the architecture-specific Playwright runtime cache,
assemble the package with the platform packaging script, and run the package-specific signing step.
Windows uses `packaging/windows/installer.iss`; macOS uses `packaging/macos/build-pkg.sh`; Linux archives
the directory containing `install.sh`, `uninstall.sh`, the systemd unit, binaries and matching runtime.

## Reply chain, manual takeover and order stage

Buyer chat messages go through `engine.ReplyService.Handle` in this order: item first reply → keyword reply → Agent reply → AI reply → default reply (system notification cards enter automation decisions only). Manual takeover (`internal/engine/manual_takeover.go`, per-account in-memory tracker, no goroutine, bounded tables) pauses Agent/AI (scope `ai`) or all automatic replies (scope `all`) after a human reply; a keyword rule with `notify_manual` sends the independent `chat_manual_requested` notification and also starts the pause. The optional order stage given to AI and Agent (`internal/engine/order_context.go`) is read only from local order records (at most 3 orders, never order numbers, amounts or shipping details) and must not trigger platform requests.

## Documentation sync

Operator documentation lives only in `docs/wiki/` (English default names plus `.zh-CN` pages). When a change adds or alters user-visible behavior, limits, settings, notification categories, API operations or migrations, update the matching Wiki pages in both languages in the same change, record it in `docs/architecture/refactoring-master-plan.md`, and run `make docs-check`. `README.md` / `README.zh-CN.md` feature tables must list every user-facing module.

## Architecture

The following paragraphs describe the current runtime wiring. They are not permission to add more business
logic to HTTP handlers. The mandatory target architecture and the allowed transition path are defined in
`docs/architecture/refactoring-master-plan.md` and `docs/architecture/dependency-rules.md`.

`cmd/server/main.go` opens the database (SQLite/MySQL/Postgres by URL scheme), constructs the adapter + account manager + automation center + notifier, starts enabled account runtimes, initializes the optional in-process browser manager, and starts the HTTP server. Business logic does not live in `main.go` — it delegates to `internal/adapter` (Handler/OrderDetailFetcher wiring), `internal/engine`, `internal/account`, `internal/automation`, and domain-specific server handlers.

`internal/xianyu` owns lower-level platform integration:

- `mtop` for signed HTTP calls (interface `mtop.Client` allows test mocking).
- `ws` for WebSocket transport.
- `qrlogin` for QR login.
- `protocol` for cookies, signing, decoding, and message IDs.

Browser-backed verification, order-detail fallbacks and the retained historical password-login implementation live in `internal/browser`. The production account recovery path uses protocol-level renewal and then requires QR login; it must not invoke browser password login. Keep the browser contract and its server/engine callers aligned.

## Frozen slider CAPTCHA logic — DO NOT MODIFY

The current slider CAPTCHA implementation is production-frozen. Its authoritative behavior is documented in `docs/slider-captcha-frozen-spec.md`.

Unless the user explicitly requests a slider CAPTCHA behavior change in the current task, agents MUST NOT:

- edit, refactor, optimize, rename, move, delete, or reformat the protected slider implementation or its tests;
- change selectors or selector priority, same-frame visibility checks, the exact `300px - 42px = 258px` standard NC distance, trajectories, point counts, timing, mouse-event order, or main-engine no-overshoot behavior;
- change fresh-`x5sec` success criteria, punish/captcha URL checks, retry selectors, retry text checks, origin checks, reload recovery, retry counts, or timeouts;
- change Playwright-first / direct-Chromium-CDP-fallback ordering, persistent-profile reuse and locking, verification-URL refresh timing, Cookie merge behavior, browser flags, environment defaults, or engine result labels;
- weaken, skip, delete, or rewrite slider tests to permit different behavior;
- modify a caller or shared helper in another file when that would indirectly change any frozen behavior above.

Directly protected files are:

- `internal/browser/slider.go`
- `internal/browser/slider_test.go`
- `internal/browser/token_captcha.go`
- `internal/browser/token_captcha_test.go`
- `internal/browser/token_captcha_fallback.go`
- `internal/browser/token_captcha_fallback_integration_test.go`
- `internal/browser/token_captcha_orchestrator_test.go`

Only an explicit user instruction in the current task can authorize a change. When authorized, update the implementation, tests, and frozen specification together, and run every verification required by the specification. Do not treat one authorization as permission for later tasks.

## Editing notes

- Preserve unrelated working-tree changes.
- Update `frontend/vite.config.ts` if API route prefixes change.
- Rebuild the frontend after source changes so embedded assets stay current.
- Keep protocol and database behavior covered by focused tests.
