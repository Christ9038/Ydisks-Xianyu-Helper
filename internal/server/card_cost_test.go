package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// sendCardJSON 通过完整 Router 发送卡券请求并做 OpenAPI 契约校验。
func sendCardJSON(t *testing.T, handler http.Handler, session *http.Cookie, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	// request 是卡券请求。
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(session)
	// recorder 捕获响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	assertOpenAPIResponse(t, request, recorder)
	return recorder
}

// TestCardUnitCostAndSalesProfitEndToEnd 验证卡券单位成本经 HTTP 写入与读取（含非法值 400、省略保留），
// 以及售出记录按发货时成本快照计入销售统计的成本与毛利。
func TestCardUnitCostAndSalesProfitEndToEnd(t *testing.T) {
	// srv、store、cleanup 是测试服务、存储与清理函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是完整路由树。
	handler := srv.Router()
	// session 是管理员会话。
	session := loginHelper(t, handler)

	if // created 是带成本的 data 卡创建响应。
	created := sendCardJSON(t, handler, session, http.MethodPost, "/api/v1/cards", `{"name":"成本卡","type":"data","data_content":"K1\nK2","enabled":true,"unit_cost":"2.5"}`); created.Code != http.StatusOK {
		t.Fatalf("创建失败: %d %s", created.Code, created.Body.String())
	}
	if // invalid 是非法成本的创建响应。
	invalid := sendCardJSON(t, handler, session, http.MethodPost, "/api/v1/cards", `{"name":"坏成本","type":"text","text_content":"x","enabled":true,"unit_cost":"1.234"}`); invalid.Code != http.StatusBadRequest || !strings.Contains(invalid.Body.String(), "成本单价") {
		t.Fatalf("非法成本应 400: %d %s", invalid.Code, invalid.Body.String())
	}
	// list 是卡券列表响应。
	list := sendCardJSON(t, handler, session, http.MethodGet, "/api/v1/cards", "")
	// rows 是卡券列表。
	var rows []map[string]any
	if // err 是卡券列表 JSON 解码错误。
	err := json.Unmarshal(list.Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0]["unit_cost"] != "2.50" {
		t.Fatalf("列表应返回 unit_cost=2.50: %s err=%v", list.Body.String(), err)
	}
	// cardID 是新建卡券的标识。
	cardID := int64(rows[0]["id"].(float64))
	// cardPath 是该卡券的版本化路径。
	cardPath := "/api/v1/cards/" + strconv.FormatInt(cardID, 10)
	if // kept 是未提交成本的元数据更新响应，成本应保持不变。
	kept := sendCardJSON(t, handler, session, http.MethodPut, cardPath, `{"name":"成本卡改名","type":"data","enabled":true}`); kept.Code != http.StatusOK {
		t.Fatalf("更新失败: %d %s", kept.Code, kept.Body.String())
	}
	// card、getErr 是更新后的数据库记录。
	if card, getErr := store.Cards.Get(context.Background(), cardID); getErr != nil || card.UnitCostCents != 250 || card.Name != "成本卡改名" {
		t.Fatalf("省略成本应保留 250 分: %+v err=%v", card, getErr)
	}

	// ctx 是夹具写入上下文。
	ctx := context.Background()
	if // orderErr 是已完成订单写入错误。
	_, orderErr := store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,amount,order_status,cookie_id,created_at) VALUES ('profit-1','item1','9.90','completed','acc1','2026-12-01 04:00:00')`); orderErr != nil {
		t.Fatal(orderErr)
	}
	if // _, _, reserveErr 是按订单扣出一条卡密并快照成本的错误。
	_, _, reserveErr := store.Cards.ReserveBatchData(ctx, cardID, db.CardSaleMeta{CookieID: "acc1", OrderID: "profit-1"}); reserveErr != nil {
		t.Fatal(reserveErr)
	}
	// stats 是“全部”范围的销售统计响应。
	stats := sendCardJSON(t, handler, session, http.MethodGet, "/api/v1/analytics/sales?start_date=&end_date=&timezone_offset_minutes=0", "")
	// got 是销售统计 DTO。
	var got salesStatsResponse
	if // err 是销售统计 JSON 解码错误。
	err := json.Unmarshal(stats.Body.Bytes(), &got); err != nil || stats.Code != http.StatusOK {
		t.Fatalf("统计失败: %d %s err=%v", stats.Code, stats.Body.String(), err)
	}
	if got.CostAmount != 2.5 || got.GrossProfit != 7.4 || got.CostedOrders != 1 || got.SalesAmount != 9.9 {
		t.Fatalf("成本或毛利错误: %+v", got)
	}
}
