package auth

import (
	"net/http"
	"strconv"
	"strings"

	"xianyu-go/internal/application/apikey"
)

// requiredAPIKeyScope 将请求方法和版本化路径映射为外部令牌所需的最小权限。
// 未显式列出的 API 对 Bearer Token 一律拒绝；浏览器 Cookie 会话不受此映射限制。
// 各业务域的路径前缀互不重叠，因此按域依次匹配与单一 switch 的先后顺序等价。
func requiredAPIKeyScope(method, path string) (string, bool) {
	method = strings.ToUpper(strings.TrimSpace(method))
	path = strings.TrimSpace(path)
	// resolvers 是按业务域拆分的权限解析器，任一返回放行即采用其权限。
	resolvers := []func(method, path string) (string, bool){
		accountScope, itemScope, orderScope, chatScope, replyScope, automationScope, cardScope, libraryScope,
		analyticsScope, notificationScope, violationScope,
	}
	// resolve 是当前业务域的权限解析器。
	for _, resolve := range resolvers {
		// scope、allowed 是该业务域对当前方法与路径的权限判定。
		if scope, allowed := resolve(method, path); allowed {
			return scope, true
		}
	}
	return "", false
}

// accountScope 解析账号接口：只读摘要，以及不含凭据的开关、暂停、备注与启停。
// PUT /accounts/{cid}/settings 的请求体可携带 Cookie 与登录密码，长登录开关直接操作平台会话，两者都不对外部令牌开放。
func accountScope(method, path string) (string, bool) {
	// isSwitch 判断路径是否为单账号下的指定开关资源。
	isSwitch := func(name string) bool {
		return exactPathSegments(path, "/api/v1/accounts/", 2) && strings.HasSuffix(path, "/"+name)
	}
	switch {
	case method == http.MethodGet && (path == "/api/v1/accounts" || path == "/api/v1/accounts/details" || path == "/api/v1/accounts/runtime-status" || exactPathSegments(path, "/api/v1/accounts/", 1)):
		return apikey.ScopeAccountsRead, true
	case (method == http.MethodGet || method == http.MethodPut) && (isSwitch("auto-confirm") || isSwitch("pause-duration")),
		method == http.MethodPut && (isSwitch("remark") || isSwitch("status")):
		return apikey.ScopeAccountsManage, true
	}
	return "", false
}

// itemScope 解析商品读取、库存与发货开关、发布、平台下架与批次生命周期接口；本地商品 PUT/DELETE 保持拒绝。
func itemScope(method, path string) (string, bool) {
	// exactSegments 复用严格路径分段校验，拒绝空段、重复斜杠和尾随斜杠。
	exactSegments := func(prefix string, count int) bool { return exactPathSegments(path, prefix, count) }
	switch {
	case (method == http.MethodGet || method == http.MethodPut) && exactSegments("/api/v1/items/", 3) && strings.HasSuffix(path, "/ai-settings"):
		return apikey.ScopeRepliesManage, true
	case method == http.MethodGet && exactSegments("/api/v1/items/", 3) && strings.HasSuffix(path, "/stock"):
		return apikey.ScopeItemsRead, true
	case method == http.MethodPut && exactSegments("/api/v1/items/", 3) && (strings.HasSuffix(path, "/stock") || strings.HasSuffix(path, "/images") || strings.HasSuffix(path, "/multi-spec") || strings.HasSuffix(path, "/multi-quantity-delivery")):
		return apikey.ScopeItemsManage, true
	case method == http.MethodGet && (path == "/api/v1/items" || path == "/api/v1/items/publish-batches" || exactSegments("/api/v1/items/publish-batches/", 1) || (exactSegments("/api/v1/items/publish-batches/", 2) && strings.HasSuffix(path, "/result.csv")) || exactSegments("/api/v1/items/", 2)):
		return apikey.ScopeItemsRead, true
	case method == http.MethodPost && (path == "/api/v1/items/get-all-from-account" || path == "/api/v1/items/get-by-page" || path == "/api/v1/items/publish-categories/recommend"):
		return apikey.ScopeItemsRead, true
	case method == http.MethodPost && exactSegments("/api/v1/items/", 3) && strings.HasSuffix(path, "/unpublish"):
		return apikey.ScopeItemsUnpublish, true
	case method == http.MethodPost && (path == "/api/v1/items/publish" || path == "/api/v1/items/publish-batches" || path == "/api/v1/items/publish-batches/preview"):
		return apikey.ScopeItemsPublish, true
	case method == http.MethodPost && exactSegments("/api/v1/items/publish-batches/", 2) && (strings.HasSuffix(path, "/cancel") || strings.HasSuffix(path, "/retry-failed")):
		return apikey.ScopeItemsPublish, true
	}
	return "", false
}

// orderScope 解析订单只读接口与交付后确认发货登记；已发卡密含明文，归入卡密读取权限。
// 确认发货单独授权为 orders:ship，只放行这一条路径；刷新、手动发货、改价、补发赠品与归属审批等写操作一律不对外部令牌开放。
func orderScope(method, path string) (string, bool) {
	switch {
	case method == http.MethodGet && (path == "/api/v1/orders" || exactPathSegments(path, "/api/v1/orders/", 1)):
		return apikey.ScopeOrdersRead, true
	case method == http.MethodPost && exactPathSegments(path, "/api/v1/orders/", 2) && strings.HasSuffix(path, "/confirm-shipment"):
		return apikey.ScopeOrdersShip, true
	case method == http.MethodGet && exactPathSegments(path, "/api/v1/orders/", 2) && strings.HasSuffix(path, "/delivered-cards"):
		return apikey.ScopeCardsRead, true
	}
	return "", false
}

// chatScope 解析聊天读取、发送、人工介入配置以及备注与快捷回复维护接口，四类能力分开授权；
// 不开放 WebSocket、图片与商品卡片发送、已读回执和会话删除。
func chatScope(method, path string) (string, bool) {
	switch {
	case method == http.MethodPut && path == "/api/v1/chat/sessions/handoff":
		return apikey.ScopeChatTakeover, true
	case method == http.MethodGet && (path == "/api/v1/chat/sessions" || path == "/api/v1/chat/messages" || path == "/api/v1/chat/items" || path == "/api/v1/chat/quick-replies" || exactPathSegments(path, "/api/v1/chat/buyer-notes/", 1)):
		return apikey.ScopeChatRead, true
	case method == http.MethodPost && path == "/api/v1/chat/messages":
		return apikey.ScopeChatSend, true
	case method == http.MethodPut && exactPathSegments(path, "/api/v1/chat/manual-takeover/", 1):
		return apikey.ScopeChatTakeover, true
	case method == http.MethodPut && exactPathSegments(path, "/api/v1/chat/buyer-notes/", 1),
		method == http.MethodPost && path == "/api/v1/chat/quick-replies",
		method == http.MethodDelete && isNumericResource(path, "/api/v1/chat/quick-replies/", ""):
		return apikey.ScopeChatManage, true
	}
	return "", false
}

// replyScope 解析回复管理接口；只允许现有回复资源实际注册的方法，不扩展到账号凭据或全局系统设置。
func replyScope(method, path string) (string, bool) {
	if isReplyManagementRoute(method, path) {
		return apikey.ScopeRepliesManage, true
	}
	return "", false
}

// automationScope 解析自动化读取、规则管理和运行处理接口，按 HTTP 方法分别授权。
func automationScope(method, path string) (string, bool) {
	// exactSegments 复用严格路径分段校验，拒绝空段、重复斜杠和尾随斜杠。
	exactSegments := func(prefix string, count int) bool { return exactPathSegments(path, prefix, count) }
	switch {
	case method == http.MethodGet && (path == "/api/v1/automation-issues" || path == "/api/v1/automation-audit-events"):
		return apikey.ScopeAutomationRead, true
	case method == http.MethodGet && (path == "/api/v1/automation-rules" || path == "/api/v1/delivery-templates" || exactSegments("/api/v1/delivery-templates/", 1) || exactSegments("/api/v1/account-tasks/", 1) || (exactSegments("/api/v1/account-tasks/", 2) && strings.HasSuffix(path, "/runs"))):
		return apikey.ScopeAutomationRead, true
	case method == http.MethodPost && (path == "/api/v1/automation-rules" || path == "/api/v1/delivery-templates" || exactSegments("/api/v1/account-tasks/", 2) && strings.HasSuffix(path, "/run")):
		return apikey.ScopeAutomationManage, true
	case (method == http.MethodPut || method == http.MethodDelete) && (exactSegments("/api/v1/automation-rules/", 1) || exactSegments("/api/v1/delivery-templates/", 1)):
		return apikey.ScopeAutomationManage, true
	case method == http.MethodPut && exactSegments("/api/v1/account-tasks/", 1):
		return apikey.ScopeAutomationManage, true
	case method == http.MethodPost && (exactSegments("/api/v1/automation-runs/", 2) || exactSegments("/api/v1/automation-pending-tasks/", 2)) && strings.HasSuffix(path, "/resolve"):
		return apikey.ScopeAutomationManage, true
	}
	return "", false
}

// cardScope 解析卡密组接口：开放列表、详情、增删改、库存追加与售出记录。
// API 请求编辑器、外部请求测试、批量导入和导出一律不对令牌开放。
func cardScope(method, path string) (string, bool) {
	// isItem 表示路径指向单个卡密组；要求数字主键，避免 batch、test-api 等动作名被当成标识放行。
	isItem := isNumericResource(path, "/api/v1/cards/", "")
	switch {
	case method == http.MethodGet && (path == "/api/v1/cards" || isItem || isNumericResource(path, "/api/v1/cards/", "/details") || isNumericResource(path, "/api/v1/cards/", "/sale-records")):
		return apikey.ScopeCardsRead, true
	case method == http.MethodPost && (path == "/api/v1/cards" || isNumericResource(path, "/api/v1/cards/", "/append-data")), (method == http.MethodPut || method == http.MethodDelete) && isItem:
		return apikey.ScopeCardsManage, true
	}
	return "", false
}

// libraryScope 解析资源库接口：开放图片列表与上传、商品模板维护和发布预检。
// 图片原图、图片删除和表格导入接口不对令牌开放。
func libraryScope(method, path string) (string, bool) {
	// isTemplate 表示路径指向单个商品模板。
	isTemplate := isNumericResource(path, "/api/v1/library/product-templates/", "")
	switch {
	case method == http.MethodGet && (path == "/api/v1/library/images" || path == "/api/v1/library/product-templates" || isTemplate):
		return apikey.ScopeLibraryRead, true
	case method == http.MethodPost && (path == "/api/v1/library/images" || path == "/api/v1/library/product-templates" || path == "/api/v1/library/product-templates/publish-preview"):
		return apikey.ScopeLibraryManage, true
	case (method == http.MethodPut || method == http.MethodDelete) && isTemplate:
		return apikey.ScopeLibraryManage, true
	}
	return "", false
}

// analyticsScope 解析订单与销售统计只读接口。
func analyticsScope(method, path string) (string, bool) {
	if method != http.MethodGet {
		return "", false
	}
	switch path {
	case "/api/v1/analytics/dashboard", "/api/v1/analytics/sales", "/api/v1/analytics/orders", "/api/v1/analytics/orders/valid":
		return apikey.ScopeAnalyticsRead, true
	}
	return "", false
}

// notificationScope 只开放账号通知绑定摘要；渠道配置包含地址与密钥，绑定增删也保持拒绝。
func notificationScope(method, path string) (string, bool) {
	if method == http.MethodGet && path == "/api/v1/notifications/messages" {
		return apikey.ScopeNotificationsRead, true
	}
	return "", false
}

// violationScope 只开放安全中心的只读查询（闲气值、违规记录与违规详情）；申诉、整改等写操作一律不对令牌开放。
func violationScope(method, path string) (string, bool) {
	if method == http.MethodGet && (path == "/api/v1/security/violations" || path == "/api/v1/security/violations/detail") {
		return apikey.ScopeViolationsRead, true
	}
	return "", false
}

// isNumericResource 判断路径是否恰好为 prefix + 正整数主键 + suffix。
func isNumericResource(path, prefix, suffix string) bool {
	// rest、found 是去掉固定前缀后的部分及前缀是否匹配。
	rest, found := strings.CutPrefix(path, prefix)
	if !found || !strings.HasSuffix(rest, suffix) {
		return false
	}
	// id、err 是主键段的解析结果。
	id, err := strconv.ParseInt(strings.TrimSuffix(rest, suffix), 10, 64)
	return err == nil && id > 0
}

// isReplyManagementRoute 仅匹配当前已注册的回复配置读写方法；按资源族拆分以控制复杂度。
func isReplyManagementRoute(method, path string) bool {
	return isReplyRuleRoute(method, path) || isDefaultReplyRoute(method, path) || isAgentOrAIReplyRoute(method, path)
}

// isReplyRuleRoute 匹配关键词、商品级与问候语回复规则路由的方法白名单。
func isReplyRuleRoute(method, path string) bool {
	switch {
	case path == "/api/v1/reply-rules/items" && method == http.MethodGet:
		return true
	case exactPathSegments(path, "/api/v1/reply-rules/items/", 2) && (method == http.MethodGet || method == http.MethodPut || method == http.MethodDelete):
		return true
	case path == "/api/v1/reply-rules/greetings" && (method == http.MethodGet || method == http.MethodPost):
		return true
	case exactPathSegments(path, "/api/v1/reply-rules/greetings/", 1) && (method == http.MethodPut || method == http.MethodDelete):
		return true
	case exactPathSegments(path, "/api/v1/reply-rules/greetings/clear-records/", 1) && method == http.MethodPost:
		return true
	case exactPathSegments(path, "/api/v1/reply-rules/", 1) && (method == http.MethodGet || method == http.MethodPost):
		return true
	case exactPathSegments(path, "/api/v1/reply-rules/", 2) && replyRuleTailMatches(path, "items", 2) && (method == http.MethodGet || method == http.MethodPost):
		return true
	case exactPathSegments(path, "/api/v1/reply-rules/", 2) && replyRuleTailMatches(path, "typed", 2) && method == http.MethodGet:
		return true
	case exactPathSegments(path, "/api/v1/reply-rules/", 3) && replyRuleTailMatches(path, "typed", 3) && (method == http.MethodPut || method == http.MethodDelete):
		return true
	case exactPathSegments(path, "/api/v1/reply-rules/", 3) && replyRuleTailMatches(path, "index", 3) && method == http.MethodDelete:
		return true
	}
	return false
}

// isDefaultReplyRoute 匹配默认回复路由的方法白名单。
func isDefaultReplyRoute(method, path string) bool {
	switch {
	case path == "/api/v1/default-replies" && method == http.MethodGet:
		return true
	case path == "/api/v1/default-replies/list" && method == http.MethodGet:
		return true
	case exactPathSegments(path, "/api/v1/default-replies/", 1) && (method == http.MethodGet || method == http.MethodPut || method == http.MethodDelete):
		return true
	case exactPathSegments(path, "/api/v1/default-replies/", 2) && method == http.MethodPost && strings.HasSuffix(path, "/clear-records"):
		return true
	}
	return false
}

// isAgentOrAIReplyRoute 匹配外部 Agent 回复与 AI 回复设置路由的方法白名单。
func isAgentOrAIReplyRoute(method, path string) bool {
	switch {
	case exactPathSegments(path, "/api/v1/agent-replies/", 1) && (method == http.MethodGet || method == http.MethodPut):
		return true
	case exactPathSegments(path, "/api/v1/agent-replies/", 2) && method == http.MethodPost && strings.HasSuffix(path, "/test"):
		return true
	case path == "/api/v1/settings/ai-reply" && method == http.MethodGet:
		return true
	case exactPathSegments(path, "/api/v1/settings/ai-reply/", 1) && (method == http.MethodGet || method == http.MethodPut):
		return true
	}
	return false
}

// replyRuleTailMatches 判断账号级关键词路由的第二个资源段是否为指定动作名，并校验精确路径深度。
func replyRuleTailMatches(path, segment string, count int) bool {
	if !exactPathSegments(path, "/api/v1/reply-rules/", count) {
		return false
	}
	// parts 是账号级回复规则路径中去除固定前缀后的非空资源段集合。
	parts := strings.Split(strings.TrimPrefix(path, "/api/v1/reply-rules/"), "/")
	return len(parts) > 1 && parts[1] == segment
}

// exactPathSegments 判断路径在给定前缀后是否恰好有 count 个非空路径段。
func exactPathSegments(path, prefix string, count int) bool {
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	// rest 是去除固定资源前缀后仍需进行精确分段校验的路径后缀。
	rest := strings.TrimPrefix(path, prefix)
	if rest == "" || strings.Contains(rest, "//") {
		return false
	}
	// parts 是待验证的非空路径段集合。
	parts := strings.Split(rest, "/")
	if len(parts) != count {
		return false
	}
	// part 是当前需要确认不为空的资源路径段。
	for _, part := range parts {
		if part == "" {
			return false
		}
	}
	return true
}

// hasAPIKeyScope 判断认证令牌是否包含请求所需的精确权限值。
func hasAPIKeyScope(scopes []string, required string) bool {
	// scope 是当前令牌拥有的一项精确权限标识。
	for _, scope := range scopes {
		if scope == required {
			return true
		}
	}
	return false
}
