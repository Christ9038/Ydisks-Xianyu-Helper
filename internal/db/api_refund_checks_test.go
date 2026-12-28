package db

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
)

// TestMultiDB_APIRefundChecks 覆盖退款回调记录的首次领取、重复领取拒绝、失败重领上限、遗留 pending 重领、结论与发送状态写入、
// 按用户读取隔离以及删除账号后的清理。
func TestMultiDB_APIRefundChecks(t *testing.T) {
	// tg 是当前方言的测试数据库目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是本用例共用的上下文；s 是当前方言的仓储集合。
			ctx, s := context.Background(), tg.store
			// uid 是本用例独占的用户名。
			uid := fmt.Sprintf("%s_refund_user_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			// ok、err 表示创建测试用户的结果与错误。
			ok, err := s.Users.Create(ctx, uid, uid+"@e.com", "pw")
			if err != nil || !ok {
				t.Fatalf("create user: ok=%v err=%v", ok, err)
			}
			// user 是账号外键所需的用户。
			user, _ := s.Users.GetByUsername(ctx, uid)
			// cid 是退款记录依附的账号。
			cid := fmt.Sprintf("%s_refund_cookie_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			if err = s.Cookies.Save(ctx, cid, "cv", user.ID); err != nil {
				t.Fatalf("save cookie: %v", err)
			}
			// orderID 是本用例独占的订单号。
			orderID := fmt.Sprintf("%s_refund_order_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			// check 是 (订单, 卡密组) 的领取参数。
			check := APIRefundCheck{OrderID: orderID, CardID: 7, UserID: user.ID, CookieID: cid}

			// claimed 表示本次调用是否拿到回调权。
			claimed, err := s.RefundChecks.Claim(ctx, check, 1000)
			if err != nil || !claimed {
				t.Fatalf("首次领取应成功 claimed=%v err=%v", claimed, err)
			}
			if claimed, err = s.RefundChecks.Claim(ctx, check, 1001); err != nil || claimed {
				t.Fatalf("pending 未过期时不得重复领取 claimed=%v err=%v", claimed, err)
			}
			// finish 用指定领取凭证写入结论，返回是否写到了该次领取上。
			finish := func(base APIRefundCheck, claimedAt int64, status, reason string, now int64) bool {
				base.ClaimedAt, base.Status, base.ErrorReason = claimedAt, status, reason
				// finished、finishErr 是写入结果与错误。
				finished, finishErr := s.RefundChecks.Finish(ctx, base, now)
				if finishErr != nil {
					t.Fatalf("finish: %v", finishErr)
				}
				return finished
			}
			if !finish(check, 1000, RefundCheckFailed, "timeout", 1002) {
				t.Fatal("第一次回调结论应写入")
			}
			if claimed, err = s.RefundChecks.Claim(ctx, check, 1003); err != nil || !claimed {
				t.Fatalf("失败结果应允许同一卡片重领 claimed=%v err=%v", claimed, err)
			}
			// stale 模拟进程中断遗留的 pending：超过遗留阈值后允许第三次领取。
			if claimed, err = s.RefundChecks.Claim(ctx, check, 1003+RefundCheckStaleSeconds); err != nil || !claimed {
				t.Fatalf("遗留 pending 应允许重领 claimed=%v err=%v", claimed, err)
			}
			if finish(check, 1003, RefundCheckRefundable, "", 1400) {
				t.Fatal("被遗留重领取代的旧调用不得写入结论")
			}
			if !finish(check, 1003+RefundCheckStaleSeconds, RefundCheckFailed, "timeout", 2000) {
				t.Fatal("当前领取的结论应写入")
			}
			if claimed, err = s.RefundChecks.Claim(ctx, check, 2001); err != nil || claimed {
				t.Fatalf("达到次数上限后不得再领取 claimed=%v err=%v", claimed, err)
			}

			// second 是另一张卡密组的记录，验证明确结论和发送状态只写一次。
			second := APIRefundCheck{OrderID: orderID, CardID: 8, UserID: user.ID, CookieID: cid}
			if claimed, err = s.RefundChecks.Claim(ctx, second, 3000); err != nil || !claimed {
				t.Fatalf("第二张卡首次领取 claimed=%v err=%v", claimed, err)
			}
			// done 是退款 API 返回的明确结论。
			done := second
			done.ClaimedAt, done.Status, done.Message, done.HTTPStatus = 3000, RefundCheckRefundable, "已核实未使用，可以退款", 200
			if // finished、finishErr 是写结论结果与错误。
			finished, finishErr := s.RefundChecks.Finish(ctx, done, 3001); finishErr != nil || !finished {
				t.Fatalf("finish refundable: finished=%v err=%v", finished, finishErr)
			}
			if err = s.RefundChecks.SetMessageStatus(ctx, done, RefundMessageSent, 3002); err != nil {
				t.Fatalf("set message status: %v", err)
			}
			if err = s.RefundChecks.SetMessageStatus(ctx, done, RefundMessageFailed, 3003); err != nil {
				t.Fatalf("second set message status: %v", err)
			}
			if claimed, err = s.RefundChecks.Claim(ctx, second, 9000); err != nil || claimed {
				t.Fatalf("明确结论后同一卡片不得再领取 claimed=%v err=%v", claimed, err)
			}
			if _, err = s.RefundChecks.Finish(ctx, APIRefundCheck{OrderID: orderID, CardID: 8, Status: "bogus"}, 1); err == nil {
				t.Fatal("非法结论状态应被拒绝")
			}
			if err = s.RefundChecks.SetMessageStatus(ctx, done, "bogus", 1); err == nil {
				t.Fatal("非法发送状态应被拒绝")
			}
			if _, err = s.RefundChecks.Claim(ctx, APIRefundCheck{OrderID: orderID}, 1); err == nil {
				t.Fatal("缺少字段的领取应被拒绝")
			}

			// checks 是按用户读取到的全部记录。
			checks, err := s.RefundChecks.ListByOrders(ctx, user.ID, []string{orderID, "missing"})
			if err != nil || len(checks) != 2 {
				t.Fatalf("list: len=%d err=%v", len(checks), err)
			}
			if checks[0].CardID != 7 || checks[0].Status != RefundCheckFailed || checks[0].Attempts != RefundCheckMaxAttempts || checks[0].ErrorReason != "timeout" {
				t.Fatalf("第一张卡记录不符: %+v", checks[0])
			}
			if checks[1].Status != RefundCheckRefundable || checks[1].Message != "已核实未使用，可以退款" || checks[1].MessageStatus != RefundMessageSent || checks[1].HTTPStatus != 200 || checks[1].ClaimedAt != 3000 {
				t.Fatalf("第二张卡记录不符: %+v", checks[1])
			}
			// foreign 是其他用户读取的结果，必须为空。
			foreign, err := s.RefundChecks.ListByOrders(ctx, user.ID+100000, []string{orderID})
			if err != nil || len(foreign) != 0 {
				t.Fatalf("其他用户不应读到记录 len=%d err=%v", len(foreign), err)
			}
			// empty 是空订单列表的读取结果。
			empty, err := s.RefundChecks.ListByOrders(ctx, user.ID, nil)
			if err != nil || len(empty) != 0 {
				t.Fatalf("空订单列表应返回空 len=%d err=%v", len(empty), err)
			}

			// renewed 是调用方判定为新申请的另一张退款卡片，应立即取代已有结论。
			renewed := second
			renewed.EventKey = "msg-1"
			// renewAt 是买家再次发起退款的时间。
			renewAt := int64(3010)
			if claimed, err = s.RefundChecks.Claim(ctx, renewed, renewAt-1); err != nil || !claimed {
				t.Fatalf("新的退款卡片应重新领取 claimed=%v err=%v", claimed, err)
			}
			// interrupted 是中断遗留的 pending 对应的领取，被更新的卡片取代后不得写回结论。
			interrupted := renewed
			renewed.EventKey = "msg-2"
			if claimed, err = s.RefundChecks.Claim(ctx, renewed, renewAt); err != nil || !claimed {
				t.Fatalf("遗留的 pending 应可被新卡片取代 claimed=%v err=%v", claimed, err)
			}
			if finish(interrupted, renewAt-1, RefundCheckRefundable, "", renewAt+1) {
				t.Fatal("被取代的调用不得写入结论")
			}
			if claimed, err = s.RefundChecks.Claim(ctx, renewed, renewAt+1); err != nil || claimed {
				t.Fatalf("同一卡片重复推送不得再次领取 claimed=%v err=%v", claimed, err)
			}
			// second 没有消息 ID，无法证明是新申请，不得取代现有记录。
			if claimed, err = s.RefundChecks.Claim(ctx, second, renewAt+2); err != nil || claimed {
				t.Fatalf("没有消息 ID 的卡片不得取代现有记录 claimed=%v err=%v", claimed, err)
			}
			// late 是上一轮领取迟到的发送状态，不得落到新的领取上。
			if err = s.RefundChecks.SetMessageStatus(ctx, done, RefundMessageFailed, renewAt+3); err != nil {
				t.Fatalf("late set message status: %v", err)
			}
			// exhausted 是第一张卡在次数用尽后收到的新退款卡片，应重新获得回调次数。
			exhausted := check
			exhausted.EventKey = "msg-2"
			if claimed, err = s.RefundChecks.Claim(ctx, exhausted, renewAt); err != nil || !claimed {
				t.Fatalf("次数用尽后新的退款卡片应可领取 claimed=%v err=%v", claimed, err)
			}
			// renewedChecks 是重新领取后的记录。
			renewedChecks, err := s.RefundChecks.ListByOrders(ctx, user.ID, []string{orderID})
			if err != nil || len(renewedChecks) != 2 {
				t.Fatalf("list renewed: len=%d err=%v", len(renewedChecks), err)
			}
			// renewedCheck 是当前核对的重新领取记录。
			for _, renewedCheck := range renewedChecks {
				if renewedCheck.Status != RefundCheckPending || renewedCheck.Attempts != 1 || renewedCheck.EventKey != "msg-2" ||
					renewedCheck.MessageStatus != "" || renewedCheck.Message != "" || renewedCheck.ClaimedAt != renewAt {
					t.Fatalf("重新领取后应重置为新的 pending 记录: %+v", renewedCheck)
				}
			}

			if err = s.Cookies.Delete(ctx, cid); err != nil {
				t.Fatalf("delete cookie: %v", err)
			}
			// afterDelete 是删除账号后读取到的记录。
			afterDelete, err := s.RefundChecks.ListByOrders(ctx, user.ID, []string{orderID})
			if err != nil || len(afterDelete) != 0 {
				t.Fatalf("删除账号后记录应被清理 len=%d err=%v", len(afterDelete), err)
			}
		})
	}
}

// TestMultiDB_OrdersListByCookieBuyer 覆盖聊天页按账号与买家读取订单：只返回同账号同买家、按创建时间倒序、跳过已删除并遵守上限。
func TestMultiDB_OrdersListByCookieBuyer(t *testing.T) {
	// tg 是当前方言的测试数据库目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是本用例共用的上下文；s 是当前方言的仓储集合。
			ctx, s := context.Background(), tg.store
			// uid 是本用例独占的用户名。
			uid := fmt.Sprintf("%s_conv_user_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			// ok、err 表示创建测试用户的结果与错误。
			ok, err := s.Users.Create(ctx, uid, uid+"@e.com", "pw")
			if err != nil || !ok {
				t.Fatalf("create user: ok=%v err=%v", ok, err)
			}
			// user 是账号外键所需的用户。
			user, _ := s.Users.GetByUsername(ctx, uid)
			// cid、other 分别是被测账号和另一账号。
			cid := fmt.Sprintf("%s_conv_cookie_%d", tg.name, atomic.AddUint64(&multidbCounter, 1))
			// other 是同用户的另一账号，其订单不得混入。
			other := cid + "_other"
			// id 是当前需要创建的账号。
			for _, id := range []string{cid, other} {
				if err = s.Cookies.Save(ctx, id, "cv", user.ID); err != nil {
					t.Fatalf("save cookie: %v", err)
				}
			}
			// prefix 是本用例独占的订单号前缀。
			prefix := fmt.Sprintf("%s_conv_%d_", tg.name, atomic.AddUint64(&multidbCounter, 1))
			// rows 描述待写入的订单：订单号后缀、账号、买家与创建时间。
			rows := []struct {
				// suffix 是订单号后缀。
				suffix string
				// cookie 是订单账号。
				cookie string
				// buyer 是订单买家。
				buyer string
				// created 是平台创建时间。
				created string
			}{
				{"a", cid, "buyer1@goofish", "2026-12-01 10:00:00"},
				{"b", cid, "buyer1", "2026-12-03 10:00:00"},
				{"c", cid, "buyer2", "2026-12-04 10:00:00"},
				{"d", other, "buyer1", "2026-12-05 10:00:00"},
				{"e", cid, "buyer1", "2026-12-02 10:00:00"},
			}
			// row 是当前待写入的订单描述。
			for _, row := range rows {
				if err = s.Orders.Upsert(ctx, prefix+row.suffix, OrderUpsertOpts{CookieID: row.cookie, BuyerID: row.buyer, ItemID: "item", Amount: "4.40", Quantity: "5", CreatedAt: row.created}); err != nil {
					t.Fatalf("upsert %s: %v", row.suffix, err)
				}
			}
			if _, err = s.Orders.SoftDelete(ctx, prefix+"e"); err != nil {
				t.Fatalf("soft delete: %v", err)
			}
			// orders 是同账号同买家的读取结果。
			orders, err := s.Orders.ListByCookieBuyer(ctx, cid, "buyer1", 0)
			if err != nil {
				t.Fatalf("list: %v", err)
			}
			if len(orders) != 2 || orders[0].OrderID != prefix+"b" || orders[1].OrderID != prefix+"a" {
				t.Fatalf("应只返回同账号同买家未删除订单并倒序: %+v", orders)
			}
			// suffixed 是用带 @goofish 后缀的买家 ID 读取的结果，应与裸 ID 一致。
			suffixed, err := s.Orders.ListByCookieBuyer(ctx, cid, "buyer1@goofish", 0)
			if err != nil || len(suffixed) != 2 {
				t.Fatalf("带后缀的买家 ID 应匹配两种历史写法: %+v err=%v", suffixed, err)
			}
			if orders[0].Amount == "" || orders[0].Quantity != "5" {
				t.Fatalf("完整字段应随订单返回: %+v", orders[0])
			}
			// limited 验证调用方上限生效。
			limited, err := s.Orders.ListByCookieBuyer(ctx, cid, "buyer1", 1)
			if err != nil || len(limited) != 1 || limited[0].OrderID != prefix+"b" {
				t.Fatalf("上限应生效: %+v err=%v", limited, err)
			}
			// blank 验证空买家不会退化为全表扫描。
			blank, err := s.Orders.ListByCookieBuyer(ctx, cid, " ", 5)
			if err != nil || len(blank) != 0 {
				t.Fatalf("空买家应返回空: %+v err=%v", blank, err)
			}
		})
	}
}
