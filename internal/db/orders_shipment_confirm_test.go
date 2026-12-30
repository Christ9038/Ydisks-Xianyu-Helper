package db

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
)

// TestOrderAwaitingShipment 验证待发货判定：待发货取值、付款事件未写状态列的订单为真，其余状态为假。
func TestOrderAwaitingShipment(t *testing.T) {
	// cases 是订单事实与期望判定。
	cases := []struct {
		// order 是待判定订单；want 是期望结果。
		order *Order
		want  bool
	}{
		{nil, false},
		{&Order{OrderStatus: "pending_ship"}, true},
		{&Order{OrderStatus: "2"}, true},
		{&Order{OrderStatus: "", PaidAt: "2026-01-01"}, true},
		{&Order{OrderStatus: "processing", PaidAt: "2026-01-01"}, true},
		{&Order{OrderStatus: "processing"}, false},
		{&Order{OrderStatus: "pending_ship", SystemShipped: true}, false},
		{&Order{OrderStatus: "pending_ship", ShippedAt: "2026-01-02"}, false},
		{&Order{OrderStatus: "", PaidAt: "2026-01-01", CompletedAt: "2026-01-03"}, false},
		{&Order{OrderStatus: "refunding", PaidAt: "2026-01-01"}, false},
		{&Order{OrderStatus: "cancelled", PaidAt: "2026-01-01"}, false},
		{&Order{OrderStatus: "partial_success", PaidAt: "2026-01-01"}, false},
	}
	// index、tc 是用例序号与内容。
	for index, tc := range cases {
		// got 是实际判定。
		if got := OrderAwaitingShipment(tc.order); got != tc.want {
			t.Errorf("用例 %d: got=%v want=%v order=%+v", index, got, tc.want, tc.order)
		}
	}
}

// TestMultiDB_ShipmentConfirmQueries 在各方言验证待发货订单查询的身份隔离、砍价阶段读取，以及同键任务只在未完成时去重。
func TestMultiDB_ShipmentConfirmQueries(t *testing.T) {
	// target 是当前数据库方言。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独占的副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前方言共用的上下文。
			ctx := context.Background()
			// account、other 是被查询账号与用于隔离验证的账号。
			account, _ := newOrderContextAccount(t, target, "ship_a")
			// other 是另一个账号。
			other, _ := newOrderContextAccount(t, target, "ship_b")
			// prefix 保证外部数据库重复执行时订单号唯一。
			prefix := fmt.Sprintf("%s_ship_%d_", target.name, atomic.AddUint64(&multidbCounter, 1))
			// seed 写入一笔订单。
			seed := func(id string, options OrderUpsertOpts) {
				t.Helper()
				// upsertErr 是订单写入错误。
				if upsertErr := target.store.Orders.Upsert(ctx, prefix+id, options); upsertErr != nil {
					t.Fatalf("upsert %s: %v", id, upsertErr)
				}
			}
			seed("paid", OrderUpsertOpts{CookieID: account, ItemID: "i", BuyerID: "b@goofish", ChatID: "c", OrderStatus: "pending_ship", CreatedAt: "2026-01-02 00:00:00"})
			seed("event", OrderUpsertOpts{CookieID: account, ItemID: "i", ChatID: "c", CreatedAt: "2026-01-01 00:00:00"})
			seed("unpaid", OrderUpsertOpts{CookieID: account, ItemID: "i", BuyerID: "b", OrderStatus: "processing"})
			seed("shipped", OrderUpsertOpts{CookieID: account, ItemID: "i", BuyerID: "b", OrderStatus: "shipped"})
			seed("item", OrderUpsertOpts{CookieID: account, ItemID: "other", BuyerID: "b", OrderStatus: "pending_ship"})
			seed("buyer", OrderUpsertOpts{CookieID: account, ItemID: "i", BuyerID: "x", ChatID: "c", OrderStatus: "pending_ship"})
			seed("account", OrderUpsertOpts{CookieID: other, ItemID: "i", BuyerID: "b", OrderStatus: "pending_ship"})
			// paidErr 是付款时间写入错误；该订单只有付款事件、没有状态。
			if paidErr := target.store.Automation.MarkOrderEventTime(ctx, prefix+"event", "paid_at"); paidErr != nil {
				t.Fatal(paidErr)
			}
			// found、findErr 是查询结果。
			found, findErr := target.store.Orders.AwaitingShipmentForBuyer(ctx, account, "c@goofish", "b", "i")
			if findErr != nil || fmt.Sprint(found) != fmt.Sprint([]string{prefix + "paid", prefix + "event"}) {
				t.Fatalf("found=%v err=%v", found, findErr)
			}
			// empty 是缺少商品标识时的结果，必须为空。
			if empty, emptyErr := target.store.Orders.AwaitingShipmentForBuyer(ctx, account, "c", "b", ""); emptyErr != nil || empty != nil {
				t.Fatalf("empty=%v err=%v", empty, emptyErr)
			}

			// stage 是没有记录时的砍价阶段。
			if stage, stageErr := target.store.Automation.BargainStage(ctx, prefix+"paid", account); stageErr != nil || stage != "" {
				t.Fatalf("stage=%q err=%v", stage, stageErr)
			}
			// readyErr 是砍价最终阶段写入错误。
			if readyErr := target.store.Automation.MarkBargainReady(ctx, prefix+"paid", account); readyErr != nil {
				t.Fatal(readyErr)
			}
			// stage 是写入后的砍价阶段。
			if stage, stageErr := target.store.Automation.BargainStage(ctx, prefix+"paid", account); stageErr != nil || stage != "ready" {
				t.Fatalf("stage=%q err=%v", stage, stageErr)
			}

			// task 是待登记任务。
			task := DeferredAutomationTask{TaskKey: account + ":agent_delivered:" + prefix + "paid", CookieID: account, TriggerType: "agent_delivered", TaskJSON: `{"OrderID":"` + prefix + `paid"}`}
			// step 依次验证：首次写入、等待中去重、转人工后允许重新登记。
			for _, step := range []struct {
				// status 是登记前强制设置的状态，空串表示不修改；want 是期望是否写入。
				status string
				want   bool
			}{{"", true}, {"", false}, {"running", false}, {"dead_letter", true}} {
				if step.status != "" {
					// updateErr 是状态改写错误。
					if _, updateErr := target.store.DB.ExecContext(ctx, `UPDATE automation_pending_tasks SET status=? WHERE task_key=?`, step.status, task.TaskKey); updateErr != nil {
						t.Fatal(updateErr)
					}
				}
				// queued、deferErr 是登记结果。
				if queued, deferErr := target.store.Automation.DeferTaskOnce(ctx, task, prefix+"paid"); deferErr != nil || queued != step.want {
					t.Fatalf("status=%q queued=%v err=%v", step.status, queued, deferErr)
				}
			}
			// foreignErr 验证其他账号不能登记该订单的任务。
			if _, foreignErr := target.store.Automation.DeferTaskOnce(ctx, DeferredAutomationTask{TaskKey: other + ":x", CookieID: other, TaskJSON: "{}"}, prefix+"paid"); !errors.Is(foreignErr, ErrForbidden) {
				t.Fatalf("跨账号登记: %v", foreignErr)
			}
		})
	}
}
