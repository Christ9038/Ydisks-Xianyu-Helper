package db

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
)

// TestMultiDB_OrderRefundFacts 在 SQLite、MySQL、Postgres 上验证迁移 00091 的退款字段：读写往返、后续同步不清除，
// 以及已退款订单手动改为已取消后平台快照不再改回已完成，而没有退款的订单保持可恢复。
func TestMultiDB_OrderRefundFacts(t *testing.T) {
	// tg 是当前验证的数据库目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx、s 是本目标共用的上下文与存储。
			ctx, s := context.Background(), tg.store
			// prefix 区分共享数据库内多次运行的测试数据。
			prefix := fmt.Sprintf("%s_refund_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			if ok, err := s.Users.Create(ctx, prefix, prefix+"@e.com", "pw"); err != nil || !ok { // ok、err 是用户创建结果。
				t.Fatalf("create user: ok=%v err=%v", ok, err)
			}
			// user 是账号归属用户。
			user, _ := s.Users.GetByUsername(ctx, prefix)
			if err := s.Cookies.Save(ctx, prefix, "unb=1", user.ID); err != nil { // err 是账号保存错误。
				t.Fatal(err)
			}
			// write 写入平台快照，refund 与 cents 是退款标记和已退金额（分）。
			write := func(orderID, status string, refund bool, cents int64) {
				t.Helper()
				if err := s.Orders.Upsert(ctx, orderID, OrderUpsertOpts{CookieID: prefix, OrderStatus: status, Amount: "100", PlatformSnapshot: true, HasRefund: refund, RefundedCents: cents}); err != nil { // err 是订单写入错误。
					t.Fatal(err)
				}
			}
			// cancel 模拟用户在页面把订单改为已取消。
			cancel := func(orderID string) {
				t.Helper()
				// status 是人工选择的状态。
				status := "cancelled"
				if err := s.Orders.Patch(ctx, orderID, OrderPatch{OrderStatus: &status}); err != nil { // err 是人工修改错误。
					t.Fatal(err)
				}
			}
			// expect 核对订单当前的状态与退款事实。
			expect := func(orderID, status string, refund bool, cents int64) {
				t.Helper()
				// order、err 是订单读取结果。
				order, err := s.Orders.Get(ctx, orderID)
				if err != nil || order.OrderStatus != status || order.HasRefund != refund || order.RefundedCents != cents {
					t.Fatalf("%s: order=%+v err=%v", orderID, order, err)
				}
			}

			// marked 是平台标注过退款的订单。
			marked := prefix + "-marked"
			write(marked, "completed", true, 3550)
			write(marked, "completed", true, 0)
			write(marked, "completed", false, 0)
			expect(marked, "completed", true, 3550)
			cancel(marked)
			write(marked, "completed", false, 0)
			expect(marked, "cancelled", true, 3550)
			// 平台残留的退款中标记不得改写人工取消，也不得清除人工标记使后续同步恢复为已完成。
			write(marked, "refunding", false, 0)
			write(marked, "completed", false, 0)
			expect(marked, "cancelled", true, 3550)

			// late 在取消之后才首次读到退款标记，同一次写入也必须保留已取消。
			late := prefix + "-late"
			write(late, "completed", false, 0)
			cancel(late)
			write(late, "4", true, 1000)
			expect(late, "cancelled", true, 1000)

			// plain 从未退款，误取消仍可由同步恢复。
			plain := prefix + "-plain"
			write(plain, "completed", false, 0)
			cancel(plain)
			write(plain, "completed", false, 0)
			expect(plain, "completed", false, 0)

			// synced 由列表同步写成已取消，之后读到有退款时必须恢复为已完成；重复保存已取消不算人工修改。
			synced := prefix + "-synced"
			write(synced, "completed", false, 0)
			write(synced, "cancelled", false, 0)
			cancel(synced)
			write(synced, "completed", true, 3550)
			expect(synced, "completed", true, 3550)
			// 恢复后再由用户取消才保留；用户改回已完成后标记失效，同步写入的取消仍可恢复。
			cancel(synced)
			write(synced, "completed", true, 0)
			expect(synced, "cancelled", true, 3550)
			// completed 是用户改回的状态。
			completed := "completed"
			if err := s.Orders.Patch(ctx, synced, OrderPatch{OrderStatus: &completed}); err != nil { // err 是人工修改错误。
				t.Fatal(err)
			}
			write(synced, "cancelled", false, 0)
			write(synced, "completed", false, 0)
			expect(synced, "completed", true, 3550)

			// 详情返回扣减后的实付金额时保留原金额；读不出唯一已退金额时清除旧金额。
			if err := s.Orders.Upsert(ctx, synced, OrderUpsertOpts{CookieID: prefix, OrderStatus: "completed", Amount: "64.50", PlatformSnapshot: true, HasRefund: true, RefundAmountRead: true}); err != nil { // err 是详情写入错误。
				t.Fatal(err)
			}
			expect(synced, "completed", true, 0)
			if order, err := s.Orders.Get(ctx, synced); err != nil || order.Amount != "100" { // order、err 是金额核对结果。
				t.Fatalf("应保留原实付金额: order=%+v err=%v", order, err)
			}
			// manual 是人工修改的金额，不受保留规则限制。
			manual := "80"
			if err := s.Orders.Patch(ctx, synced, OrderPatch{Amount: &manual}); err != nil { // err 是人工修改错误。
				t.Fatal(err)
			}
			if order, err := s.Orders.Get(ctx, synced); err != nil || order.Amount != "80" { // order、err 是金额核对结果。
				t.Fatalf("人工金额未生效: order=%+v err=%v", order, err)
			}
			if _, err := s.Orders.SoftDelete(ctx, synced); err != nil { // err 是移出后续列表断言的错误。
				t.Fatal(err)
			}

			// rows、total、listErr 是用户订单列表。
			rows, total, listErr := s.Orders.ListForUser(ctx, OrderListFilter{UserID: user.ID})
			// page、pageErr 与 cursor、cursorErr 是两种账号扫描结果。
			page, pageErr := s.Orders.ByCookiePage(ctx, prefix, 10, 0)
			// cursor、cursorErr 是游标扫描结果。
			cursor, cursorErr := s.Orders.ByCookieCursor(ctx, prefix, 10, "", "")
			// found、findErr 是批量查询结果。
			found, findErr := s.Orders.FindByIDs(ctx, []string{marked})
			if listErr != nil || pageErr != nil || cursorErr != nil || findErr != nil || total != 3 {
				t.Fatalf("total=%d list=%v page=%v cursor=%v find=%v", total, listErr, pageErr, cursorErr, findErr)
			}
			if !found[marked].CancelledByUser || !found[marked].HasRefund || found[marked].RefundedCents != 3550 {
				t.Fatalf("批量查询缺少退款事实: %+v", found[marked])
			}
			// scanned 依次是三种列表读取的结果，每种都必须带出退款事实。
			for _, scanned := range [][]OrderRow{rows, page, cursor} {
				// refunded 是带退款标记的已退金额合计（分）。
				refunded := int64(0)
				// row 是当前订单行。
				for _, row := range scanned {
					if row.HasRefund {
						refunded += row.RefundedCents
					}
				}
				if len(scanned) != 3 || refunded != 4550 {
					t.Fatalf("列表退款事实异常: rows=%d refunded=%d", len(scanned), refunded)
				}
			}
		})
	}
}

// TestOrderRefundCompletedChange 验证只有首次得知已完成订单有退款才算新的退款事件。
func TestOrderRefundCompletedChange(t *testing.T) {
	// tc 是迁移前后状态、是否首次带来退款标记与期望结果。
	for _, tc := range []struct {
		// oldStatus、newStatus 是迁移前后的状态。
		oldStatus, newStatus string
		// recorded、want 分别是首次带来标记与期望判定。
		recorded, want bool
	}{
		{"completed", "completed", true, true},
		{"shipped", "4", true, true},
		{"completed", "completed", false, false},
		{"refunding", "completed", true, false},
		{"cancelled", "completed", true, false},
		{"unknown", "completed", true, false},
		{"", "completed", true, false},
		{"completed", "refunding", true, false},
	} {
		if got := /* got 是实际判定。 */ orderRefundCompleted(OrderStatusChange{OldStatus: tc.oldStatus, NewStatus: tc.newStatus, RefundRecorded: tc.recorded}); got != tc.want {
			t.Errorf("%+v got=%v", tc, got)
		}
	}
}
