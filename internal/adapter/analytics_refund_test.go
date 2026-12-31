package adapter

import (
	"context"
	"testing"

	analyticsapp "xianyu-go/internal/application/analytics"
	"xianyu-go/internal/db"
)

// TestAnalyticsRepositoryUsesNetAmountAfterRefund 验证仪表盘 SQL 汇总扣除已退金额、超额退款按实付扣除，逐单查询带出已退金额。
func TestAnalyticsRepositoryUsesNetAmountAfterRefund(t *testing.T) {
	// store、cleanup 保存临时数据库及关闭责任。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 限制本测试所有数据库操作的生命周期。
	ctx := context.Background()
	// orders 是三笔已完成订单的实付金额（元）与已退金额（分）。
	orders := map[string]struct {
		// amount 是实付金额；refunded 是已退金额（分），0 表示金额未知。
		amount   string
		refunded int64
	}{"net-part": {"100", 3550}, "net-over": {"20", 9999}, "net-unknown": {"5", 0}}
	// orderID、order 是当前写入的订单。
	for orderID, order := range orders {
		// err 是订单写入错误。
		if err := store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{CookieID: "cid", ItemID: "item-1", OrderStatus: "completed", Amount: order.amount, HasRefund: true, RefundedCents: order.refunded}); err != nil {
			t.Fatal(err)
		}
	}
	// repository、filter 是统计适配器与已完成订单筛选条件。
	repository, filter := NewAnalyticsRepository(store), analyticsapp.Filter{Statuses: []string{"completed"}}
	// revenue、err 是收益汇总：100-35.50+0+5=69.50。
	revenue, err := repository.QueryRevenue(ctx, filter)
	if err != nil || revenue.TotalCents != 6950 || revenue.TotalOrders != 3 {
		t.Fatalf("revenue=%+v err=%v", revenue, err)
	}
	// items、itemErr 是按商品聚合的净额。
	items, itemErr := repository.QueryItem(ctx, filter)
	if itemErr != nil || len(items) != 1 || items[0].TotalCents != 6950 {
		t.Fatalf("items=%+v err=%v", items, itemErr)
	}
	// daily、dailyErr 是按日聚合的逐单记录。
	daily, dailyErr := repository.QueryDaily(ctx, filter)
	if dailyErr != nil || len(daily) != 3 {
		t.Fatalf("daily=%+v err=%v", daily, dailyErr)
	}
	// record 是仪表盘逐单记录。
	for _, record := range daily {
		if record.RefundedCents != orders[record.OrderID].refunded {
			t.Fatalf("按日记录已退金额异常: %+v", record)
		}
	}
	// sales、salesErr 是销售统计逐单记录。
	sales, salesErr := repository.QuerySalesDaily(ctx, filter)
	if salesErr != nil || len(sales) != 3 {
		t.Fatalf("sales=%+v err=%v", sales, salesErr)
	}
	// record 是销售统计逐单记录。
	for _, record := range sales {
		if record.RefundedCents != orders[record.OrderID].refunded {
			t.Fatalf("销售记录已退金额异常: %+v", record)
		}
	}
}
