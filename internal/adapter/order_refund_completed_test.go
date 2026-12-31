package adapter

import (
	"context"
	"testing"
	"time"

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

// TestOrderRefundCompletedMergesReportedRefund 验证退款中已提醒过后，订单先同步为已完成、再首次读到退款标记时不重复提醒；
// 超过合并时限或有尚未发出的新退款消息时仍会提醒。
func TestOrderRefundCompletedMergesReportedRefund(t *testing.T) {
	// name 是用例名称；card 表示先收到退款消息，wait 是读到标记前经过的时间，pending 表示期间有未发出的新消息，want 是期望提醒数。
	for name, tc := range map[string]struct {
		// card、pending 分别表示先收到退款消息、期间有未发出的新退款消息。
		card, pending bool
		// wait 是读到退款标记前经过的时间。
		wait time.Duration
		// want 是读到退款标记后的提醒数。
		want int
	}{
		"退款消息已提醒": {card: true, wait: time.Hour},
		"同步已提醒":   {wait: time.Hour},
		"超过合并时限":  {wait: 25 * time.Hour, want: 1},
		"有待发的新消息": {pending: true, wait: time.Hour, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			// f 是用例夹具。
			f := newRefundRequestFixture(t)
			f.store.Orders.SetStatusObserver(f.dispatcher.Observe)
			// start 是固定的测试起始时间。
			start := time.Now()
			f.dispatcher.now = func() time.Time { return start }
			if tc.card {
				f.dispatcher.ObserveRequest(f.card("cid", "order-1", "", "m1"))
				f.expect("退款消息", 1)
				f.upsertStatus("order-1", "refunding")
				f.expect("退款中与消息合并", 0)
			} else {
				f.upsertStatus("order-1", "refunding")
				f.expect("退款中", 1)
			}
			f.upsertStatus("order-1", "completed")
			f.expect("不带标记的已完成", 0)
			// 重启后仍须依据数据库登记判断。
			f.restart()
			f.store.Orders.SetStatusObserver(f.dispatcher.Observe)
			f.dispatcher.now = func() time.Time { return start.Add(tc.wait) }
			if tc.pending {
				f.dispatcher.recordPending(context.Background(), refundNoticeKey{accountID: "cid", orderID: "order-1"}, "m2", "测试")
			}
			if err := f.store.Orders.Upsert(context.Background(), "order-1", db.OrderUpsertOpts{CookieID: "cid", OrderStatus: "completed", PlatformSnapshot: true, HasRefund: true}); err != nil { // err 是写入退款标记的错误。
				t.Fatal(err)
			}
			f.expect("首次读到退款标记", tc.want)
		})
	}
}
