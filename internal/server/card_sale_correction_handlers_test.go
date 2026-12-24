package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// TestCardSaleCorrectionEndpoints 端到端验证补录、单条改成本、批量修正的契约、错误码，以及销售统计随之变化。
func TestCardSaleCorrectionEndpoints(t *testing.T) {
	// fixture 是带 K3 未售库存与 order-sale 已售记录的夹具；cleanup 释放数据库。
	fixture, cleanup := newSaleFixture(t)
	defer cleanup()
	for /* statement 是补齐订单金额与待发货订单的准备语句 */ _, statement := range []string{
		`UPDATE orders SET amount='9.90' WHERE order_id='order-sale'`,
		`INSERT INTO orders (order_id,amount,order_status,cookie_id) VALUES ('order-wait','5.00','pending_ship','acc1')`,
	} {
		// err 保存准备语句的执行错误。
		if _, err := fixture.store.DB.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	// base 是夹具卡密组的售出记录路径。
	base := "/api/v1/cards/" + strconv.FormatInt(fixture.cardID, 10) + "/sale-records"
	// send 以管理员会话发送 JSON 请求。
	send := func(method, path, body string) (*httptest.ResponseRecorder, *http.Request) {
		// request、recorder 是模拟请求与响应记录器。
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(fixture.sessionCookie)
		// recorder 记录被测处理器写出的响应。
		recorder := httptest.NewRecorder()
		fixture.handler.ServeHTTP(recorder, request)
		return recorder, request
	}
	for /* tc 是错误请求及期望的状态码与错误码 */ _, tc := range []struct {
		method, path, body, code string
		status                   int
	}{
		{"POST", base, `{"content":"nope"}`, "card_not_in_stock", 409},
		{"POST", base, `{"content":"K1","allow_missing_stock":true}`, "card_already_recorded", 409},
		{"POST", base, `{"content":"K3","order_id":"order-wait"}`, "order_not_shipped", 409},
		{"POST", base, `{"content":"K3","order_id":"none"}`, "order_not_found", 404},
		{"POST", base, `{"content":""}`, "", 400},
		{"POST", base, `{`, "", 400},
		{"POST", "/api/v1/cards/abc/sale-records", `{}`, "", 400},
		{"POST", "/api/v1/cards/" + strconv.FormatInt(fixture.otherCardID, 10) + "/sale-records", `{"content":"X1"}`, "", 403},
		{"PUT", base + "/999999/cost", `{"unit_cost":"1"}`, "sale_record_not_found", 404},
		{"PUT", base + "/1/cost", `{}`, "", 400},
		{"PUT", base + "/abc/cost", `{"unit_cost":"1"}`, "", 400},
		{"PUT", base + "/1/cost", `{`, "", 400},
		{"POST", base + "/cost-backfill/preview", `{`, "", 400},
		{"POST", base + "/cost-backfill/preview", `{"sold_from":2,"sold_before":1}`, "", 400},
		{"POST", base + "/cost-backfill", `{`, "", 400},
		{"POST", base + "/cost-backfill", `{"unit_cost":"1"}`, "", 400},
		{"POST", base + "/cost-backfill", `{"unit_cost":"1","preview_token":"stale"}`, "sale_cost_changed", 409},
	} {
		// recorder 是错误响应，正文不得带出请求中的卡密。
		recorder, _ := send(tc.method, tc.path, tc.body)
		if recorder.Code != tc.status || (tc.code != "" && !strings.Contains(recorder.Body.String(), `"`+tc.code+`"`)) || strings.Contains(recorder.Body.String(), "K3") {
			t.Fatalf("%s %s %s => %d %s", tc.method, tc.path, tc.body, recorder.Code, recorder.Body.String())
		}
	}

	// recorder、request 是成功补录 K3 的响应与请求。
	recorder, request := send("POST", base, `{"content":"K3","order_id":"order-sale","unit_cost":"1.50"}`)
	assertOpenAPISuccessResponse(t, request, recorder)
	// sale 是补录响应。
	var sale manualCardSaleResponse
	// err 保存补录响应的解析错误。
	if err := json.Unmarshal(recorder.Body.Bytes(), &sale); err != nil || !sale.RemovedFromStock || sale.ID == 0 || recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("补录响应: %+v %v", sale, err)
	}
	// 列表展示来源与成本。
	if recorder, _ = fixture.get(base + "?search=K3"); !strings.Contains(recorder.Body.String(), `"cost":"1.50"`) || !strings.Contains(recorder.Body.String(), `"source":"manual"`) {
		t.Fatalf("列表: %s", recorder.Body.String())
	}
	recorder, request = send("PUT", base+"/"+strconv.FormatInt(sale.ID, 10)+"/cost", `{"unit_cost":"2.00"}`)
	assertOpenAPISuccessResponse(t, request, recorder)

	// preview 只命中自动发出的零成本 K1。
	recorder, request = send("POST", base+"/cost-backfill/preview", `{"unit_cost":"3.00"}`)
	assertOpenAPISuccessResponse(t, request, recorder)
	// preview 保存批量修正预览响应。
	var preview cardSaleCostPreviewResponse
	// err 保存预览响应的解析错误。
	if err := json.Unmarshal(recorder.Body.Bytes(), &preview); err != nil || preview.Records != 1 || preview.Orders != 1 || preview.OldCost != "0.00" || preview.NewCost != "3.00" {
		t.Fatalf("预览: %+v %v", preview, err)
	}
	recorder, request = send("POST", base+"/cost-backfill", `{"unit_cost":"3.00","preview_token":"`+preview.PreviewToken+`"}`)
	assertOpenAPISuccessResponse(t, request, recorder)
	if !strings.Contains(recorder.Body.String(), `"updated":1`) {
		t.Fatal(recorder.Body.String())
	}
	// 销售统计计入两条成本：2.00 + 3.00，毛利为 9.90 − 5.00。
	if recorder, _ = fixture.get("/api/v1/analytics/sales?start_date=&end_date=&timezone_offset_minutes=0"); !strings.Contains(recorder.Body.String(), `"cost_amount":5,`) || !strings.Contains(recorder.Body.String(), `"gross_profit":4.9,`) {
		t.Fatalf("销售统计: %d %s", recorder.Code, recorder.Body.String())
	}
}
