package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestRefundedOrderKeepsManualCancelAcrossSync 验证 #256 完整流程：单笔同步标注已退金额，
// 用户改成已取消后，单笔同步与批量同步都保留该状态和退款金额。
func TestRefundedOrderKeepsManualCancelAcrossSync(t *testing.T) {
	// srv、store、cleanup 是测试服务器、存储和清理函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// insertErr 是写入本地已完成订单的错误；下单时间在同步窗口内。
	if _, insertErr := store.DB.Exec(`INSERT INTO orders (order_id,item_id,cookie_id,order_status,amount,created_at) VALUES ('refund-order','item1','acc1','completed','100.00',?)`, time.Now().UTC().Add(-time.Hour).Format(time.DateTime)); insertErr != nil {
		t.Fatal(insertErr)
	}
	setTestMTop(srv, withMTopTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		// body 默认是订单列表响应，列表只给出交易成功，不含退款信息。
		body := `{"ret":["SUCCESS::调用成功"],"data":{"module":{"nextPage":"false","totalCount":"1","items":[{"commonData":{"orderId":"refund-order","itemId":"item1","orderStatus":"交易成功"},"buyerInfoVO":{"buyerId":"buyer-1"},"priceVO":{"totalPrice":"100.00","buyNum":"1"}}]}}}`
		if strings.Contains(req.URL.Query().Get("api"), "order.detail") {
			body = `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"4","orderMainTitle":"交易成功，有退款"},"components":[{"render":"orderStatusVO","data":{"orderStatusInfo":{"descRichText":[{"text":"￥35.50"},{"text":"退款已退回买家"}]}}}]}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})))
	// handler 是真实路由。
	handler := srv.Router()
	// cookie 是管理员登录会话。
	cookie := loginHelper(t, handler)
	// call 以管理员身份请求接口并校验响应码与契约，返回响应正文。
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		// req 是当前接口请求。
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		// rec 是捕获响应的记录器。
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertOpenAPIExpectedStatusResponse(t, req, rec, want)
		return rec.Body.Bytes()
	}
	// expect 核对列表与详情接口返回的状态和退款字段。
	expect := func(stage, status string) {
		t.Helper()
		// list 是订单列表响应。
		var list orderListResponse
		// err 是列表响应解析错误。
		if err := json.Unmarshal(call(http.MethodGet, "/api/v1/orders", "", http.StatusOK), &list); err != nil {
			t.Fatal(err)
		}
		// detail 是订单详情响应。
		var detail orderDetailResponse
		// err 是详情响应解析错误。
		if err := json.Unmarshal(call(http.MethodGet, "/api/v1/orders/refund-order", "", http.StatusOK), &detail); err != nil {
			t.Fatal(err)
		}
		if len(list.Data) != 1 {
			t.Fatalf("%s: 列表订单数=%d", stage, len(list.Data))
		}
		// order 依次是列表和详情中的同一订单。
		for _, order := range []orderDTO{list.Data[0], detail.Data} {
			if order.OrderStatus != status || !order.HasRefund || order.RefundedAmount != "35.50" || order.Amount != "100.00" {
				t.Fatalf("%s: status=%s refund=%v refunded=%q amount=%s", stage, order.OrderStatus, order.HasRefund, order.RefundedAmount, order.Amount)
			}
		}
	}

	call(http.MethodPost, "/api/v1/orders/refund-order/refresh", "", http.StatusOK)
	expect("单笔同步", "completed")
	call(http.MethodPut, "/api/v1/orders/refund-order", `{"order_status":"cancelled"}`, http.StatusOK)
	call(http.MethodPost, "/api/v1/orders/refund-order/refresh", "", http.StatusOK)
	expect("取消后单笔同步", "cancelled")
	// start 是批量同步任务的创建响应。
	var start orderRefreshJobStartResponse
	// err 是任务响应解析错误。
	if err := json.Unmarshal(call(http.MethodPost, "/api/v1/orders/refresh", `{}`, http.StatusAccepted), &start); err != nil {
		t.Fatal(err)
	}
	// result 是批量同步的完成结果，用来确认列表订单确实写入过。
	if result := waitOrderRefreshJob(t, handler, cookie, start.JobID); result.PartialFailure {
		t.Fatalf("批量同步失败: %+v", result)
	}
	expect("取消后批量同步", "cancelled")
}

// TestRefundedAmountText 验证已退金额按两位小数输出，未知金额省略。
func TestRefundedAmountText(t *testing.T) {
	// cents、want 是已退金额（分）与期望文本。
	for cents, want := range map[int64]string{0: "", 5: "0.05", 3550: "35.50"} {
		if got := /* got 是格式化结果。 */ refundedAmountText(cents); got != want {
			t.Errorf("cents=%d got=%q want=%q", cents, got, want)
		}
	}
}
