package orders

import "testing"

// TestRefundedCents 验证已退金额换算为整数分，缺失或异常金额按未知处理。
func TestRefundedCents(t *testing.T) {
	// detail、want 是平台详情与期望的已退金额（分）。
	for detail, want := range map[RefreshDetail]int64{
		{HasRefund: true, RefundAmount: "1,035.50"}: 103550,
		{HasRefund: true}:                      0,
		{HasRefund: true, RefundAmount: "abc"}: 0,
		{RefundAmount: "35.50"}:                0,
	} {
		if got := /* got 是换算结果。 */ refundedCents(&detail); got != want {
			t.Errorf("detail=%+v got=%d want=%d", detail, got, want)
		}
	}
	if refundedCents(nil) != 0 {
		t.Error("缺少详情时应返回 0")
	}
}

// TestRefreshSoldOrderChangedWithRefund 验证列表首次带来退款标记算作变化，用户保留的已取消状态不算变化。
func TestRefreshSoldOrderChangedWithRefund(t *testing.T) {
	// remote 是平台标注有退款的已完成订单。
	remote := RefreshSoldOrder{OrderStatus: "completed", HasRefund: true}
	if !refreshSoldOrderChanged(&Order{OrderStatus: "completed"}, remote) {
		t.Error("新增退款标记应算作变化")
	}
	if refreshSoldOrderChanged(&Order{OrderStatus: "cancelled", HasRefund: true, CancelledByUser: true}, remote) {
		t.Error("已退款订单的手动取消不应算作变化")
	}
	if refreshSoldOrderChanged(&Order{OrderStatus: "cancelled", HasRefund: true, CancelledByUser: true}, RefreshSoldOrder{OrderStatus: "refunding"}) {
		t.Error("平台残留的退款中标记不应算作变化")
	}
	if !refreshSoldOrderChanged(&Order{OrderStatus: "cancelled", HasRefund: true}, remote) {
		t.Error("同步写入的已取消恢复为已完成应算作变化")
	}
	if refreshSoldOrderChanged(&Order{OrderStatus: "completed", HasRefund: true, Amount: "100"}, RefreshSoldOrder{OrderStatus: "completed", Amount: "64.50"}) {
		t.Error("已退款订单保留原实付金额，平台金额不同不应算作变化")
	}
	if !refreshSoldOrderChanged(&Order{OrderStatus: "completed", HasRefund: true}, RefreshSoldOrder{OrderStatus: "completed", Amount: "64.50"}) {
		t.Error("本地没有金额时应写入平台金额")
	}
	if !refreshSoldOrderChanged(&Order{OrderStatus: "cancelled"}, RefreshSoldOrder{OrderStatus: "completed"}) {
		t.Error("没有退款的已取消订单恢复为已完成应算作变化")
	}
	// options 是跨账号恢复时的写入选项，必须保留退款标记。
	if options := soldRecoveryOptions("acc", remote); !options.HasRefund {
		t.Error("恢复写入应携带退款标记")
	}
}
