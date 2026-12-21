package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"xianyu-go/internal/db"
)

// TestAutomationProductMatchingAPI 验证真实鉴权路由接受可选账号，并拒绝无账号的具体商品及非法名称条件。
func TestAutomationProductMatchingAPI(t *testing.T) {
	// srv、store、cleanup 保存隔离 HTTP 服务、SQLite 仓储及生命周期清理。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// router 是真实版本路由；session 为仅限测试本地服务的登录会话。
	router := srv.Router()
	// session 是隔离服务的已鉴权用户会话。
	session := loginHelper(t, router)
	// cardID、cardErr 是当前用户可用卡密组及创建错误。
	cardID, cardErr := store.Cards.Create(context.Background(), &db.CardFull{Name: "fixture", Type: "text", TextContent: "fixture", Enabled: true, UserID: 1})
	if cardErr != nil {
		t.Fatal(cardErr)
	}
	// scenario 定义每次请求的商品条件、账号及预期 HTTP 状态。
	for _, scenario := range []struct {
		// account、item 是请求显式范围；config 是商品条件 JSON；status 为预期状态码。
		account string
		item    string
		config  string
		status  int
	}{
		{"", "", `{\"product_match_mode\":\"name\",\"product_name\":\"会员\",\"product_spec\":\"single\"}`, 200},
		{"", "", `{\"allow_all_items\":true}`, 200},
		{"", "missing", `{}`, 400},
		{"other-owner", "", `{}`, 400},
		{"", "", `{\"product_match_mode\":\"name\",\"product_name\":\"会员\"}`, 400},
	} {
		// body 是完整版本化请求；request、response 用于真实路由和 OpenAPI 响应校验。
		body := `{"cookie_id":"` + scenario.account + `","item_id":"` + scenario.item + `","name":"fixture","trigger_type":"order_paid","enabled":true,"priority":100,"config_json":"` + scenario.config + `","actions":[{"action_type":"send_card","card_id":` + itoa(cardID) + `,"delivery_count":1,"delay_seconds":0,"config_json":"{}","enabled":true,"sort_order":1,"message_template":""}]}`
		// request 将完整 DTO 送入真实版本化路由。
		request := httptest.NewRequest(http.MethodPost, "/api/v1/automation-rules", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(session)
		// response 收集状态与响应体以验证统一契约。
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != scenario.status {
			t.Fatalf("请求状态=%d，预期=%d: %s", response.Code, scenario.status, response.Body.String())
		}
		assertOpenAPIResponse(t, request, response)
	}
}
