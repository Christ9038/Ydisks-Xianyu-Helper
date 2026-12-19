package mtopsim_test

import (
	"context"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// TestStandardSoldOrdersEmptyPaginationStatusAndPermission 使用 mtopsim 覆盖个人号通用已售订单的空列表、分页结束、状态映射、completed_at 与权限错误识别。
func TestStandardSoldOrdersEmptyPaginationStatusAndPermission(t *testing.T) {
	// gateway 是无网络的状态化 MTOP 网关模拟器。
	gateway := mtopsim.New()
	// cookie 是模拟卖家的完整登录凭证。
	cookie := gateway.AddAccount("20001", "测试卖家")
	// client 是挂接模拟传输器与快速节拍器的真实生产 MTOP 客户端。
	client := gateway.Client()
	// ctx 是后台节流上下文。
	ctx := mtop.WithBackgroundPacing(context.Background())

	t.Run("empty_list", func(t *testing.T) {
		// page、err 是空订单账号的第一页返回与错误。
		page, err := client.FetchStandardSoldOrdersPage(ctx, cookie, 1, 10)
		if err != nil {
			t.Fatalf("空列表应成功返回，err=%v", err)
		}
		if len(page.Items) != 0 || page.NextPage {
			t.Fatalf("空列表预期 0 条且 NextPage=false，实际 len=%d next=%v", len(page.Items), page.NextPage)
		}
	})

	t.Run("merchant_permission_denied_only_matches_permission", func(t *testing.T) {
		gateway.SetMerchantSoldDenied("20001", true)
		defer gateway.SetMerchantSoldDenied("20001", false)
		// permErr 是无商家权限时 merchant 接口返回的平台错误。
		_, permErr := client.FetchSoldOrdersPage(ctx, cookie, 1, 30)
		if !mtop.IsMerchantPermissionDeniedErr(permErr) {
			t.Fatalf("无商家权限错误应被识别为可回退，err=%v", permErr)
		}
		gateway.SetRiskControl("20001", true)
		// riskErr 是账号触发风控时 merchant 接口返回的平台错误。
		_, riskErr := client.FetchSoldOrdersPage(ctx, cookie, 1, 30)
		gateway.SetRiskControl("20001", false)
		if mtop.IsMerchantPermissionDeniedErr(riskErr) {
			t.Fatalf("风控错误绝不能识别为无商家权限，err=%v", riskErr)
		}
	})

	t.Run("merchant_finish_time_only_for_success", func(t *testing.T) {
		// sellerCookie 是独立卖家账号的凭证。
		sellerCookie := gateway.AddAccount("20002", "商家卖家")
		// itemID 是该卖家的商品。
		itemID := gateway.AddItem("20002", "数字商品", "1.00", false)
		// orderID 是确认收货的订单。
		orderID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30100", BuyerNick: "买家G", Amount: "1.00"})
		gateway.PayOrder(orderID)
		// finishedAt 是固定的结束时间。
		finishedAt := time.Date(2026, 12, 18, 9, 30, 45, 0, time.UTC)
		gateway.SetOrderCompletedAt(orderID, finishedAt)
		gateway.ConfirmReceipt(orderID)
		// closedID 是带结束时间但交易关闭的订单。
		closedID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30101", BuyerNick: "买家H", Amount: "1.00"})
		gateway.CloseOrder(closedID)
		gateway.SetOrderCompletedAt(closedID, finishedAt)
		// page、err 是 merchant 接口解析结果。
		page, err := client.FetchSoldOrdersPage(ctx, sellerCookie, 1, 30)
		if err != nil || len(page.Items) != 2 {
			t.Fatalf("page=%+v err=%v", page, err)
		}
		// item 是逐笔核对的订单。
		for _, item := range page.Items {
			// want 仅交易成功订单带确认收货时间。
			want := ""
			if item.OrderID == orderID {
				want = finishedAt.Format(time.RFC3339)
			}
			if item.CompletedAt != want {
				t.Fatalf("订单 %s completed_at=%q want=%q", item.OrderID, item.CompletedAt, want)
			}
		}
	})

	t.Run("status_mapping_completed_at_and_pagination_end", func(t *testing.T) {
		// itemID 是模拟卖家的在售商品标识。
		itemID := gateway.AddItem("20001", "数字商品", "12.50", false)
		// waitPayID 是待付款订单号。
		waitPayID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30001", BuyerNick: "买家A", Amount: "12.50"})
		// pendingShipID 是待发货订单号。
		pendingShipID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30002", BuyerNick: "买家B", Amount: "12.50", Bargain: true})
		gateway.PayOrder(pendingShipID)
		// shippedID 是已发货订单号。
		shippedID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30003", BuyerNick: "买家C", Amount: "12.50"})
		gateway.PayOrder(shippedID)
		// consignErr 是推进测试订单到已发货阶段的错误。
		if _, _, _, consignErr := client.ConsignContext(ctx, cookie, shippedID); consignErr != nil {
			t.Fatalf("发货失败: %v", consignErr)
		}
		// completedID 是已确认收货订单号。
		completedID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30004", BuyerNick: "买家D", Amount: "12.50"})
		gateway.PayOrder(completedID)
		// expectedCompletedAt 是固定 UTC 确认收货时间，用于精确断言 RFC3339 映射。
		expectedCompletedAt := time.Date(2026, 12, 18, 9, 30, 45, 0, time.UTC)
		gateway.SetOrderCompletedAt(completedID, expectedCompletedAt)
		gateway.ConfirmReceipt(completedID)
		// closedID 是已关闭订单号。
		closedID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30005", BuyerNick: "买家E", Amount: "12.50"})
		gateway.CloseOrder(closedID)
		// refundingID 是退款中订单号。
		refundingID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30006", BuyerNick: "买家F", Amount: "12.50"})
		gateway.PayOrder(refundingID)
		gateway.SetOrderInRefund(refundingID, true)
		// extraIndex 额外创建 6 笔订单以验证超过 10 条时的两页分页与正常结束。
		for extraIndex := 0; extraIndex < 6; extraIndex++ {
			gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "30099", BuyerNick: "买家Z", Amount: "12.50"})
		}

		// page1、err1 是第 1 页（10 条）结果。
		page1, err1 := client.FetchStandardSoldOrdersPage(ctx, cookie, 1, 10)
		if err1 != nil || len(page1.Items) != 10 || !page1.NextPage {
			t.Fatalf("第 1 页预期 10 条且 NextPage=true，实际 len=%d next=%v err=%v", len(page1.Items), page1.NextPage, err1)
		}
		// page2、err2 是第 2 页（剩余 2 条）结果。
		page2, err2 := client.FetchStandardSoldOrdersPage(ctx, cookie, 2, 10)
		if err2 != nil || len(page2.Items) != 2 || page2.NextPage {
			t.Fatalf("第 2 页预期 2 条且 NextPage=false，实际 len=%d next=%v err=%v", len(page2.Items), page2.NextPage, err2)
		}

		// byID 汇总两页订单便于逐单断言状态与完成时间映射。
		byID := make(map[string]mtop.SoldOrder, 12)
		// item 是当前汇总的单笔订单。
		for _, item := range append(page1.Items, page2.Items...) {
			byID[item.OrderID] = item
		}
		// wantStatus 记录各状态订单的预期本地状态。
		wantStatus := map[string]string{
			waitPayID:     "processing",
			pendingShipID: "pending_ship",
			shippedID:     "shipped",
			completedID:   "completed",
			closedID:      "cancelled",
			refundingID:   "refunding",
		}
		// orderID、expected 是待核对的订单号与预期状态。
		for orderID, expected := range wantStatus {
			// got 是接口解析出的订单对象。
			got, ok := byID[orderID]
			if !ok {
				t.Fatalf("分页结果缺少订单 %s", orderID)
			}
			if got.OrderStatus != expected {
				t.Fatalf("订单 %s 状态=%q want=%q", orderID, got.OrderStatus, expected)
			}
		}
		if !byID[pendingShipID].IsBargain {
			t.Fatal("砍价订单应识别 IsBargain=true")
		}
		// gotCompleted 是接口解析出的已完成订单确认收货时间。
		if gotCompleted := byID[completedID].CompletedAt; gotCompleted != expectedCompletedAt.Format(time.RFC3339) {
			t.Fatalf("completed_at=%q want=%q", gotCompleted, expectedCompletedAt.Format(time.RFC3339))
		}
		if byID[waitPayID].CompletedAt != "" {
			t.Fatalf("未完成订单不应带有 completed_at，实际=%q", byID[waitPayID].CompletedAt)
		}
	})
}
