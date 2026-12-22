package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestChatOrdersEndpoint 验证会话订单接口：按账号与买家匹配、会话关联优先、带退款 API 结论与配置状态、缺失字段保持空值、越权 403。
func TestChatOrdersEndpoint(t *testing.T) {
	// fixture、cleanup 是带 acc1 账号与 order-sale 订单的测试夹具。
	fixture, cleanup := newSaleFixture(t)
	defer cleanup()
	// ctx 是夹具写入使用的上下文。
	ctx := context.Background()
	// admin 是卡密组与账号所有者。
	admin, _ := fixture.store.Users.GetByUsername(ctx, "admin")
	// cardID、err 是启用退款 API 的 API 卡密组。
	cardID, err := fixture.store.Cards.Create(ctx, &db.CardFull{Name: "API 组", Type: "api", UserID: admin.ID, Enabled: true,
		APIConfig: `{"url":"https://example.com/card","refund":{"enabled":true,"url":"https://example.com/refund"}}`})
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.store.Orders.Upsert(ctx, "order-api", db.OrderUpsertOpts{CookieID: "acc1", BuyerID: "buyer-1", ItemID: "item-2", ChatID: "chat-9",
		Amount: "4.40", Quantity: "5", SpecName: "版本", SpecValue: "月卡", ReceiverPhone: "13800000000", CreatedAt: "2026-12-01 10:00:00"}); err != nil {
		t.Fatal(err)
	}
	if _, err = fixture.store.Cards.RecordAPISale(ctx, cardID, db.CardSaleMeta{CookieID: "acc1", OrderID: "order-api", BuyerID: "buyer-1"}, "KEY", db.SaleStatusSold); err != nil {
		t.Fatal(err)
	}
	// claimedAt 是本次领取的时间，作为写结论的领取凭证。
	claimedAt := time.Now().Unix()
	// claimed 是退款记录领取结果。
	claimed, err := fixture.store.RefundChecks.Claim(ctx, db.APIRefundCheck{OrderID: "order-api", CardID: cardID, UserID: admin.ID, CookieID: "acc1", EventKey: "pnm-9"}, claimedAt)
	if err != nil || !claimed {
		t.Fatalf("claim: %v %v", claimed, err)
	}
	if // finished、finishErr 是写结论结果与错误。
	finished, finishErr := fixture.store.RefundChecks.Finish(ctx, db.APIRefundCheck{OrderID: "order-api", CardID: cardID, EventKey: "pnm-9", ClaimedAt: claimedAt, Status: db.RefundCheckRefundable, Message: "可退", HTTPStatus: 200}, claimedAt); finishErr != nil || !finished {
		t.Fatalf("finish: %v %v", finished, finishErr)
	}

	// recorder、request 是会话订单请求及响应。
	recorder, request := fixture.get("/api/v1/chat/orders?account_id=acc1&buyer_id=buyer-1&chat_id=chat-9&item_id=item-1")
	assertOpenAPISuccessResponse(t, request, recorder)
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("响应含收货信息，必须禁止缓存: %v", recorder.Header())
	}
	// result 是解码后的响应。
	var result chatOrdersResponse
	if err = json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Orders) != 2 || result.Orders[0].OrderID != "order-api" || result.Orders[0].Match != "chat" || result.Orders[1].OrderID != "order-sale" || result.Orders[1].Match != "item" {
		t.Fatalf("会话关联订单应排在前面: %+v", result.Orders)
	}
	// first 是会话关联的 API 发货订单。
	first := result.Orders[0]
	if !first.APIDelivered || !first.RefundAPIConfigured || len(first.RefundChecks) != 1 || first.RefundChecks[0].Status != "refundable" || first.RefundChecks[0].Message != "可退" || first.RefundChecks[0].EventKey != "pnm-9" ||
		first.Quantity != "5" || first.Amount != "4.40" || first.ReceiverPhone != "13800000000" || first.SpecValue != "月卡" {
		t.Fatalf("API 发货订单字段错误: %+v", first)
	}
	// second 是缺少份数和金额的数据卡订单，必须保持空值。
	second := result.Orders[1]
	if second.Quantity != "" || second.Amount != "" || second.APIDelivered || second.RefundChecks == nil {
		t.Fatalf("缺失字段不得补默认值: %+v", second)
	}

	// empty 是没有买家参数时的结果：只返回商品信息，不返回订单。
	empty, request := fixture.get("/api/v1/chat/orders?account_id=acc1")
	assertOpenAPISuccessResponse(t, request, empty)
	// got 是各类错误请求的响应。
	if got, _ := fixture.get("/api/v1/chat/orders"); got.Code != http.StatusBadRequest {
		t.Fatalf("缺少 account_id 应 400, got %d", got.Code)
	}
	if // got 是缺少 account_id 的响应。
	got, _ := fixture.get("/api/v1/chat/orders?account_id=acc-missing&buyer_id=buyer-1"); got.Code != http.StatusForbidden {
		t.Fatalf("非本人账号应 403, got %d", got.Code)
	}
}
