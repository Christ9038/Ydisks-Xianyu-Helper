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

	{name: "orders list", method: http.MethodGet, path: "/api/v1/orders", query: []string{"cookie_id", "status", "search", "page", "page_size"}, scope: "orders:read", help: "订单分页列表"},
	{name: "orders get", method: http.MethodGet, path: "/api/v1/orders/{order_id}", scope: "orders:read", help: "订单详情"},

	{name: "chat sessions", method: http.MethodGet, path: "/api/v1/chat/sessions", query: []string{"account_id", "cursor", "stored_cursor", "limit"}, scope: "chat:read", help: "会话列表（需要 --account_id）"},
	{name: "chat messages", method: http.MethodGet, path: "/api/v1/chat/messages", query: []string{"account_id", "chat_id", "cursor", "before_id", "limit"}, scope: "chat:read", help: "会话消息（需要 --account_id --chat_id）"},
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

	{name: "items list", method: http.MethodGet, path: "/api/v1/items", query: []string{"cookie_id"}, scope: "items:read", help: "本地商品列表"},
	{name: "items get", method: http.MethodGet, path: "/api/v1/items/{cookie_id}/{item_id}", scope: "items:read", help: "商品详情"},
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
	{name: "items ai-settings get", method: http.MethodGet, path: "/api/v1/items/{cookie_id}/{item_id}/ai-settings", scope: "replies:manage", help: "读取商品 AI 设置"},
	{name: "items ai-settings set", method: http.MethodPut, path: "/api/v1/items/{cookie_id}/{item_id}/ai-settings", body: bodyFile, scope: "replies:manage", help: "保存商品 AI 设置"},

	{name: "replies keywords list", method: http.MethodGet, path: "/api/v1/reply-rules/{cid}/typed", scope: "replies:manage", help: "关键词规则列表"},
	{name: "replies keywords add", method: http.MethodPost, path: "/api/v1/reply-rules/{cid}/items", body: bodyFile, scope: "replies:manage", help: "新增关键词规则"},
	{name: "replies keywords update", method: http.MethodPut, path: "/api/v1/reply-rules/{cid}/typed/{id}", body: bodyFile, scope: "replies:manage", help: "修改关键词规则"},
	{name: "replies keywords delete", method: http.MethodDelete, path: "/api/v1/reply-rules/{cid}/typed/{id}", dangerous: true, scope: "replies:manage", help: "删除关键词规则"},
	{name: "replies greetings list", method: http.MethodGet, path: "/api/v1/reply-rules/greetings", query: []string{"cookie_id"}, scope: "replies:manage", help: "商品首次回复列表"},
	{name: "replies greetings add", method: http.MethodPost, path: "/api/v1/reply-rules/greetings", body: bodyFile, scope: "replies:manage", help: "新增商品首次回复"},
	{name: "replies greetings update", method: http.MethodPut, path: "/api/v1/reply-rules/greetings/{id}", body: bodyFile, scope: "replies:manage", help: "修改商品首次回复"},
	{name: "replies greetings delete", method: http.MethodDelete, path: "/api/v1/reply-rules/greetings/{id}", dangerous: true, scope: "replies:manage", help: "删除商品首次回复"},
	{name: "replies default get", method: http.MethodGet, path: "/api/v1/default-replies/{cid}", scope: "replies:manage", help: "读取默认回复"},
	{name: "replies default set", method: http.MethodPut, path: "/api/v1/default-replies/{cid}", body: bodyFile, scope: "replies:manage", help: "保存默认回复"},

	{name: "cards list", method: http.MethodGet, path: "/api/v1/cards", scope: "cards:read", help: "卡密组列表"},
	{name: "cards get", method: http.MethodGet, path: "/api/v1/cards/{card_id}", scope: "cards:read", help: "卡密组详情"},
	{name: "cards create", method: http.MethodPost, path: "/api/v1/cards", body: bodyFile, scope: "cards:manage", help: "新建卡密组（text、data、image 类型）"},
	{name: "cards update", method: http.MethodPut, path: "/api/v1/cards/{card_id}", body: bodyFile, scope: "cards:manage", help: "修改卡密组（整体覆盖：先 cards get 再提交；data 卡不改库存时省略 data_content）"},
	{name: "cards delete", method: http.MethodDelete, path: "/api/v1/cards/{card_id}", dangerous: true, scope: "cards:manage", help: "删除卡密组"},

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
	{name: "automation tasks run", method: http.MethodPost, path: "/api/v1/account-tasks/{cid}/run", body: bodyFields, dangerous: true, scope: "automation:manage", help: "立即执行评价、擦亮或求小红花（会请求闲鱼；--task_type auto_rate|auto_polish|auto_flower）", fields: []bodyField{
		{flag: "task_type", name: "task_type", required: true},
	}},
}
