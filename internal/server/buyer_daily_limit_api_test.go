package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestMultiDB_BuyerDailyLimitRuleAPI 经真实路由验证两类规则的每日限制开关可创建、读回和关闭，非法配置与未登录请求被拒绝。
func TestMultiDB_BuyerDailyLimitRuleAPI(t *testing.T) {
	// target 是当前数据库方言。
	for _, target := range serverDialectTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			// srv 是目标方言测试服务器。
			srv, _ := target.newServer(t, nil)
			// handler、cookie 是真实路由和管理员会话。
			handler := srv.Router()
			// cookie 是管理员登录凭证。
			cookie := loginHelper(t, handler)
			// call 发起一次带会话的请求。
			call := func(method, path, body string, session *http.Cookie) *httptest.ResponseRecorder {
				// request 是当前请求。
				request := httptest.NewRequest(method, path, strings.NewReader(body))
				request.Header.Set("Content-Type", "application/json")
				if session != nil {
					request.AddCookie(session)
				}
				// recorder 保存响应。
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, request)
				return recorder
			}
			// ruleBody 构造规则请求体。
			ruleBody := func(trigger, config string) string {
				// encoded 是配置字符串的 JSON 编码。
				encoded, _ := json.Marshal(config)
				return fmt.Sprintf(`{"cookie_id":"acc1","name":%q,"trigger_type":%q,"enabled":true,"priority":100,"config_json":%s,"actions":[{"action_type":"send_text","message_template":"hi","enabled":true}]}`, trigger, trigger, encoded)
			}
			// configs 读取列表接口返回的各触发类型配置。
			configs := func() map[string]string {
				// response 是列表响应。
				response := call(http.MethodGet, "/api/v1/automation-rules", "", cookie)
				// rules 是响应中的规则。
				var rules []struct {
					// ID、TriggerType、ConfigJSON 是本用例关心的字段。
					ID          int64  `json:"id"`
					TriggerType string `json:"trigger_type"`
					ConfigJSON  string `json:"config_json"`
				}
				// err 是解码错误。
				if err := json.Unmarshal(response.Body.Bytes(), &rules); err != nil || response.Code != http.StatusOK {
					t.Fatalf("list status=%d body=%s err=%v", response.Code, response.Body, err)
				}
				// result 按触发类型保存配置与规则 ID。
				result := map[string]string{}
				// rule 是当前规则。
				for _, rule := range rules {
					result[rule.TriggerType] = rule.ConfigJSON
					result[rule.TriggerType+"/id"] = fmt.Sprint(rule.ID)
				}
				return result
			}
			// trigger 是支持每日限制的触发类型。
			for _, trigger := range []string{"buyer_reviewed", "review_missing_timeout"} {
				// created 是创建响应。
				created := call(http.MethodPost, "/api/v1/automation-rules", ruleBody(trigger, `{"buyer_daily_once":true}`), cookie)
				if created.Code != http.StatusOK && created.Code != http.StatusCreated {
					t.Fatalf("create %s status=%d body=%s", trigger, created.Code, created.Body)
				}
				// stored 是读回的配置。
				stored := configs()
				if !strings.Contains(stored[trigger], `"buyer_daily_once":true`) {
					t.Fatalf("%s 开关未保留: %s", trigger, stored[trigger])
				}
				// updated 是关闭开关的响应。
				updated := call(http.MethodPut, "/api/v1/automation-rules/"+stored[trigger+"/id"], ruleBody(trigger, `{}`), cookie)
				if updated.Code != http.StatusOK || strings.Contains(configs()[trigger], "buyer_daily_once") {
					t.Fatalf("update %s status=%d body=%s", trigger, updated.Code, updated.Body)
				}
				// invalid 是非对象配置的响应。
				invalid := call(http.MethodPost, "/api/v1/automation-rules", ruleBody(trigger, `not-json`), cookie)
				if invalid.Code != http.StatusBadRequest {
					t.Fatalf("invalid status=%d body=%s", invalid.Code, invalid.Body)
				}
			}
			// anonymous 是未登录请求的响应。
			anonymous := call(http.MethodPost, "/api/v1/automation-rules", ruleBody("buyer_reviewed", `{}`), nil)
			if anonymous.Code != http.StatusUnauthorized {
				t.Fatalf("anonymous status=%d", anonymous.Code)
			}
		})
	}
}
