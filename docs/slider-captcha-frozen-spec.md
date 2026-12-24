# 滑块认证冻结规范

> **冻结级别：最高。当前滑块认证逻辑是已验证的生产行为，不得修改。**
>
> 除非用户在当前任务中明确要求修改滑块认证，否则任何开发者或自动化代理都不得编辑、重构、优化、重命名、移动或删除本规范保护的实现和测试，也不得通过修改调用方、浏览器配置或共享工具间接改变其行为。

本文记录 `internal/browser` 中当前滑块认证的完整行为契约。它是维护边界，不是待办方案。后续任务即使涉及登录、Cookie、浏览器自动化、风控恢复或代码清理，也必须保持本文行为逐项不变。

## 本次 API 发货 Feature 的远程服务网络补充

本次用户明确授权仅调整远程滑块服务的网络准入：远程滑块服务请求现在使用统一的用户配置 HTTP 出站策略。系统设置
`outbound_http_public_only` 默认关闭；关闭时允许内网 HTTP(S) 地址，但仍限制协议、重定向次数和响应大小；开启时会在 DNS
解析和每次重定向连接前拒绝回环、私网、链路本地、保留地址及元数据地址。该开关保存后立即生效。

这项补充不改变滑块选择器、轨迹、拖动距离、重试顺序、Cookie 合并、成功判定、本地浏览器回退或日志语义。除网络目标校验外，本文其余冻结条款继续优先适用。

## 1. 保护范围

以下文件为直接保护对象：

- `internal/browser/slider.go`
- `internal/browser/slider_test.go`
- `internal/browser/token_captcha.go`
- `internal/browser/token_captcha_test.go`
- `internal/browser/token_captcha_fallback.go`
- `internal/browser/token_captcha_fallback_integration_test.go`
- `internal/browser/token_captcha_orchestrator_test.go`

下列行为即使位于其他文件中，也属于冻结范围：

- `TokenCaptchaRecover` / `TokenCaptchaRecoverWithEngine` 的调用顺序、参数和返回语义。
- 账号级持久化 Chromium profile 的目录解析、互斥、复用和释放时机。
- 验证链接的获取、过期判断、重新获取时机和重试次数。
- Cookie 注入、旧 `x5sec` 快照、新 `x5sec` 判定、合并和持久化。
- Playwright 主引擎与直接 Chromium/CDP 备用引擎的启用条件和先后顺序。
- 滑块 DOM 选择器及其优先级、同 frame 可见性要求、距离计算、轨迹、时序、成功判定、失败恢复和日志诊断。

禁止以“格式化”“去重”“抽取公共函数”“升级 Playwright”“增强兼容性”“提高成功率”“清理测试”等名义绕过冻结规则。

## 2. 标准 DOM 契约

当前无验证码（NC）页面的标准元素为：

| 角色 | 首选选择器 | 标准尺寸 |
| --- | --- | --- |
| 滑块按钮 | `#nc_1_n1z` | 宽 `42px` |
| 滑轨 | `#nc_1_n1t` | 宽 `300px` |

标准滑动距离固定按可用轨道宽度计算：

```text
distance = track.width - button.width
         = 300px - 42px
         = 258px
```

不可把 `300px` 当作标准拖动距离。`258px` 是标准 NC 的可用滑轨距离；主引擎鼠标事件会按第 3.3 节在该距离基础上追加受控尾部超调，但页面滑块控件自身仍受轨道边界钳位。

查找顺序和约束固定如下：

1. 在主 frame 和所有 iframe 中，优先查找同一 frame 内同时可见的 `#nc_1_n1z` 与 `#nc_1_n1t`。
2. 仅在精确选择器组合未找到时，才按现有顺序使用宽松选择器。
3. 按钮与轨道必须同时可见且位于同一 frame；不可跨 frame 拼接元素。

主引擎按钮选择器顺序：

```text
#nc_1_n1z
.nc_iconfont
.btn_slide
#scratch-captcha-btn
.scratch-captcha-slider .button
```

主引擎轨道选择器顺序：

```text
#nc_1_n1t
.nc_scale
.nc_1_n1t
```

备用引擎必须精确等待可见的 `#nc_1_n1z`。轨道选择器顺序为：

```text
#nc_1_n1t
.nc_scale
#nc_1__scale_text
.nc-lang-cnt
#nc_1_wrapper
.nc_wrapper
```

刮刮乐验证码继续通过 `scratch-captcha`、`scratch-captcha-btn` 或 `scratch-captcha-slider` 标记识别，并只滑标准距离的 `25%–35%`。不得把这条降级兼容逻辑用于标准 NC DOM。

## 3. 主引擎行为

主引擎使用 Playwright 和账号现有的持久化浏览器上下文，最多执行 3 次滑块尝试。

### 3.1 页面准备

- 浏览器总生命周期上限为 `45s`。
- 页面导航等待 `domcontentloaded`，导航超时为 `10s`；导航异常只记录告警并继续检查页面。
- 页面加载后随机等待 `0.3–0.8s`，移动鼠标到 `(640, 360)`，滚动 `200–500px`，并保留现有短暂停顿。
- 页面包含“抱歉，页面访问出现了问题”时，判定验证链接过期。
- 页面包含 `STATUS_BREAKPOINT` 或“崩溃”时，判定验证页崩溃。
- 页面准备完成后、首次滑动前必须先判定页面类型：只有同一 frame 内存在可见的滑块按钮和轨道时才进入滑动逻辑。
- 如果没有可见滑块，并且任一 frame 的可见正文直接显示“验证失败”“安全验证未通过”“请求/加载失败”“系统繁忙”“服务/网络/页面异常”“请稍后重试”或对应英文错误提示，则判定为无可验证滑块的直接错误页，立即停止自动验证。
- 直接错误页不得通过点击错误框、reload 或备用引擎强行转成滑块尝试；只有已经实际拖动过滑块后出现的 `.errloading` 才继续按第 5 节恢复。
- 拖动前必须保存所有域上的旧 `x5sec` 值，供严格成功判定使用。

### 3.2 距离计算

距离计算顺序固定为：

1. 用 DOM `getBoundingClientRect()` 计算 `track.width - button.width`。
2. DOM 计算不可用时，用 Playwright bounding box 计算同一差值。
3. 两者均不可用时，主引擎保留 `220–259px` 的现有降级距离。
4. 仅刮刮乐场景再乘 `0.25–0.35`。

标准 NC 几何信息存在时，必须使用精确差值，不得随机化距离。

### 3.3 拖动轨迹

主引擎轨迹冻结为以下行为：

- 按钮按下前，从按钮左侧附近自然接近，再悬停、对准按钮中心并停顿。
- 按下后使用随机的 `60–90` 个高层轨迹点（相邻锚点之间至少一个连续鼠标事件，单段事件间隔仍不得超过 `15ms`）。
- 轨迹分为加速、匀速、减速三段；Y 轴按连续、非线性的完整 S 形曲线移动，峰峰值精确为实际滑轨高度的 `1/2`。高层锚点之间必须以不超过 `15ms` 的连续鼠标事件连接；按下到释放期间不得出现可感知的静止停顿或中段确认停顿。
- 标准 NC 先按精确可用距离计算轨道终点，再让鼠标最终 X 随机超出 `4–20px`；页面滑块控件必须仍受自身轨道边界限制，不得越出可见轨道。
- 保留每个锚点的非均匀随机时长权重，并按真实墙钟时间补偿，使移动阶段处于 `0.55–1.05s` 目标窗口；该时长必须由持续移动分配，不能用锚点后的长等待填充。
- 顺序固定为 `mouse down → 分段移动 → mouse up → 兼容性 click 事件`。
- 标准 NC 不得添加回拉；仅允许上述受控的鼠标尾部超调。

拖动完成后保留 `800ms` 等待，再进入严格成功检查。

## 4. 严格成功条件

Token 风控滑块只有同时满足以下两个条件才算成功：

1. 浏览器上下文出现相对拖动前快照全新的、非空的 `x5sec`；旧值不得重复计为成功。
2. 当前页面已经离开 punish/captcha URL。

以下 URL 标记任一存在时，仍视为停留在验证页：

```text
punish
x5step=2
action=captcha
purecaptcha
/captcha
```

`.nc-container` 消失、滑块隐藏、成功图标出现或 frame 断开都不能单独证明 Token 风控成功。严格路径必须以“新 `x5sec` + 离开验证 URL”为准。

严格检查期间，只要出现明确失败控件就立即按失败处理。主引擎拖动后最多等待 `5s` 进行严格确认；完成拖动后还会以 `250ms` 间隔等待新 Cookie，最长 `15s`。成功后收集浏览器上下文当前的 `x5*` Cookie，确保合并的是新签发的 `x5sec`，再合并回原 Cookie 字符串。

非 Token 场景调用通用 `solveSlider` 时，继续保留现有的可见成功标记或 `.nc-container` 消失判定；不得把该宽松判定用于 Token 风控路径。

### 4.1 验证后的 Cookie 写回

引擎成功并释放浏览器配置后，适配层会重新打开同一配置读取已落盘的 Cookie，再写回账号凭证。写回规则固定如下：

1. 以验证前的完整凭证（扁平 Cookie 与已保存的作用域快照）为底，只更新或新增 Cookie，不得用浏览器配置的内容整体替换。注入的登录 Cookie 没有有效期，重新打开后不存在属于正常现象，不代表已失效。
2. 只有浏览器配置中的 `x5sec` 与引擎本次返回值相同时，才采用其中的 Cookie；否则视为更早的残留，只合并引擎返回值。
3. 同名 Cookie 按 Domain、Path 和分区键区分；其他域名的 Cookie 原样保留。浏览器给出新的 `x5*` Cookie 时，移除闲鱼域名下的同名旧值。
4. 验证期间账号凭证已被重新登录等流程替换时，放弃写回。

## 5. 失败识别与恢复

明确失败控件固定为以下前三项：

```text
#nc_1_refresh1
.nc_iconfont.btn_refresh
.errloading
```

点击恢复时按以下优先级查找：

```text
#nc_1_refresh1
.nc_iconfont.btn_refresh
.errloading
[class*='refresh']
```

`.nc-container` 只能在其文本包含下列失败/重试词之一时点击：

```text
重试  刷新  失败  retry  refresh  failed
```

禁止无条件点击初始 `.nc-container`，因为这可能误触发拖动。

恢复状态机固定如下：

1. 已完成一次拖动后出现失败提示时，优先点击可见的失败/刷新控件，直接让平台生成新滑块。
2. 控件可能延迟出现，首次未找到时最多短暂等待 `800ms` 并轮询；该等待期间不得刷新页面。
3. 点击后最多等待 `4s`，确认按钮和轨道重新出现，且按钮回到轨道起点 `±3px` 内。
4. 已完成一次拖动后的点击恢复失败或滑块未归位时，保留当前失败现场并结束本次滑块流程，不得重载原页面。
5. 仅首次页面准备阶段尚未实际拖动、且又不属于第 3.1 节直接错误页时，保留重载恢复：重载等待 `domcontentloaded`，单次超时最多 `8s`；重载后最多等待 `5s` 确认滑块归位。
6. 主引擎两次尝试之间保留 `1–2s` 随机等待；总尝试次数保持 3 次。

不得用“元素重新出现”替代“元素重新出现且按钮回到原点”的确认。

## 6. 引擎编排

固定执行顺序为：

```text
Playwright 主引擎
  → 链接过期时，关闭当前持久化上下文后重新获取链接并重试主引擎
  → 主引擎发生非链接过期失败时，按配置进入直接 Chromium/CDP 备用引擎
  → 备用引擎仍必须取得新的 x5sec 才能成功
```

约束如下：

- 获取新验证链接的 provider 不得在主引擎持有同账号持久化 profile 锁时调用，避免同账号锁死。
- 过期链接最多触发现有的 2 次链接刷新；最终仍过期时直接失败，不把过期 URL 交给备用引擎重放。
- 主引擎判定为“没有可见滑块的直接错误页”时立即失败，不刷新链接，也不进入直接 Chromium/CDP 备用引擎。
- 进入备用引擎前可再获取一次新链接和更新后的 Cookie。
- `CAPTCHA_REAL_MOUSE=true` 在当前 Go/Docker 实现中只记录物理鼠标不可用，并继续备用逻辑；不得假装已启用物理鼠标。
- `CAPTCHA_DRISSIONPAGE_FALLBACK_ENABLED` 默认为启用。
- 备用引擎成功返回的引擎标识保持为 `drissionpage`，虽然底层实现是直接 Chromium + CDP。
- `CAPTCHA_IGNORE_CERT_ERRORS` 默认关闭。仅当运行环境存在 TLS 检查代理、且诊断明确记录
  Alibaba 风控资源出现 `ERR_CERT_AUTHORITY_INVALID` 时，才允许显式设为 `true`；此时主引擎和
  备用 Chromium 都追加 `--ignore-certificate-errors`，HTTP 客户端仍保持正常证书校验。该开关
  必须记录在部署配置中，不能默认开启或静默改变。
- `CAPTCHA_BROWSER_PROXY` 默认未设置，Chromium 保留操作系统代理配置。仅当诊断确认系统代理的
  Fake-IP 或 PAC 路径使 Alibaba 风控资源不能作为脚本加载时，可显式设置为无凭证的
  `http://`、`https://`、`socks4://` 或 `socks5://` 代理地址；主引擎与备用 Chromium 必须同时追加
  相同的 `--proxy-server`。该开关不得接受代理凭证、查询或片段，也不得记录其值或改变非浏览器 HTTP 客户端。
- 账号级 IP 代理（2026-12-13 经用户在当次任务中明确授权，仅限本条）：账号绑定了 IP 代理时，主引擎（Playwright 池与持久化 Profile）
  与备用 Chromium 的 `--proxy-server` 都必须改为该账号的本地无认证中继地址（`http://127.0.0.1:<端口>`，代理凭证只存在于中继进程内，
  不得出现在启动参数、日志或页面里），并覆盖 `CAPTCHA_BROWSER_PROXY`；账号绑定了代理但中继无法启动时必须放弃启动，禁止回落直连。
  账号未绑定代理时，所有参数、环境变量行为与上文完全一致。备用引擎对 `token_captcha_fallback.go` 的唯一改动是在
  `fallbackChromiumArgs` 返回后追加这一参数，轨迹、选择器、时序、重试和成功判据均未改变；实现与测试见 `internal/browser/account_proxy.go`。
- 初始化时必须从随包 Chromium 实测 UA 和 Client Hints。无头上下文只允许把 legacy UA 中的
  `HeadlessChrome/<实际版本>` 规范化为 `Chrome/<相同实际版本>`；不得伪造版本、操作系统或移动端
  状态。有头上下文不覆盖 Chromium 原生 UA。Playwright 主引擎必须同时使用 context `userAgent`
  和导航前保持连接的页面级 `Emulation.setUserAgentOverride`，后者携带从实际 Chromium 读取并去除
  无头品牌、去重后的 `userAgentMetadata`；只设置 context `userAgent` 不合格，因为其默认
  `Sec-CH-UA` 和 `navigator.userAgentData` 仍可能包含 `HeadlessChrome`。非浏览器 HTTP 请求使用同一份
  规范化运行时指纹。

## 7. 备用引擎行为

备用引擎直接启动 Chromium，通过 `DevToolsActivePort` 连接 CDP，不改用 Playwright 的常规 launch 流程。它必须：

- 与主引擎使用同一账号持久化 profile 目录。
- 保持账号级互斥和全局续期槽位控制。
- 启动前清理现有 singleton 文件和 `DevToolsActivePort`，退出后再次清理 singleton 文件。
- 保留 `--remote-debugging-port=0`、`--window-size=1920,1080`、`--lang=zh-CN`、`--disable-blink-features=AutomationControlled` 等现有启动参数。
- headless 时使用 `--headless=new`。
- 直接 Chromium 必须同时携带与当前 Playwright runtime 匹配的兼容启动参数集合（包括后台网络、扩展、Storage 分区、渲染器后台化、SwiftShader 等参数），否则通过 CDP 访问默认上下文的 Cookie Storage 可能无响应；该集合必须随 Playwright runtime 升级同步核对。
- 备用引擎对默认上下文执行 Cookie 清理、注入和读取时，每次操作最多等待 `5s`；超时必须中止当前备用引擎流程并释放浏览器，不得无限阻塞续期协程。
- headless 时必须在导航前通过 `--user-agent` 应用同版本、已去除 `HeadlessChrome` 标记的运行时 UA；
  有头模式不得追加该覆盖。Chromium 原生 Client Hints 必须继续保留，且不得出现 `HeadlessChrome`。
- 默认总超时为 `25s`，可由现有环境变量控制；导航超时为 `15s`。

备用距离规则固定如下：

1. 按钮和轨道 bounding box 都存在时，精确使用 `track.width - button.width`；标准 DOM 必须得到 `258px`。
2. 仅轨道宽度可用时，保留基于轨道宽度的 `70%–90%` 加 `-20–20px` 偏移，并限制在 `200–600px`。
3. 轨道几何信息不可用时，才按 viewport 宽度使用现有随机范围。

备用引擎保留 3 种尝试模式：

| 尝试 | 计划移动时间 | 轨迹点数 | 特征 |
| --- | --- | --- | --- |
| 第 1 次 | `1.5–4s` | `60–150` | 常规 |
| 第 2 次 | `0.9–1.3s` | `30–60` | 急促，按下/释放等待更短 |
| 第 3 次 | `1–2s` | `50–90` | 常规 |

备用轨迹保留现有加速、匀速、减速、犹豫、Y 轴趋势与抖动、偶发轻微超调及回正、清洗和重采样行为。这个行为与主引擎“不得超调”的规则不同，不得相互替换。每次失败后复用第 5 节的恢复流程，最多尝试 3 次；成功仍要求新的 `x5sec` 且已经离开 punish/captcha URL。

## 8. 诊断日志

以下诊断字段属于冻结行为，不得删除或降级：

- 页面 URL 和 frame URL，且必须去掉 query 与 fragment，避免日志泄露验证参数。
- 按钮、轨道 bounding box 和 class。
- 计算出的滑动距离。
- 轨迹点数、计划时长/延时、目标移动时长、真实移动时长和总耗时。
- 最终 `left`、最终 class 或最终 X 偏移。
- 失败时的按钮 style/class、轨道 class、可见重试选择器和重试文本。
- 恢复方式是 `click` 还是 `reload`、所用选择器以及是否重新归位。
- 诊断包的 `page_state` 必须保留页面实际看到的 `navigator.userAgent`、`navigator.webdriver`、
  `navigator.userAgentData` 基础字段及可读取的 high-entropy values，用于识别 UA/Client Hints 矛盾。
- 自动滑块最终失败时，错误文本和 `token 风控滑块处理失败` 日志的 `verification_url` 字段必须包含最后实际使用的完整验证地址（包括 query），供用户复制到本机浏览器手动验证。此字段是仅在最终失败时提供的人工接管信息；常规页面/frame 诊断日志仍必须去掉 query 与 fragment。

页面可能被浏览器扩展注入大量无关 DOM。当前仅把下列注入作为诊断信息记录，不允许它们改变滑块定位、距离或成功判定：

| 工具 | DOM 标记 |
| --- | --- |
| Requestly | `rq-implicit-test-rule-widget` |
| PikPak | `#__PIKPAK_EXTENSION__` |
| DeepL | `deepl-input-controller` |
| 沉浸式翻译 | `#immersive-translate-browser-popup` |

## 9. 必须保留的验证

任何获得用户明确授权的滑块改动，都必须至少保持以下验证通过：

```bash
go test ./internal/browser
go test ./internal/engine ./internal/account ./internal/server
go build ./cmd/server
go vet ./internal/browser ./internal/engine ./internal/account ./internal/server ./cmd/server
```

同时必须保留直接 Chromium 集成场景：

- 主引擎首次滑动成功。
- 主引擎首次失败并隐藏滑块，点击 `.errloading` 恢复后第二次成功。
- 直接 Chromium/CDP 备用引擎使用同一恢复流程后成功。
- 没有可见滑块、只显示直接错误提示的真实 Chromium 页面必须被识别，并且不得进入滑动或备用引擎。
- 标准 `300px` 轨道与 `42px` 按钮得到精确 `258px`。
- 旧 `x5sec` 不得判成功，新 `x5sec` 才能判成功。
- 重新打开浏览器配置后注入的登录 Cookie 已丢失、只剩带有效期的 Cookie；适配层测试须证明此时登录凭证仍完整保留。
- 主 Playwright 无头上下文和直接 Chromium/CDP 无头上下文的 HTTP `User-Agent`、`Sec-CH-UA`、
  `navigator.userAgent`、`navigator.userAgentData` 都不得出现 `HeadlessChrome`/`headless` 标记，UA 中
  的 Chrome 完整版本必须与随包 Chromium 一致。

不得删除、跳过、弱化或改写断言来让行为变化通过测试。

## 10. 唯一变更流程

### 2026-08-13 当前授权变更

用户明确要求改变“未找到滑块时仍执行失败恢复/备用引擎”和“最终失败日志只保留脱敏页面地址”的既有契约。原因是风控页有时只显示平台错误信息而没有可操作滑块，继续 reload、拖动或切换引擎没有验证意义且会增加风控；而真实滑块自动处理失败时，用户需要完整地址在本机浏览器中接管验证。本规范第 3.1、6、8、9 节已同步纳入新的页面分类、编排、日志和集成验证要求。

### 2026-08-17 当前授权变更

用户明确要求解决无头 Chromium 指纹暴露 `HeadlessChrome` 的问题。此前随包 Chromium 在服务端
风控页中实测返回 `HeadlessChrome/149.0.7827.55`，会让 HTTP UA 与正常桌面 Chromium 身份不同。
本规范第 6 至 9 节同步加入了只移除无头产品标记、保留实际版本与 Client Hints、覆盖主/备用引擎、
并在诊断包及真实 Chromium 集成测试中核验页面实际指纹的契约。

### 2026-08-17 主引擎轨迹授权变更

用户明确要求主引擎避免固定、流畅且稳定的短时拖动，因为这类动作在实际风控页上缺少人工操作的
确认节奏。第 3.3 节据此从固定 6 点和 `480–900ms` 调整为 `8–12` 个单调前进点、一次中段停顿及
`1.1–2.1s` 墙钟窗口。用户随后明确要求 Y 轴不能只是微扰，因此该节补充为使用实际滑轨半高的连续
非线性 S 形纵向范围。用户随后明确要求 X 轴也不能每次精确落点，因此末点改为在精确可用距离外随机 `4–20px` 的受控鼠标超调，页面控件仍由轨道边界钳位。距离计算、事件顺序、严格成功判定及备用引擎均保持不变。

### 2026-08-18 主引擎连续拖动授权变更

用户在实际风控页观察到主引擎呈现逐段拖动效果，明确要求按下后必须一口气连续拖至终点。第 3.3 节据此移除中段确认停顿：保留原有高层曲线锚点、三段速度形状、完整 S 形纵向范围、受控鼠标超调和 `1.1–2.1s` 墙钟窗口，但将锚点间移动展开为最大间隔 `30ms` 的连续事件流。距离计算、成功判定、失败恢复、Cookie 处理和备用引擎保持不变。

### 2026-08-18 主引擎提速授权变更

用户在有头模式观察后明确要求主引擎滑动速度提高一倍。第 3.3 节据此将按下到释放的目标窗口从 `1.1–2.1s` 缩短为 `0.55–1.05s`，并将连续事件最大间隔从 `30ms` 收紧为 `15ms`。非匀速节奏、三段速度形状、完整 S 形纵向范围、受控鼠标超调、距离计算、成功判定、失败恢复、Cookie 处理和备用引擎保持不变。

### 2026-10-19 主引擎轨迹点数授权变更

用户明确要求并授权把主引擎高层轨迹点数提高到 60 个以上，原因是 8–12 个锚点的稀疏轨迹在风控页上缺少人工拖动应有的采样密度。第 3.3 节据此将高层锚点数从 `8–12` 调整为 `60–90`，并把锚点间微移动的最少事件数从 2 降为 1：锚点已足够密集，不再额外插值，避免真实 CDP 事件总数翻倍而拖慢墙钟时间。锚点相对时长权重按点数等比缩小，使计划时长仍保持原量级。非匀速节奏、三段速度形状、完整 S 形纵向范围、`4–20px` 受控鼠标超调、`0.55–1.05s` 目标窗口、距离计算、成功判定、失败恢复、Cookie 处理和备用引擎保持不变。真实 Chromium 集成断言的最小事件数同步从 8 提高到 60，墙钟范围断言未放宽。

### 2026-10-19 页面初始化脚本授权变更

用户参考开源 `stealth.min.js` 要求更新 `internal/browser/stealth.go`，同时明确不得改动浏览器 UA，并要求与主引擎 UA 归一化无冲突。随后用户又明确授权加入图形厂商、逻辑核数、编解码与插件处理，并放开原测试对这些项的禁令。`stealth.go` 因此在原有 webdriver 与驱动全局变量清理之外：

- 仅在检测到缺失或矛盾时补齐 `window.chrome`（app、csi、loadTimes、runtime）、通知权限状态、窗口外框尺寸、空 `languages` 和空插件列表（Chrome 内置 PDF 查看器）；
- 把 WebGL 未遮蔽厂商与渲染器固定为 `Intel Inc.` / `Intel Iris OpenGL Engine`，`hardwareConcurrency` 固定为 `4`，并让常见 H.264、AAC、MP3 格式的 `canPlayType` 返回 `probably`。

脚本仍不得出现 `userAgent`、`userAgentData`、`Sec-CH`、`vendor`、平台、`deviceMemory`、Canvas、WebRTC 与随机数相关代码，由单元测试和真实 Chromium 集成测试（UA 与 Client Hints 不变）共同保证；第 6 节的 UA 归一化与页面级 Emulation 覆盖保持不变。

### 2026-08-18 滑动失败直接重试授权变更

用户明确要求滑动后出现平台失败提示时，不得刷新验证页；必须点击失败按钮，让平台在当前页重新生成滑块后直接进行下一次拖动。第 5 节据此限制已完成拖动后的恢复路径为按钮点击与归位确认：找不到失败按钮或点击后滑块未归位时结束本次流程并保留现场。首次页面准备尚未实际拖动时的既有重载恢复保留。

### 2026-12-24 验证后 Cookie 写回授权变更

用户明确授权修正滑块成功后的 Cookie 持久化。原实现在滑块引擎退出后重新打开浏览器配置，并用读到的 Cookie 整体替换账号凭证；而注入的登录 Cookie 没有有效期，Chromium 关闭时即丢弃（本地 Chromium 实测重新打开后只剩带有效期的 `x5sec`），登录凭证因此可能被清空。第 4.1 节据此新增写回契约。引擎顺序、Cookie 注入、新 `x5sec` 判定、浏览器配置的互斥与释放时机、滑块选择器、距离、轨迹和时序保持不变，第 1 节列出的受保护文件均未改动。

只有用户在当前任务中明确点名要求修改滑块认证时，才允许触碰冻结范围。获得授权后也必须在同一个变更中：

1. 说明要改变本文哪一条冻结契约及原因。
2. 同步更新实现、单元测试、真实 Chromium 集成测试和本文。
3. 完成第 9 节验证并报告结果。
4. 不得把一次授权推定为后续任务的持续授权。

没有上述明确授权时，遇到与滑块相关的需求或测试失败，应停止修改滑块代码，保留现场并向用户说明冲突。
