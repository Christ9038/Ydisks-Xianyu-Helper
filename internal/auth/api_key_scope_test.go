package auth

import (
	"net/http"
	"testing"

	"xianyu-go/internal/application/apikey"
)

// TestRequiredAPIKeyScopeUsesExactMethodAndPathAllowlist 验证每项外部令牌权限按现有业务路由和 HTTP 方法精确授权。
func TestRequiredAPIKeyScopeUsesExactMethodAndPathAllowlist(t *testing.T) {
	// cases 保存必须允许或默认拒绝的路由样本。
	cases := []struct {
		name      string
		method    string
		path      string
		wantScope string
		wantAllow bool
	}{
		{name: "account-detail-read", method: http.MethodGet, path: "/api/v1/accounts/acc-1", wantScope: apikey.ScopeAccountsRead, wantAllow: true},
		{name: "account-credentials-route-is-not-exposed", method: http.MethodPut, path: "/api/v1/accounts/acc-1/settings", wantAllow: false},
		{name: "item-read", method: http.MethodGet, path: "/api/v1/items/acc-1/item-1", wantScope: apikey.ScopeItemsRead, wantAllow: true},
		{name: "item-read-rejects-empty-account-segment", method: http.MethodGet, path: "/api/v1/items//item-1", wantAllow: false},
		{name: "item-read-rejects-trailing-slash", method: http.MethodGet, path: "/api/v1/items/acc-1/item-1/", wantAllow: false},
		{name: "account-read-rejects-empty-account-id", method: http.MethodGet, path: "/api/v1/accounts/", wantAllow: false},
		{name: "item-ai-settings-read", method: http.MethodGet, path: "/api/v1/items/acc-1/item-1/ai-settings", wantScope: apikey.ScopeRepliesManage, wantAllow: true},
		{name: "item-ai-settings-write", method: http.MethodPut, path: "/api/v1/items/acc-1/item-1/ai-settings", wantScope: apikey.ScopeRepliesManage, wantAllow: true},
		{name: "item-publish-batch-read", method: http.MethodGet, path: "/api/v1/items/publish-batches/batch-1", wantScope: apikey.ScopeItemsRead, wantAllow: true},
		{name: "item-publish-batch-preview", method: http.MethodPost, path: "/api/v1/items/publish-batches/preview", wantScope: apikey.ScopeItemsPublish, wantAllow: true},
		{name: "nested-batch-cancel-is-not-allowlisted", method: http.MethodPost, path: "/api/v1/items/publish-batches/a/b/cancel", wantAllow: false},
		{name: "item-platform-unpublish", method: http.MethodPost, path: "/api/v1/items/acc-1/item-1/unpublish", wantScope: apikey.ScopeItemsUnpublish, wantAllow: true},
		{name: "local-delete-is-not-platform-unpublish", method: http.MethodDelete, path: "/api/v1/items/acc-1/item-1", wantAllow: false},
		{name: "chat-message-read", method: http.MethodGet, path: "/api/v1/chat/messages", wantScope: apikey.ScopeChatRead, wantAllow: true},
		{name: "chat-websocket-is-not-exposed-to-bearer-tokens", method: http.MethodGet, path: "/api/v1/chat/ws", wantAllow: false},
		{name: "chat-image-send-is-not-in-text-send-scope", method: http.MethodPost, path: "/api/v1/chat/images", wantAllow: false},
		{name: "chat-message-send", method: http.MethodPost, path: "/api/v1/chat/messages", wantScope: apikey.ScopeChatSend, wantAllow: true},
		{name: "orders-list-read", method: http.MethodGet, path: "/api/v1/orders", wantScope: apikey.ScopeOrdersRead, wantAllow: true},
		{name: "order-detail-read", method: http.MethodGet, path: "/api/v1/orders/order-1", wantScope: apikey.ScopeOrdersRead, wantAllow: true},
		{name: "delivered-cards-require-card-read", method: http.MethodGet, path: "/api/v1/orders/order-1/delivered-cards", wantScope: apikey.ScopeCardsRead, wantAllow: true},
		{name: "order-confirm-shipment", method: http.MethodPost, path: "/api/v1/orders/o1/confirm-shipment", wantScope: apikey.ScopeOrdersShip, wantAllow: true},
		{name: "order-confirm-shipment-get-denied", method: http.MethodGet, path: "/api/v1/orders/o1/confirm-shipment", wantAllow: false},
		{name: "order-confirm-shipment-extra-segment-denied", method: http.MethodPost, path: "/api/v1/orders/o1/x/confirm-shipment", wantAllow: false},
		{name: "order-adjust-price-denied", method: http.MethodPost, path: "/api/v1/orders/o1/adjust-price", wantAllow: false},
		{name: "order-delete-denied", method: http.MethodDelete, path: "/api/v1/orders/o1", wantAllow: false},
		{name: "order-manual-ship-denied", method: http.MethodPost, path: "/api/v1/orders/manual-ship", wantAllow: false},
		{name: "order-adjust-price-denied", method: http.MethodPost, path: "/api/v1/orders/order-1/adjust-price", wantAllow: false},
		{name: "account-auto-confirm-read", method: http.MethodGet, path: "/api/v1/accounts/acc-1/auto-confirm", wantScope: apikey.ScopeAccountsManage, wantAllow: true},
		{name: "account-auto-confirm-write", method: http.MethodPut, path: "/api/v1/accounts/acc-1/auto-confirm", wantScope: apikey.ScopeAccountsManage, wantAllow: true},
		{name: "account-pause-write", method: http.MethodPut, path: "/api/v1/accounts/acc-1/pause-duration", wantScope: apikey.ScopeAccountsManage, wantAllow: true},
		{name: "account-remark-write", method: http.MethodPut, path: "/api/v1/accounts/acc-1/remark", wantScope: apikey.ScopeAccountsManage, wantAllow: true},
		{name: "account-status-write", method: http.MethodPut, path: "/api/v1/accounts/acc-1/status", wantScope: apikey.ScopeAccountsManage, wantAllow: true},
		{name: "account-long-login-denied", method: http.MethodPut, path: "/api/v1/accounts/acc-1/long-login", wantAllow: false},
		{name: "account-login-info-denied", method: http.MethodPut, path: "/api/v1/accounts/acc-1/login-info", wantAllow: false},
		{name: "item-stock-read", method: http.MethodGet, path: "/api/v1/items/acc-1/item-1/stock", wantScope: apikey.ScopeItemsRead, wantAllow: true},
		{name: "item-stock-write", method: http.MethodPut, path: "/api/v1/items/acc-1/item-1/stock", wantScope: apikey.ScopeItemsManage, wantAllow: true},
		{name: "item-images-replace", method: http.MethodPut, path: "/api/v1/items/acc-1/item-1/images", wantScope: apikey.ScopeItemsManage, wantAllow: true},
		{name: "item-multi-spec-write", method: http.MethodPut, path: "/api/v1/items/acc-1/item-1/multi-spec", wantScope: apikey.ScopeItemsManage, wantAllow: true},
		{name: "item-multi-quantity-write", method: http.MethodPut, path: "/api/v1/items/acc-1/item-1/multi-quantity-delivery", wantScope: apikey.ScopeItemsManage, wantAllow: true},
		{name: "item-local-update-denied", method: http.MethodPut, path: "/api/v1/items/acc-1/item-1", wantAllow: false},
		{name: "buyer-note-write", method: http.MethodPut, path: "/api/v1/chat/buyer-notes/buyer-1", wantScope: apikey.ScopeChatManage, wantAllow: true},
		{name: "quick-reply-create", method: http.MethodPost, path: "/api/v1/chat/quick-replies", wantScope: apikey.ScopeChatManage, wantAllow: true},
		{name: "quick-reply-delete", method: http.MethodDelete, path: "/api/v1/chat/quick-replies/3", wantScope: apikey.ScopeChatManage, wantAllow: true},
		{name: "chat-session-delete-denied", method: http.MethodDelete, path: "/api/v1/chat/sessions", wantAllow: false},
		{name: "analytics-dashboard", method: http.MethodGet, path: "/api/v1/analytics/dashboard", wantScope: apikey.ScopeAnalyticsRead, wantAllow: true},
		{name: "analytics-valid-orders", method: http.MethodGet, path: "/api/v1/analytics/orders/valid", wantScope: apikey.ScopeAnalyticsRead, wantAllow: true},
		{name: "analytics-write-denied", method: http.MethodPost, path: "/api/v1/analytics/sales", wantAllow: false},
		{name: "notification-bindings-read", method: http.MethodGet, path: "/api/v1/notifications/messages", wantScope: apikey.ScopeNotificationsRead, wantAllow: true},
		{name: "notification-channels-denied", method: http.MethodGet, path: "/api/v1/notifications/channels", wantAllow: false},
		{name: "notification-delete-denied", method: http.MethodDelete, path: "/api/v1/notifications/messages/3", wantAllow: false},
		{name: "manual-takeover-only-route", method: http.MethodPut, path: "/api/v1/chat/manual-takeover/acc-1", wantScope: apikey.ScopeChatTakeover, wantAllow: true},
		{name: "general-account-settings-not-chat-takeover", method: http.MethodPut, path: "/api/v1/accounts/acc-1/settings", wantAllow: false},
		{name: "reply-keyword-update", method: http.MethodPut, path: "/api/v1/reply-rules/acc-1/typed/7", wantScope: apikey.ScopeRepliesManage, wantAllow: true},
		{name: "reply-keyword-list", method: http.MethodGet, path: "/api/v1/reply-rules/acc-1/typed", wantScope: apikey.ScopeRepliesManage, wantAllow: true},
		{name: "reply-keyword-list-rejects-empty-account-segment", method: http.MethodGet, path: "/api/v1/reply-rules//typed", wantAllow: false},
		{name: "unknown-reply-subresource-denied", method: http.MethodGet, path: "/api/v1/reply-rules/acc-1/secret", wantAllow: false},
		{name: "agent-reply-test", method: http.MethodPost, path: "/api/v1/agent-replies/acc-1/test", wantScope: apikey.ScopeRepliesManage, wantAllow: true},
		{name: "automation-audit-read", method: http.MethodGet, path: "/api/v1/automation-audit-events", wantScope: apikey.ScopeAutomationRead, wantAllow: true},
		{name: "account-task-schedule-read", method: http.MethodGet, path: "/api/v1/account-tasks/acc-1", wantScope: apikey.ScopeAutomationRead, wantAllow: true},
		{name: "account-task-runs-read", method: http.MethodGet, path: "/api/v1/account-tasks/acc-1/runs", wantScope: apikey.ScopeAutomationRead, wantAllow: true},
		{name: "unknown-account-task-subresource-denied", method: http.MethodGet, path: "/api/v1/account-tasks/acc-1/secret", wantAllow: false},
		{name: "account-task-schedule-update", method: http.MethodPut, path: "/api/v1/account-tasks/acc-1", wantScope: apikey.ScopeAutomationManage, wantAllow: true},
		{name: "system-settings-never-exposed", method: http.MethodGet, path: "/api/v1/settings/system", wantAllow: false},
		{name: "unknown-method-on-agent-route", method: http.MethodDelete, path: "/api/v1/agent-replies/acc-1", wantAllow: false},
		{name: "card-list", method: http.MethodGet, path: "/api/v1/cards", wantScope: apikey.ScopeCardsRead, wantAllow: true},
		{name: "card-get", method: http.MethodGet, path: "/api/v1/cards/7", wantScope: apikey.ScopeCardsRead, wantAllow: true},
		{name: "card-details", method: http.MethodGet, path: "/api/v1/cards/7/details", wantScope: apikey.ScopeCardsRead, wantAllow: true},
		{name: "card-create", method: http.MethodPost, path: "/api/v1/cards", wantScope: apikey.ScopeCardsManage, wantAllow: true},
		{name: "card-update", method: http.MethodPut, path: "/api/v1/cards/7", wantScope: apikey.ScopeCardsManage, wantAllow: true},
		{name: "card-delete", method: http.MethodDelete, path: "/api/v1/cards/7", wantScope: apikey.ScopeCardsManage, wantAllow: true},
		{name: "card-api-editor-denied", method: http.MethodGet, path: "/api/v1/cards/7/api-editor", wantAllow: false},
		{name: "card-export-denied", method: http.MethodGet, path: "/api/v1/cards/7/export", wantAllow: false},
		{name: "card-sales-read", method: http.MethodGet, path: "/api/v1/cards/7/sale-records", wantScope: apikey.ScopeCardsRead, wantAllow: true},
		{name: "card-manual-sale-denied", method: http.MethodPost, path: "/api/v1/cards/7/sale-records", wantAllow: false},
		{name: "card-sale-cost-denied", method: http.MethodPut, path: "/api/v1/cards/7/sale-records/3/cost", wantAllow: false},
		{name: "card-sale-backfill-preview-denied", method: http.MethodPost, path: "/api/v1/cards/7/sale-records/cost-backfill/preview", wantAllow: false},
		{name: "card-sale-backfill-denied", method: http.MethodPost, path: "/api/v1/cards/7/sale-records/cost-backfill", wantAllow: false},
		{name: "card-test-api-denied", method: http.MethodPost, path: "/api/v1/cards/test-api", wantAllow: false},
		{name: "card-batch-denied", method: http.MethodPost, path: "/api/v1/cards/batch", wantAllow: false},
		{name: "card-append", method: http.MethodPost, path: "/api/v1/cards/7/append-data", wantScope: apikey.ScopeCardsManage, wantAllow: true},
		{name: "card-remove-data-denied", method: http.MethodPost, path: "/api/v1/cards/7/remove-data", wantAllow: false},
		{name: "card-non-numeric-denied", method: http.MethodPut, path: "/api/v1/cards/batch", wantAllow: false},
		{name: "library-images", method: http.MethodGet, path: "/api/v1/library/images", wantScope: apikey.ScopeLibraryRead, wantAllow: true},
		{name: "library-templates", method: http.MethodGet, path: "/api/v1/library/product-templates", wantScope: apikey.ScopeLibraryRead, wantAllow: true},
		{name: "library-template", method: http.MethodGet, path: "/api/v1/library/product-templates/7", wantScope: apikey.ScopeLibraryRead, wantAllow: true},
		{name: "library-upload", method: http.MethodPost, path: "/api/v1/library/images", wantScope: apikey.ScopeLibraryManage, wantAllow: true},
		{name: "library-create", method: http.MethodPost, path: "/api/v1/library/product-templates", wantScope: apikey.ScopeLibraryManage, wantAllow: true},
		{name: "library-preview", method: http.MethodPost, path: "/api/v1/library/product-templates/publish-preview", wantScope: apikey.ScopeLibraryManage, wantAllow: true},
		{name: "library-update", method: http.MethodPut, path: "/api/v1/library/product-templates/7", wantScope: apikey.ScopeLibraryManage, wantAllow: true},
		{name: "library-delete", method: http.MethodDelete, path: "/api/v1/library/product-templates/7", wantScope: apikey.ScopeLibraryManage, wantAllow: true},
		{name: "library-image-content-denied", method: http.MethodGet, path: "/api/v1/library/images/7/content", wantAllow: false},
		{name: "library-image-delete-denied", method: http.MethodDelete, path: "/api/v1/library/images/7", wantAllow: false},
		{name: "library-import-denied", method: http.MethodPost, path: "/api/v1/library/product-template-imports", wantAllow: false},
		{name: "library-import-commit-denied", method: http.MethodPost, path: "/api/v1/library/product-template-imports/abc/commit", wantAllow: false},
		{name: "security-violations-read", method: http.MethodGet, path: "/api/v1/security/violations", wantScope: apikey.ScopeViolationsRead, wantAllow: true},
		{name: "security-violation-detail-read", method: http.MethodGet, path: "/api/v1/security/violations/detail", wantScope: apikey.ScopeViolationsRead, wantAllow: true},
		{name: "security-violations-write-denied", method: http.MethodPost, path: "/api/v1/security/violations", wantAllow: false},
		{name: "security-violation-detail-post-denied", method: http.MethodPost, path: "/api/v1/security/violations/detail", wantAllow: false},
	}
	// testCase 是当前需要验证的 HTTP 方法、路径和预期最小权限组合。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// scope、allowed 是当前 HTTP 方法和路径的最小权限映射结果。
			scope, allowed := requiredAPIKeyScope(testCase.method, testCase.path)
			if allowed != testCase.wantAllow || scope != testCase.wantScope {
				t.Fatalf("requiredAPIKeyScope(%s %s) = (%q, %v), want (%q, %v)", testCase.method, testCase.path, scope, allowed, testCase.wantScope, testCase.wantAllow)
			}
		})
	}
}
