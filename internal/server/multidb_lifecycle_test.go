package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// adminAPI 以管理员会话调用真实路由。
type adminAPI struct {
	t *testing.T
	// handler 是被测路由。
	handler http.Handler
	// cookie 是管理员会话。
	cookie *http.Cookie
}

// call 发送 JSON 请求并返回状态码与响应文本。
func (a adminAPI) call(method, path string, body any) (int, string) {
	a.t.Helper()
	// payload 是请求体文本。
	payload := ""
	if body != nil {
		// raw、err 是序列化结果。
		raw, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		payload = string(raw)
	}
	return a.callRaw(method, path, payload)
}

// callRaw 以原始文本为请求体调用接口。
func (a adminAPI) callRaw(method, path, payload string) (int, string) {
	a.t.Helper()
	// request 是带会话的请求。
	request := httptest.NewRequest(method, path, strings.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(a.cookie)
	// recorder 捕获响应。
	recorder := httptest.NewRecorder()
	a.handler.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.String()
}

// create 创建资源并返回其标识。
func (a adminAPI) create(path string, body any) int64 {
	a.t.Helper()
	// status、response 是创建结果。
	status, response := a.call(http.MethodPost, path, body)
	// decoded 兼容直接返回标识与 data 嵌套两种成功响应。
	var decoded struct {
		ID, RuleID, TemplateID, CardID int64
		Data                           struct{ ID int64 }
	}
	// aliases 读取下划线命名的标识字段。
	var aliases map[string]any
	if status >= 300 || json.Unmarshal([]byte(response), &decoded) != nil || json.Unmarshal([]byte(response), &aliases) != nil {
		a.t.Fatalf("POST %s: %d %s", path, status, response)
	}
	// key 是候选标识字段。
	for _, key := range []string{"id", "rule_id", "template_id", "card_id"} {
		// value 是数值标识。
		if value, ok := aliases[key].(float64); ok && value > 0 {
			return int64(value)
		}
	}
	if decoded.Data.ID > 0 {
		return decoded.Data.ID
	}
	a.t.Fatalf("POST %s 响应缺少标识: %s", path, response)
	return 0
}

// listRules 返回账号的自动化规则原始对象。
func (a adminAPI) listRules(account string) []map[string]any {
	a.t.Helper()
	// status、response 是列表结果。
	status, response := a.call(http.MethodGet, "/api/v1/automation-rules?cookie_id="+account, nil)
	// envelope 是分页或数组响应。
	var envelope map[string]any
	// list 是规则数组。
	var list []map[string]any
	if json.Unmarshal([]byte(response), &list) == nil {
		return list
	}
	if status != http.StatusOK || json.Unmarshal([]byte(response), &envelope) != nil {
		a.t.Fatalf("rules: %d %s", status, response)
	}
	// key 是候选数组字段。
	for _, key := range []string{"data", "items", "rules"} {
		// values 是数组内容。
		if values, ok := envelope[key].([]any); ok {
			// value 是单条规则。
			for _, value := range values {
				list = append(list, value.(map[string]any))
			}
			return list
		}
	}
	a.t.Fatalf("无法识别规则列表: %s", response)
	return nil
}

// TestMultiDB_ForeignKeyLifecycle 在各方言上验证规则读出后可原样回写、被引用对象拒绝删除，
// 以及删除渠道、账号和用户时多层级联完整。
func TestMultiDB_ForeignKeyLifecycle(t *testing.T) {
	// target 是当前数据库方言。
	for _, target := range serverDialectTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			// srv、store 是目标方言测试服务器。
			srv, store := target.newServer(t, nil)
			// handler 是真实路由。
			handler := srv.Router()
			// api 是管理员客户端。
			api := adminAPI{t: t, handler: handler, cookie: loginHelper(t, handler)}
			// ctx 是夹具上下文。
			ctx := context.Background()
			// exec 执行夹具语句。
			exec := func(query string, args ...any) {
				t.Helper()
				// err 是执行错误。
				if _, err := store.DB.ExecContext(ctx, query, args...); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
			}
			// count 返回计数结果。
			count := func(query string) (total int) {
				t.Helper()
				// err 是查询错误。
				if err := store.DB.QueryRowContext(ctx, query).Scan(&total); err != nil {
					t.Fatalf("%s: %v", query, err)
				}
				return total
			}
			// refuse 断言删除被 4xx 拒绝。
			refuse := func(path string) {
				t.Helper()
				// status、response 是删除结果。
				status, response := api.call(http.MethodDelete, path, nil)
				if status != http.StatusConflict {
					t.Fatalf("DELETE %s 应返回 409: %d %s", path, status, response)
				}
			}
			// remove 断言删除成功。
			remove := func(path string) {
				t.Helper()
				// status、response 是删除结果。
				status, response := api.call(http.MethodDelete, path, nil)
				if status >= 300 {
					t.Fatalf("DELETE %s: %d %s", path, status, response)
				}
			}
			// admin、err 是账号归属用户。
			admin, err := store.Users.GetByUsername(ctx, "admin")
			if err != nil {
				t.Fatal(err)
			}
			// itemID 是本地商品。
			for _, itemID := range []string{"item-1", "item-2"} {
				// err 是写入商品错误。
				if err := store.Items.Upsert(ctx, &db.ItemInfoRow{CookieID: "acc1", ItemID: itemID, ItemTitle: itemID}); err != nil {
					t.Fatal(err)
				}
			}
			// card 创建文本卡密。
			card := func(name string) int64 {
				return api.create("/api/v1/cards", map[string]any{"name": name, "type": "text", "text_content": "x", "enabled": true})
			}
			// direct、bound 分别被动作直接引用和被模板变量引用。
			direct, bound := card("direct"), card("bound")
			// plain、variable 是无变量与带卡密变量的发货模板。
			plain := api.create("/api/v1/delivery-templates", map[string]any{"name": "plain", "enabled": true, "messages": []any{map[string]any{"content": "订单 {{order_id}}"}}})
			// variable 是带 {{cards.code}} 变量的模板标识。
			variable := api.create("/api/v1/delivery-templates", map[string]any{"name": "variable", "enabled": true, "messages": []any{map[string]any{"content": "码 {{cards.code}}"}}})
			// action 构造一个启用的动作。
			action := func(extra map[string]any) map[string]any {
				// base 是动作公共字段。
				base := map[string]any{"action_type": "send_card", "delivery_count": 1, "config_json": "{}", "enabled": true, "sort_order": 0}
				// key、value 是覆盖字段。
				for key, value := range extra {
					base[key] = value
				}
				return base
			}
			// rule 构造账号规则请求。
			rule := func(name, item string, actions ...map[string]any) map[string]any {
				return map[string]any{"cookie_id": "acc1", "item_id": item, "name": name, "trigger_type": "order_paid", "enabled": true, "priority": 100, "config_json": "{}", "actions": actions}
			}
			api.create("/api/v1/automation-rules", rule("direct", "item-1", action(map[string]any{"card_id": direct}), action(map[string]any{"action_type": "send_template", "delivery_template_id": plain, "sort_order": 1})))
			api.create("/api/v1/automation-rules", rule("bound", "item-2", action(map[string]any{"action_type": "send_template", "delivery_template_id": variable,
				"template_bindings": []any{map[string]any{"key": "code", "card_id": bound, "delivery_count": 1}}})))

			// existing 是读取接口返回的规则，原样提交必须成功。
			for _, existing := range api.listRules("acc1") {
				// path 是规则地址。
				path := fmt.Sprintf("/api/v1/automation-rules/%d", int64(existing["id"].(float64)))
				// status、response 是回写结果。
				if status, response := api.call(http.MethodPut, path, existing); status >= 300 {
					t.Fatalf("规则 %v 原样回写: %d %s", existing["name"], status, response)
				}
			}
			if count(`SELECT COUNT(*) FROM automation_action_template_bindings WHERE variable_key='code'`) != 1 {
				t.Fatal("回写后变量绑定应保留")
			}
			// conflicting 是两个变量键字段不一致的请求。
			conflicting := rule("conflict", "item-2", action(map[string]any{"action_type": "send_template", "delivery_template_id": variable,
				"template_bindings": []any{map[string]any{"key": "code", "variable_key": "other", "card_id": bound, "delivery_count": 1}}}))
			// status、response 是冲突请求结果。
			if status, response := api.call(http.MethodPost, "/api/v1/automation-rules", conflicting); status != http.StatusBadRequest || !strings.Contains(response, "不一致") {
				t.Fatalf("变量键冲突: %d %s", status, response)
			}

			refuse(fmt.Sprintf("/api/v1/cards/%d", direct))
			refuse(fmt.Sprintf("/api/v1/cards/%d", bound))
			refuse(fmt.Sprintf("/api/v1/delivery-templates/%d", plain))
			refuse(fmt.Sprintf("/api/v1/delivery-templates/%d", variable))

			// channel 是带账号绑定与待发通知的渠道。
			channel := api.create("/api/v1/notifications/channels", map[string]any{"name": "hook", "type": "webhook", "config": `{"webhook_url":"http://127.0.0.1:9/x"}`, "enabled": true})
			exec(`INSERT INTO message_notifications (cookie_id, channel_id) VALUES ('acc1', ?)`, channel)
			exec(`INSERT INTO notification_outbox (channel_id, event_type, body, status, last_error) VALUES (?, 'system_error', 'b', 'dead', '')`, channel)
			remove(fmt.Sprintf("/api/v1/notifications/channels/%d", channel))
			if count(`SELECT COUNT(*) FROM message_notifications`)+count(`SELECT COUNT(*) FROM notification_outbox`) != 0 {
				t.Fatal("删除渠道应级联清理绑定与待发通知")
			}

			remove("/api/v1/accounts/acc1")
			// table 是账号删除后必须清空的表。
			for _, table := range []string{"cookie_status", "item_info", "automation_rules", "orders", "chat_sessions"} {
				if count(`SELECT COUNT(*) FROM `+table+` WHERE cookie_id='acc1'`) != 0 {
					t.Fatalf("删除账号后 %s 仍有数据", table)
				}
			}
			if count(`SELECT COUNT(*) FROM automation_rule_actions`)+count(`SELECT COUNT(*) FROM automation_action_template_bindings`) != 0 {
				t.Fatal("删除账号应级联清理规则动作与绑定")
			}
			remove(fmt.Sprintf("/api/v1/cards/%d", bound))
			remove(fmt.Sprintf("/api/v1/delivery-templates/%d", variable))

			// 第二个用户带齐 RESTRICT 链路上的数据，删除用户必须按正确顺序级联。
			exec(`INSERT INTO users (id, username, email, password_hash) VALUES (500, 'u500', 'u500@example.invalid', 'x')`)
			exec(`INSERT INTO cookies (id, value, user_id) VALUES ('acc500', 'v', 500)`)
			// other 是第二个用户的卡密标识。
			exec(`INSERT INTO delivery_templates (id, user_id, name) VALUES (2001, 500, 'bt')`)
			exec(`INSERT INTO delivery_template_messages (template_id, sort_order, content) VALUES (2001, 0, 'x')`)
			exec(`INSERT INTO notification_channels (id, name, type, config, user_id) VALUES (2001, 'bh', 'webhook', '{}', 500)`)
			// other、otherErr 是第二个用户的卡密。
			other, otherErr := store.Cards.Create(ctx, &db.CardFull{Name: "other", Type: "text", TextContent: "x", Enabled: true, UserID: 500})
			if otherErr != nil {
				t.Fatal(otherErr)
			}
			exec(`INSERT INTO automation_rules (id, user_id, cookie_id, name, trigger_type, config_json) VALUES (2001, 500, 'acc500', 'br', 'order_paid', '{}')`)
			exec(`INSERT INTO automation_rule_actions (id, rule_id, action_type, card_id, message_template, config_json) VALUES (2001, 2001, 'send_card', ?, '', '{}')`, other)
			exec(`INSERT INTO automation_rule_actions (id, rule_id, action_type, delivery_template_id, message_template, config_json) VALUES (2002, 2001, 'send_template', 2001, '', '{}')`)
			exec(`INSERT INTO automation_action_template_bindings (action_id, variable_key, card_id) VALUES (2002, 'k', ?)`, other)
			exec(`INSERT INTO message_notifications (cookie_id, channel_id) VALUES ('acc500', 2001)`)
			remove("/api/v1/admin/users/500")
			// query 是删除用户后必须为零的计数。
			for _, query := range []string{
				`SELECT COUNT(*) FROM cookies WHERE user_id=500`, `SELECT COUNT(*) FROM cards WHERE user_id=500`,
				`SELECT COUNT(*) FROM delivery_templates WHERE user_id=500`, `SELECT COUNT(*) FROM delivery_template_messages WHERE template_id=2001`,
				`SELECT COUNT(*) FROM automation_rules WHERE user_id=500`, `SELECT COUNT(*) FROM automation_rule_actions WHERE rule_id=2001`,
				`SELECT COUNT(*) FROM notification_channels WHERE user_id=500`, `SELECT COUNT(*) FROM message_notifications`,
			} {
				if count(query) != 0 {
					t.Fatalf("删除用户后仍有数据: %s", query)
				}
			}
			if admin.ID == 500 {
				t.Fatal("夹具用户标识冲突")
			}
		})
	}
}
