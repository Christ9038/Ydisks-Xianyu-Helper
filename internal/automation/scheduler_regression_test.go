package automation

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestNonNegativeIntFieldTypes 覆盖求评价等待小时字段的全部取值类型：缺失、整数、int、数字字符串、负数、小数与非法类型。
func TestNonNegativeIntFieldTypes(t *testing.T) {
	// cases 列出字段原始值及期望的解析结果。
	cases := []struct {
		// name 是用例名称。
		name string
		// m 是规则配置映射。
		m map[string]any
		// want、ok 是期望的小时数及是否为合法非负整数。
		want int
		ok   bool
	}{
		{"缺失", map[string]any{}, 0, false},
		{"JSON 整数 0", map[string]any{"h": float64(0)}, 0, true},
		{"JSON 整数", map[string]any{"h": float64(6)}, 6, true},
		{"JSON 负数", map[string]any{"h": float64(-1)}, 0, false},
		{"JSON 小数不截断", map[string]any{"h": 0.5}, 0, false},
		{"Go int", map[string]any{"h": 3}, 3, true},
		{"Go 负 int", map[string]any{"h": -3}, 0, false},
		{"数字字符串", map[string]any{"h": " 12 "}, 12, true},
		{"负数字符串", map[string]any{"h": "-2"}, 0, false},
		{"非数字字符串", map[string]any{"h": "abc"}, 0, false},
		{"布尔值", map[string]any{"h": true}, 0, false},
	}
	// tc 是当前用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// got、ok 是实际解析结果。
			got, ok := nonNegativeIntField(tc.m, "h")
			if got != tc.want || ok != tc.ok {
				t.Fatalf("got=(%d,%v) want=(%d,%v)", got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestExecuteRuleOutcomeReportsExecutionForPaidDelivery 验证付款发货规则的执行报告：
// 已取消订单被跳过（不执行、不发卡）、正常订单执行并发卡、同一事件重复投递被跳过、发送失败仍算已执行。
func TestExecuteRuleOutcomeReportsExecutionForPaidDelivery(t *testing.T) {
	// ctx 是本测试使用的非取消上下文。
	ctx := context.Background()
	// run 对指定订单匹配付款规则并执行，返回执行报告。
	run := func(fixture paidGateFixture, orderID string) (bool, error) {
		// task 是迟到到达的卖家付款事件。
		task := paidTask(orderID)
		// rules、matchErr 是匹配到的付款规则及错误。
		rules, matchErr := fixture.center.rules.match(ctx, task)
		if matchErr != nil || len(rules) != 1 {
			t.Fatalf("规则匹配 rules=%d err=%v", len(rules), matchErr)
		}
		return fixture.center.executeRuleOutcome(ctx, task, rules[0])
	}

	t.Run("已取消订单被跳过", func(t *testing.T) {
		// fixture、cleanup 分别是带账号、规则与假发送器的发货夹具及其释放函数。
		fixture, cleanup := newPaidGateFixture(t)
		defer cleanup()
		fixture.seedOrder(t, "out-cancelled", "cancelled", false)
		// executed、err 是执行报告。
		executed, err := run(fixture, "out-cancelled")
		if err != nil || executed {
			t.Fatalf("已取消订单 executed=%v err=%v，应被跳过", executed, err)
		}
		if len(fixture.sender.texts) != 0 || fixture.runCount(t, "out-cancelled") != 0 {
			t.Fatalf("已取消订单不得发卡或建运行: texts=%v", fixture.sender.texts)
		}
	})

	t.Run("正常发货后重复事件被跳过", func(t *testing.T) {
		// fixture、cleanup 分别是带账号、规则与假发送器的发货夹具及其释放函数。
		fixture, cleanup := newPaidGateFixture(t)
		defer cleanup()
		fixture.seedOrder(t, "out-ok", "unknown", false)
		// executed、err 是首次执行报告。
		executed, err := run(fixture, "out-ok")
		if err != nil || !executed {
			t.Fatalf("首次执行 executed=%v err=%v", executed, err)
		}
		// sentAfterFirst 是首次执行后已发出的消息数，必须非零（已发卡）。
		sentAfterFirst := len(fixture.sender.texts)
		if sentAfterFirst == 0 || fixture.runCount(t, "out-ok") != 1 {
			t.Fatalf("应已发卡并建立 1 条运行: texts=%v", fixture.sender.texts)
		}
		// executed2、err2 是同一事件重复投递的报告。
		executed2, err2 := run(fixture, "out-ok")
		if err2 != nil || executed2 {
			t.Fatalf("重复事件 executed=%v err=%v，应被跳过", executed2, err2)
		}
		if len(fixture.sender.texts) != sentAfterFirst || fixture.runCount(t, "out-ok") != 1 {
			t.Fatalf("重复事件不得再次发卡: texts=%v", fixture.sender.texts)
		}
	})

	t.Run("发送失败仍算已执行且不发出内容", func(t *testing.T) {
		// fixture、cleanup 分别是带账号、规则与假发送器的发货夹具及其释放函数。
		fixture, cleanup := newPaidGateFixture(t)
		defer cleanup()
		fixture.seedOrder(t, "out-fail", "unknown", false)
		fixture.sender.err = fmt.Errorf("模拟发送失败")
		// executed、err 是失败路径的执行报告。
		executed, err := run(fixture, "out-fail")
		if !executed || err == nil {
			t.Fatalf("发送失败 executed=%v err=%v，应为已执行且返回错误", executed, err)
		}
		if len(fixture.sender.texts) != 0 {
			t.Fatalf("发送失败不应记录已发出内容: %v", fixture.sender.texts)
		}
	})
}

// TestAccountTaskLoopRollsOverBatchesOnTicker 验证账号任务循环按定时器滚动：候选订单多于单轮上限时，
// 首轮处理上限内的订单，后续定时刻度继续处理剩余订单，取消后循环退出。
func TestAccountTaskLoopRollsOverBatchesOnTicker(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是夹具写入使用的非取消上下文。
	ctx := context.Background()
	// client 是不访问平台的账号任务替身。
	client := &fakeAccountTaskClient{}
	// center 注入账号任务平台替身。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, slog.New(slog.DiscardHandler), CenterDependencies{AccountTaskClient: client})
	if // err 是写入账号任务设置的错误。
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true, RateContent: "交易愉快", PolishTime: "03:00"}); err != nil {
		t.Fatal(err)
	}
	// total 是超过单轮上限、需要两个刻度才能处理完的订单数。
	const total = autoRateBatchLimit + 5
	// orderIDs 是本地已确认收货候选订单。
	orderIDs := make([]string, 0, total)
	for /* i 是订单序号 */ i := range total {
		orderIDs = append(orderIDs, fmt.Sprintf("tick-%03d", i))
	}
	seedLocalCompletedOrders(t, store, ctx, orderIDs...)
	// scheduler 的账号任务周期缩短以便测试观察定时滚动。
	scheduler := NewScheduler(center)
	scheduler.interval = 20 * time.Millisecond
	// loopCtx、cancel 控制循环生命周期；finished 在循环退出后关闭。
	loopCtx, cancel := context.WithCancel(context.Background())
	// finished 在账号任务循环退出后关闭，用于确认取消后循环能收束。
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		scheduler.runAccountTaskLoop(loopCtx)
	}()
	// deadline 是全部订单被评价的最长等待。
	deadline := time.Now().Add(5 * time.Second)
	for {
		// done 是已成功评价的运行数。
		var done int
		if // err 是读取运行数的数据库错误。
		err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM account_task_runs WHERE task_type=? AND status='success'`, TaskAutoRate).Scan(&done); err != nil {
			t.Fatal(err)
		}
		if done == total {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("定时刻度未能滚动处理完剩余订单，已完成 %d/%d", done, total)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("取消后账号任务循环没有退出")
	}
}
