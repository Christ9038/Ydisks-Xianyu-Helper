package ydcli

import "net/http"

// bodyKind 描述命令提交请求体的方式。
type bodyKind int

const (
	// bodyNone 表示命令不提交请求体。
	bodyNone bodyKind = iota
	// bodyFile 表示请求体来自 --file 指定的 JSON 文件或标准输入。
	bodyFile
	// bodyOptionalFile 表示 --file 可省略。
	bodyOptionalFile
	// bodyFields 表示请求体由命令参数按字段拼装为 JSON。
	bodyFields
	// bodyMultipart 表示请求体由 --field 和 --attach 组成 multipart 表单。
	bodyMultipart
)

// bodyField 描述一个由命令参数填充的 JSON 请求字段。
type bodyField struct {
	// flag 是命令行参数名（不含 --）。
	flag string
	// name 是 JSON 字段名。
	name string
	// required 表示缺省时命令直接报用法错误。
	required bool
	// number 表示字段按整数编码。
	number bool
	// boolean 表示字段按布尔值编码，只接受 true 或 false。
	boolean bool
	// allowEmpty 表示显式给出空值时原样发送空字符串，用于清除备注。
	allowEmpty bool
}

// command 是一条“命令词 → 单次 HTTP 请求”的静态映射；每条命令最多发出一次请求。
type command struct {
	// name 是空格分隔的命令词。
	name string
	// method 是 HTTP 方法。
	method string
	// path 是 OpenAPI 路径模板，{x} 占位符按顺序由位置参数填充。
	path string
	// query 是允许透传的查询参数名。
	query []string
	// body 是请求体方式。
	body bodyKind
	// fields 是 bodyFields 模式下的字段定义。
	fields []bodyField
	// dangerous 表示会产生对外或不可撤销的影响，必须带 --yes 才真正发送。
	dangerous bool
	// scope 是服务端要求的令牌权限，仅用于帮助文本；实际授权由服务端裁决。
	scope string
	// help 是一行用途说明。
	help string
}

// commands 是命令行支持的全部业务命令；契约测试保证每条都存在于 api/openapi.yaml。
var commands = []command{
	{name: "auth status", method: http.MethodGet, path: "/api/v1/token-info", scope: "任意", help: "查看当前令牌的前缀、权限和写预算"},

	{name: "accounts list", method: http.MethodGet, path: "/api/v1/accounts/details", scope: "accounts:read", help: "账号列表"},
	{name: "accounts status", method: http.MethodGet, path: "/api/v1/accounts/runtime-status", scope: "accounts:read", help: "账号在线状态"},
	{name: "accounts get", method: http.MethodGet, path: "/api/v1/accounts/{cid}", scope: "accounts:read", help: "单个账号摘要"},
	{name: "accounts auto-confirm get", method: http.MethodGet, path: "/api/v1/accounts/{cid}/auto-confirm", scope: "accounts:manage", help: "读取自动发货（auto_confirm）与自动确认发货（auto_consign）开关"},
	{name: "accounts auto-confirm set", method: http.MethodPut, path: "/api/v1/accounts/{cid}/auto-confirm", body: bodyFields, dangerous: true, scope: "accounts:manage", help: "开关自动发货（--auto_confirm）与自动确认发货（--auto_consign），直接影响付款订单", fields: []bodyField{
		{flag: "auto_confirm", name: "auto_confirm", required: true, boolean: true},
		{flag: "auto_consign", name: "auto_consign", boolean: true},
	}},
	{name: "accounts pause get", method: http.MethodGet, path: "/api/v1/accounts/{cid}/pause-duration", scope: "accounts:manage", help: "读取账号自动化暂停状态"},
	{name: "accounts pause set", method: http.MethodPut, path: "/api/v1/accounts/{cid}/pause-duration", body: bodyFields, dangerous: true, scope: "accounts:manage", help: "暂停账号的自动发货、赠品与账号任务若干分钟（0 到 1440，0 取消暂停）", fields: []bodyField{
		{flag: "pause_duration", name: "pause_duration", required: true, number: true},
	}},
	{name: "accounts remark", method: http.MethodPut, path: "/api/v1/accounts/{cid}/remark", body: bodyFields, scope: "accounts:manage", help: "设置账号备注（--remark '' 清除）", fields: []bodyField{
		{flag: "remark", name: "remark", required: true, allowEmpty: true},
	}},
	{name: "accounts set-enabled", method: http.MethodPut, path: "/api/v1/accounts/{cid}/status", body: bodyFields, dangerous: true, scope: "accounts:manage", help: "启用或停用账号（启用会连接闲鱼，停用后不再回复和发货）", fields: []bodyField{
		{flag: "enabled", name: "enabled", required: true, boolean: true},
	}},

	{name: "orders list", method: http.MethodGet, path: "/api/v1/orders", query: []string{"cookie_id", "status", "search", "page", "page_size"}, scope: "orders:read", help: "订单分页列表"},
	{name: "orders get", method: http.MethodGet, path: "/api/v1/orders/{order_id}", scope: "orders:read", help: "订单详情"},
	{name: "orders confirm-shipment", method: http.MethodPost, path: "/api/v1/orders/{order_id}/confirm-shipment", dangerous: true, scope: "orders:ship", help: "内容已交付买家后登记闲鱼确认发货（不核实送达，由调用方保证；只排队，稍后用 orders get 查结果）"},

	{name: "chat sessions", method: http.MethodGet, path: "/api/v1/chat/sessions", query: []string{"account_id", "cursor", "stored_cursor", "limit"}, scope: "chat:read", help: "会话列表（需要 --account_id）"},
	{name: "chat messages", method: http.MethodGet, path: "/api/v1/chat/messages", query: []string{"account_id", "chat_id", "cursor", "before_id", "limit"}, scope: "chat:read", help: "会话消息（需要 --account_id --chat_id）"},
	{name: "chat items", method: http.MethodGet, path: "/api/v1/chat/items", query: []string{"account_id", "chat_id", "role", "query", "page"}, scope: "chat:read", help: "会话对方或本账号的在售商品（会请求闲鱼；需要 --account_id --chat_id --role peer|self）"},
	{name: "chat quick-replies list", method: http.MethodGet, path: "/api/v1/chat/quick-replies", query: []string{"account_id"}, scope: "chat:read", help: "快捷回复列表（需要 --account_id）"},
	{name: "chat quick-replies add", method: http.MethodPost, path: "/api/v1/chat/quick-replies", body: bodyFile, scope: "chat:manage", help: "新增快捷回复"},
	{name: "chat quick-replies delete", method: http.MethodDelete, path: "/api/v1/chat/quick-replies/{quick_reply_id}", query: []string{"account_id"}, dangerous: true, scope: "chat:manage", help: "删除快捷回复（需要 --account_id）"},
	{name: "chat notes get", method: http.MethodGet, path: "/api/v1/chat/buyer-notes/{buyer_id}", query: []string{"account_id"}, scope: "chat:read", help: "读取买家备注（需要 --account_id）"},
	{name: "chat notes set", method: http.MethodPut, path: "/api/v1/chat/buyer-notes/{buyer_id}", body: bodyFields, scope: "chat:manage", help: "保存买家备注（--content '' 清除）", fields: []bodyField{
		{flag: "account_id", name: "account_id", required: true},
		{flag: "content", name: "content", required: true, allowEmpty: true},
	}},
	{name: "chat send", method: http.MethodPost, path: "/api/v1/chat/messages", body: bodyFields, dangerous: true, scope: "chat:send", help: "向买家发送一条文字消息", fields: []bodyField{
		{flag: "account_id", name: "account_id", required: true},
		{flag: "chat_id", name: "chat_id", required: true},
		{flag: "peer_user_id", name: "peer_user_id", required: true},
		{flag: "text", name: "text", required: true},
		{flag: "item_id", name: "item_id"},
	}},
	{name: "chat takeover", method: http.MethodPut, path: "/api/v1/chat/manual-takeover/{cookie_id}", body: bodyFields, scope: "chat:takeover", help: "调整账号级人工介入暂停设置", fields: []bodyField{
		{flag: "minutes", name: "manual_takeover_minutes", number: true},
		{flag: "scope", name: "manual_takeover_scope"},
		{flag: "merge_seconds", name: "reply_merge_seconds", number: true},
	}},
	{name: "chat handoff", method: http.MethodPut, path: "/api/v1/chat/sessions/handoff", body: bodyFields, scope: "chat:takeover", help: "按真实账号和会话转 human 或 ai；不发送消息", fields: []bodyField{
		{flag: "account_id", name: "account_id", required: true},
		{flag: "chat_id", name: "chat_id", required: true},
		{flag: "mode", name: "mode", required: true},
		{flag: "version", name: "version", required: true},
	}},

	{name: "items list", method: http.MethodGet, path: "/api/v1/items", query: []string{"cookie_id"}, scope: "items:read", help: "本地商品列表"},
	{name: "items get", method: http.MethodGet, path: "/api/v1/items/{cookie_id}/{item_id}", scope: "items:read", help: "商品详情"},
	{name: "items sync", method: http.MethodPost, path: "/api/v1/items/get-all-from-account", body: bodyFields, dangerous: true, scope: "items:read", help: "从闲鱼全量同步一个账号的商品到本地（会请求闲鱼）", fields: []bodyField{
		{flag: "cookie_id", name: "cookie_id", required: true},
		{flag: "page_size", name: "page_size", number: true},
		{flag: "max_pages", name: "max_pages", number: true},
	}},
	{name: "items sync-page", method: http.MethodPost, path: "/api/v1/items/get-by-page", body: bodyFields, dangerous: true, scope: "items:read", help: "从闲鱼同步一页商品到本地（会请求闲鱼）", fields: []bodyField{
		{flag: "cookie_id", name: "cookie_id", required: true},
		{flag: "page_number", name: "page_number", number: true},
		{flag: "page_size", name: "page_size", number: true},
	}},
	{name: "items stock get", method: http.MethodGet, path: "/api/v1/items/{cookie_id}/{item_id}/stock", scope: "items:read", help: "读取平台库存（会请求闲鱼）"},
	{name: "items stock set", method: http.MethodPut, path: "/api/v1/items/{cookie_id}/{item_id}/stock", body: bodyFile, dangerous: true, scope: "items:manage", help: "修改平台库存（会请求闲鱼）"},
	{name: "items images replace", method: http.MethodPut, path: "/api/v1/items/{cookie_id}/{item_id}/images", body: bodyMultipart, dangerous: true, scope: "items:manage", help: "替换原商品的全部图片（--attach images=文件，可重复）"},
	{name: "items multi-spec set", method: http.MethodPut, path: "/api/v1/items/{cookie_id}/{item_id}/multi-spec", body: bodyFields, dangerous: true, scope: "items:manage", help: "设置本地多规格开关", fields: []bodyField{
		{flag: "enabled", name: "is_multi_spec", required: true, boolean: true},
	}},
	{name: "items multi-quantity set", method: http.MethodPut, path: "/api/v1/items/{cookie_id}/{item_id}/multi-quantity-delivery", body: bodyFields, dangerous: true, scope: "items:manage", help: "设置历史多数量发货标记（已弃用：发货始终按购买数量，不读取该标记）", fields: []bodyField{
		{flag: "enabled", name: "multi_quantity_delivery", required: true, boolean: true},
	}},
	{name: "items publish", method: http.MethodPost, path: "/api/v1/items/publish", body: bodyMultipart, dangerous: true, scope: "items:publish", help: "发布单个商品（--field k=v --attach images=文件）"},
	{name: "items unpublish", method: http.MethodPost, path: "/api/v1/items/{cookie_id}/{item_id}/unpublish", dangerous: true, scope: "items:unpublish", help: "平台下架一个商品"},
	{name: "items category", method: http.MethodPost, path: "/api/v1/items/publish-categories/recommend", body: bodyFields, scope: "items:read", help: "推荐发布类目（会请求一次闲鱼）", fields: []bodyField{
		{flag: "cookie_id", name: "cookie_id", required: true},
		{flag: "keyword", name: "keyword", required: true},
	}},
	{name: "items batch preview", method: http.MethodPost, path: "/api/v1/items/publish-batches/preview", body: bodyMultipart, scope: "items:publish", help: "上传表格预览批量铺货（--attach file=表格）"},
	{name: "items batch start", method: http.MethodPost, path: "/api/v1/items/publish-batches", body: bodyFile, dangerous: true, scope: "items:publish", help: "启动已预览的批次"},
	{name: "items batch list", method: http.MethodGet, path: "/api/v1/items/publish-batches", query: []string{"limit"}, scope: "items:read", help: "批次列表"},
	{name: "items batch get", method: http.MethodGet, path: "/api/v1/items/publish-batches/{batch_id}", scope: "items:read", help: "批次进度"},
	{name: "items batch cancel", method: http.MethodPost, path: "/api/v1/items/publish-batches/{batch_id}/cancel", dangerous: true, scope: "items:publish", help: "取消批次"},
	{name: "items batch retry-failed", method: http.MethodPost, path: "/api/v1/items/publish-batches/{batch_id}/retry-failed", dangerous: true, scope: "items:publish", help: "重试批次失败行"},
	{name: "items batch result", method: http.MethodGet, path: "/api/v1/items/publish-batches/{batch_id}/result.csv", scope: "items:read", help: "下载批次结果 CSV"},
	{name: "items ai-settings get", method: http.MethodGet, path: "/api/v1/items/{cookie_id}/{item_id}/ai-settings", scope: "replies:manage", help: "读取商品 AI 设置"},
	{name: "items ai-settings set", method: http.MethodPut, path: "/api/v1/items/{cookie_id}/{item_id}/ai-settings", body: bodyFile, scope: "replies:manage", help: "保存商品 AI 设置"},

	{name: "replies keywords list", method: http.MethodGet, path: "/api/v1/reply-rules/{cid}/typed", scope: "replies:manage", help: "关键词规则列表"},
	{name: "replies keywords add", method: http.MethodPost, path: "/api/v1/reply-rules/{cid}/items", body: bodyFile, scope: "replies:manage", help: "新增关键词规则"},
	{name: "replies keywords update", method: http.MethodPut, path: "/api/v1/reply-rules/{cid}/typed/{id}", body: bodyFile, scope: "replies:manage", help: "修改关键词规则"},
	{name: "replies keywords delete", method: http.MethodDelete, path: "/api/v1/reply-rules/{cid}/typed/{id}", dangerous: true, scope: "replies:manage", help: "删除关键词规则"},
	{name: "replies items list", method: http.MethodGet, path: "/api/v1/reply-rules/items", scope: "replies:manage", help: "商品级回复列表"},
	{name: "replies items get", method: http.MethodGet, path: "/api/v1/reply-rules/items/{cookie_id}/{item_id}", scope: "replies:manage", help: "读取商品级回复"},
	{name: "replies items set", method: http.MethodPut, path: "/api/v1/reply-rules/items/{cookie_id}/{item_id}", body: bodyFile, scope: "replies:manage", help: "保存商品级回复"},
	{name: "replies items delete", method: http.MethodDelete, path: "/api/v1/reply-rules/items/{cookie_id}/{item_id}", dangerous: true, scope: "replies:manage", help: "删除商品级回复"},
	{name: "replies greetings list", method: http.MethodGet, path: "/api/v1/reply-rules/greetings", query: []string{"cookie_id"}, scope: "replies:manage", help: "商品首次回复列表"},
	{name: "replies greetings add", method: http.MethodPost, path: "/api/v1/reply-rules/greetings", body: bodyFile, scope: "replies:manage", help: "新增商品首次回复"},
	{name: "replies greetings update", method: http.MethodPut, path: "/api/v1/reply-rules/greetings/{id}", body: bodyFile, scope: "replies:manage", help: "修改商品首次回复"},
	{name: "replies greetings delete", method: http.MethodDelete, path: "/api/v1/reply-rules/greetings/{id}", dangerous: true, scope: "replies:manage", help: "删除商品首次回复"},
	{name: "replies greetings clear-records", method: http.MethodPost, path: "/api/v1/reply-rules/greetings/clear-records/{cookie_id}", dangerous: true, scope: "replies:manage", help: "清除首次回复记录（买家会再次收到首次回复）"},
	{name: "replies default list", method: http.MethodGet, path: "/api/v1/default-replies", scope: "replies:manage", help: "全部账号的默认回复"},
	{name: "replies default get", method: http.MethodGet, path: "/api/v1/default-replies/{cid}", scope: "replies:manage", help: "读取默认回复"},
	{name: "replies default set", method: http.MethodPut, path: "/api/v1/default-replies/{cid}", body: bodyFile, scope: "replies:manage", help: "保存默认回复"},
	{name: "replies default delete", method: http.MethodDelete, path: "/api/v1/default-replies/{cid}", dangerous: true, scope: "replies:manage", help: "删除默认回复"},
	{name: "replies default clear-records", method: http.MethodPost, path: "/api/v1/default-replies/{cid}/clear-records", dangerous: true, scope: "replies:manage", help: "清除默认回复记录（买家会再次收到默认回复）"},
	{name: "replies agent get", method: http.MethodGet, path: "/api/v1/agent-replies/{cookie_id}", scope: "replies:manage", help: "读取外部 Agent 回复设置"},
	{name: "replies agent set", method: http.MethodPut, path: "/api/v1/agent-replies/{cookie_id}", body: bodyFile, dangerous: true, scope: "replies:manage", help: "保存外部 Agent 回复设置"},
	{name: "replies agent test", method: http.MethodPost, path: "/api/v1/agent-replies/{cookie_id}/test", body: bodyFile, scope: "replies:manage", help: "向外部 Agent 发一次测试请求（不发给买家）"},
	{name: "replies ai list", method: http.MethodGet, path: "/api/v1/settings/ai-reply", scope: "replies:manage", help: "全部账号的 AI 回复设置"},
	{name: "replies ai get", method: http.MethodGet, path: "/api/v1/settings/ai-reply/{cookie_id}", scope: "replies:manage", help: "读取账号 AI 回复设置"},
	{name: "replies ai set", method: http.MethodPut, path: "/api/v1/settings/ai-reply/{cookie_id}", body: bodyFile, dangerous: true, scope: "replies:manage", help: "保存账号 AI 回复设置"},

	{name: "cards list", method: http.MethodGet, path: "/api/v1/cards", scope: "cards:read", help: "卡密组列表"},
	{name: "cards get", method: http.MethodGet, path: "/api/v1/cards/{card_id}", scope: "cards:read", help: "卡密组详情"},
	{name: "cards create", method: http.MethodPost, path: "/api/v1/cards", body: bodyFile, scope: "cards:manage", help: "新建卡密组（text、data、image 类型）"},
	{name: "cards update", method: http.MethodPut, path: "/api/v1/cards/{card_id}", body: bodyFile, scope: "cards:manage", help: "修改卡密组（整体覆盖：先 cards get 再提交；data 卡不改库存时省略 data_content）"},
	{name: "cards delete", method: http.MethodDelete, path: "/api/v1/cards/{card_id}", dangerous: true, scope: "cards:manage", help: "删除卡密组"},

	{name: "cards append", method: http.MethodPost, path: "/api/v1/cards/{card_id}/append-data", body: bodyFile, scope: "cards:manage", help: "向 data 类型卡密组追加库存"},
	{name: "cards sales", method: http.MethodGet, path: "/api/v1/cards/{card_id}/sale-records", query: []string{"status", "search", "page", "page_size"}, scope: "cards:read", help: "卡密售出记录（含卡密明文）"},
	{name: "orders delivered-cards", method: http.MethodGet, path: "/api/v1/orders/{order_id}/delivered-cards", scope: "cards:read", help: "订单已发卡密（含卡密明文）"},

	{name: "analytics dashboard", method: http.MethodGet, path: "/api/v1/analytics/dashboard", scope: "analytics:read", help: "账号、库存、订单总览"},
	{name: "analytics sales", method: http.MethodGet, path: "/api/v1/analytics/sales", query: []string{"start_date", "end_date", "timezone_offset_minutes"}, scope: "analytics:read", help: "销售额、已收与退货货款"},
	{name: "analytics orders", method: http.MethodGet, path: "/api/v1/analytics/orders", query: []string{"start_date", "end_date", "timezone_offset_minutes"}, scope: "analytics:read", help: "按日、状态、城市、商品的订单统计"},
	{name: "analytics valid-orders", method: http.MethodGet, path: "/api/v1/analytics/orders/valid", query: []string{"start_date", "end_date", "timezone_offset_minutes", "page", "page_size"}, scope: "analytics:read", help: "有效订单明细"},
	{name: "notifications list", method: http.MethodGet, path: "/api/v1/notifications/messages", scope: "notifications:read", help: "账号与通知渠道的绑定"},

	{name: "library images list", method: http.MethodGet, path: "/api/v1/library/images", scope: "library:read", help: "资源库图片列表"},
	{name: "library images upload", method: http.MethodPost, path: "/api/v1/library/images", body: bodyMultipart, scope: "library:manage", help: "上传资源库图片（--attach files=图片）"},
	{name: "library templates list", method: http.MethodGet, path: "/api/v1/library/product-templates", scope: "library:read", help: "商品模板列表"},
	{name: "library templates get", method: http.MethodGet, path: "/api/v1/library/product-templates/{template_id}", scope: "library:read", help: "商品模板详情"},
	{name: "library templates create", method: http.MethodPost, path: "/api/v1/library/product-templates", body: bodyFile, scope: "library:manage", help: "新建商品模板"},
	{name: "library templates update", method: http.MethodPut, path: "/api/v1/library/product-templates/{template_id}", body: bodyFile, scope: "library:manage", help: "修改商品模板（整体覆盖：先 get，改动后提交完整对象）"},
	{name: "library templates delete", method: http.MethodDelete, path: "/api/v1/library/product-templates/{template_id}", dangerous: true, scope: "library:manage", help: "删除商品模板"},
	{name: "library publish-preview", method: http.MethodPost, path: "/api/v1/library/product-templates/publish-preview", body: bodyFile, scope: "library:manage", help: "按模板和账号生成发布预检（不发布）"},

	{name: "automation issues", method: http.MethodGet, path: "/api/v1/automation-issues", scope: "automation:read", help: "待处理的自动化异常"},
	{name: "automation audit", method: http.MethodGet, path: "/api/v1/automation-audit-events", query: []string{"cookie_id", "status", "trigger_type", "run_id", "search", "page", "page_size"}, scope: "automation:read", help: "自动化审计记录"},
	{name: "automation resolve run", method: http.MethodPost, path: "/api/v1/automation-runs/{run_id}/resolve", body: bodyOptionalFile, dangerous: true, scope: "automation:manage", help: "处理一条异常运行"},
	{name: "automation resolve task", method: http.MethodPost, path: "/api/v1/automation-pending-tasks/{task_id}/resolve", body: bodyOptionalFile, dangerous: true, scope: "automation:manage", help: "处理一条待定任务"},
	{name: "automation rules list", method: http.MethodGet, path: "/api/v1/automation-rules", query: []string{"page", "page_size", "cookie_id", "trigger_type", "enabled", "search"}, scope: "automation:read", help: "自动化规则列表"},
	{name: "automation rules create", method: http.MethodPost, path: "/api/v1/automation-rules", body: bodyFile, scope: "automation:manage", help: "新建自动化规则"},
	{name: "automation rules update", method: http.MethodPut, path: "/api/v1/automation-rules/{rule_id}", body: bodyFile, scope: "automation:manage", help: "修改自动化规则"},
	{name: "automation rules delete", method: http.MethodDelete, path: "/api/v1/automation-rules/{rule_id}", dangerous: true, scope: "automation:manage", help: "删除自动化规则"},
	{name: "automation templates list", method: http.MethodGet, path: "/api/v1/delivery-templates", scope: "automation:read", help: "发货模板列表"},
	{name: "automation templates get", method: http.MethodGet, path: "/api/v1/delivery-templates/{template_id}", scope: "automation:read", help: "发货模板详情"},
	{name: "automation templates create", method: http.MethodPost, path: "/api/v1/delivery-templates", body: bodyFile, scope: "automation:manage", help: "新建发货模板"},
	{name: "automation templates update", method: http.MethodPut, path: "/api/v1/delivery-templates/{template_id}", body: bodyFile, scope: "automation:manage", help: "修改发货模板"},
	{name: "automation templates delete", method: http.MethodDelete, path: "/api/v1/delivery-templates/{template_id}", dangerous: true, scope: "automation:manage", help: "删除发货模板"},
	{name: "automation tasks get", method: http.MethodGet, path: "/api/v1/account-tasks/{cid}", scope: "automation:read", help: "账号任务设置"},
	{name: "automation tasks set", method: http.MethodPut, path: "/api/v1/account-tasks/{cid}", body: bodyFile, scope: "automation:manage", help: "保存账号任务设置"},
	{name: "automation tasks runs", method: http.MethodGet, path: "/api/v1/account-tasks/{cid}/runs", scope: "automation:read", help: "账号任务运行记录"},
	{name: "automation tasks run", method: http.MethodPost, path: "/api/v1/account-tasks/{cid}/run", body: bodyFields, dangerous: true, scope: "automation:manage", help: "立即执行评价、擦亮或求小红花（会请求闲鱼；--task_type auto_rate|auto_polish|auto_flower；在后台执行并立即返回 in_progress，用 tasks runs 的 manual_tasks 查结果，勿重复执行）", fields: []bodyField{
		{flag: "task_type", name: "task_type", required: true},
	}},
}

// Route 是一条专用命令的接口映射摘要，供服务端权限覆盖测试核对。
type Route struct {
	// Name 是命令词。
	Name string
	// Method 是 HTTP 方法。
	Method string
	// Path 是 OpenAPI 路径模板。
	Path string
	// Scope 是帮助文本声明的令牌权限。
	Scope string
}

// CommandRoutes 返回全部专用命令的接口映射副本，调用方修改不影响命令表。
func CommandRoutes() []Route {
	// routes 是按命令表顺序生成的映射副本。
	routes := make([]Route, 0, len(commands))
	// item 是当前命令定义。
	for _, item := range commands {
		routes = append(routes, Route{Name: item.name, Method: item.method, Path: item.path, Scope: item.scope})
	}
	return routes
}
