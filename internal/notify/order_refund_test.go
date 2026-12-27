package notify

import (
	"context"
	"strings"
	"testing"
)

// TestNotifyOrderRefundSubscriptions 验证退款通知投递给退款、人工处理、旧交易类别及全订阅渠道，不投递给无关类别。
func TestNotifyOrderRefundSubscriptions(t *testing.T) {
	// store、cleanup 是隔离数据库及其关闭函数。
	store, cleanup := newNotifyStoreBare(t)
	defer cleanup()
	// cases 是渠道订阅配置及是否应接收。
	cases := map[string]bool{``: true, `["order_refund"]`: true, `["manual_intervention_required"]`: true, `["delivery_result"]`: true,
		`["automation_order_paid"]`: false, `["violation_detected"]`: false}
	// expected 是渠道标识到是否应接收的映射。
	expected := map[int64]bool{}
	// types、want 是当前渠道的订阅配置与预期。
	for types, want := range cases {
		// id 是新建渠道标识。
		id := addWebhookChannel(t, store, "cid", "渠道"+types, "http://example.com/hook")
		// err 是写入订阅配置错误。
		if _, err := store.DB.Exec(`UPDATE notification_channels SET event_types=? WHERE id=?`, types, id); err != nil {
			t.Fatal(err)
		}
		expected[id] = want
	}
	// notifier 是真实通知器；带幂等键的通知只入队，不发起网络请求。
	notifier := New("cid", store, nil)
	// notice 是缺少金额和商品标题的退款通知。
	notice := OrderRefundNotice{AccountID: "cid", OrderID: "order-1", BuyerID: "b1", BuyerName: "小明", Title: "买家申请退款", Body: "请处理", IdempotencyKey: "refund-request:1"}
	// err 是入队错误。
	if err := notifier.NotifyOrderRefund(context.Background(), notice); err != nil {
		t.Fatal(err)
	}
	// id、want 是当前渠道及其预期。
	for id, want := range expected {
		// count 是该渠道的退款通知数；body 是其正文。
		var count int
		// body 是入队正文，没有记录时为空。
		var body string
		// err 是查询 outbox 错误。
		if err := store.DB.QueryRow(`SELECT COUNT(*),COALESCE(MAX(body),'') FROM notification_outbox WHERE channel_id=? AND event_type='order_refund'`, id).Scan(&count, &body); err != nil {
			t.Fatal(err)
		}
		if (count == 1) != want {
			t.Fatalf("渠道 %d 通知数=%d want=%v", id, count, want)
		}
		if want && (!strings.HasPrefix(body, "【退款通知】 买家申请退款\n") || !strings.Contains(body, "级别: 严重") || !strings.Contains(body, "小明 (ID: b1)") || strings.Contains(body, "金额")) {
			t.Fatalf("正文错误：%s", body)
		}
	}
	// invalid 是缺少账号或幂等键的无效通知，应被忽略。
	for _, invalid := range []OrderRefundNotice{{IdempotencyKey: "k"}, {AccountID: "cid"}} {
		// err 是忽略无效通知时的返回值。
		if err := notifier.NotifyOrderRefund(context.Background(), invalid); err != nil {
			t.Fatal(err)
		}
	}
}
