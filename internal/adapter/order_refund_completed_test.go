package adapter

import (
	"context"
	"testing"

	"xianyu-go/internal/db"
)

// TestOrderRefundCompletedNotifies 验证同步首次发现“交易成功后有退款”时提醒一次，退款消息已提醒过的不重复。
func TestOrderRefundCompletedNotifies(t *testing.T) {
	// f 是用例夹具，订单写入直接驱动分发器。
	f := newRefundRequestFixture(t)
	f.store.Orders.SetStatusObserver(f.dispatcher.Observe)
	// refund 模拟同步写入带退款标记的已完成订单。
	refund := func(orderID string) {
		t.Helper()
		if err := f.store.Orders.Upsert(context.Background(), orderID, db.OrderUpsertOpts{CookieID: "cid", OrderStatus: "completed", PlatformSnapshot: true, HasRefund: true}); err != nil { // err 是订单写入错误。
			t.Fatal(err)
		}
	}
	refund("order-1")
	// notice 是首次发现退款的提醒。
	if notice := f.expect("首次发现退款", 1)[0]; notice.Title != "交易成功后有退款" || notice.Amount != "9.90" {
		t.Fatalf("通知错误：%+v", notice)
	}
	refund("order-1")
	f.expect("再次同步", 0)
	refund("order-history")
	f.expect("首次同步的历史退款", 0)

	f.upsertStatus("order-card", "shipped")
	f.dispatcher.ObserveRequest(f.card("cid", "order-card", "", "c1"))
	// 夹具未写明卖家身份，但本地订单属于该账号，因此立即提醒。
	f.expect("退款消息", 1)
	refund("order-card")
	f.expect("退款消息已提醒", 0)
}

// TestOrderRefundPendingSentForCompletedRefund 验证待补发的退款消息在订单同步为“交易成功，有退款”后补发。
func TestOrderRefundPendingSentForCompletedRefund(t *testing.T) {
	// f 是用例夹具。
	f := newRefundRequestFixture(t)
	f.store.Orders.SetStatusObserver(f.dispatcher.Observe)
	f.dispatcher.ObserveRequest(f.card("cid", "order-new", "item-new", "m1"))
	f.expect("无法确认的卡片", 0)
	f.upsertStatus("order-new", "completed")
	f.sweep()
	f.expect("已完成但没有退款", 0)
	if _, err := f.store.DB.Exec(`UPDATE orders SET has_refund=1 WHERE order_id='order-new'`); err != nil { // err 是写入退款标记的错误。
		t.Fatal(err)
	}
	f.sweep()
	// notice 是补发的通知。
	if notice := f.expect("标注退款后", 1)[0]; notice.Title != "交易成功后有退款" {
		t.Fatalf("补发通知错误：%+v", notice)
	}
	f.sweep()
	f.expect("补发只发一次", 0)
}
