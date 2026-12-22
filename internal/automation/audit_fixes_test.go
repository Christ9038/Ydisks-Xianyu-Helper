package automation

import (
	"context"
	"errors"
	"testing"

	"xianyu-go/internal/db"
)

// countingFetcher 记录订单详情查询次数并返回固定结果，用于证明每笔报价最多查询一次。
type countingFetcher struct {
	// calls 是查询次数；测试串行调用，无需加锁。
	calls int
	// detail、err 是固定返回值。
	detail *OrderDetail
	err    error
}

// FetchOrderDetail 返回固定详情并累计次数，不访问网络。
func (f *countingFetcher) FetchOrderDetail(context.Context, string, string, string, string, string) (*OrderDetail, error) {
	f.calls++
	return f.detail, f.err
}

// TestAIPricingRequiresReliableQuantity 验证数量缺失时先补取订单详情，取不到则绝不改价并转人工。
func TestAIPricingRequiresReliableQuantity(t *testing.T) {
	// riskErr 是平台风控错误，必须保留错误链供上层停止请求。
	riskErr := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")
	// tc 是一种数量来源及期望结果；wantCents 为零表示不得改价。
	for _, tc := range []struct {
		name      string
		quantity  string
		fetcher   *countingFetcher
		wantCents int64
		wantCalls int
		wantRisk  bool
	}{
		{"本地已有数量不请求平台", "2", &countingFetcher{}, 1980, 0, false},
		{"详情补齐数量", "", &countingFetcher{detail: &OrderDetail{Quantity: "3"}}, 2970, 1, false},
		{"详情仍缺数量", "", &countingFetcher{detail: &OrderDetail{}}, 0, 1, false},
		{"详情为空", "", &countingFetcher{}, 0, 1, false},
		{"查询遇风控", "", &countingFetcher{err: riskErr}, 0, 1, true},
		{"未配置查询器", "", nil, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// ctx 是当前场景上下文。
			ctx := context.Background()
			// fake 是平台改价替身。
			fake := &fakeMTop{adjustOk: true, adjustRet: []string{"SUCCESS::ok"}}
			// f 是带 9.90 元单件报价的夹具。
			f := newAIPricingGapFixture(t, fake)
			// notifier 记录人工处理通知。
			notifier := &recordingNotifier{}
			// dependencies 按场景决定是否装配详情查询器，避免接口持有空指针。
			dependencies := CenterDependencies{MTop: fake, Notifier: notifier}
			if tc.fetcher != nil {
				dependencies.OrderDetailFetcher = tc.fetcher
			}
			// center 是当前场景的自动化中心。
			center := NewWithDependencies(f.store, nil, nil, dependencies)
			// task 是当前场景的拍下事件。
			task := f.task
			task.Quantity = tc.quantity
			// active、err 是首次处理结果。
			active, err := center.handleAIPricingMode(ctx, task)
			if !active || (tc.wantCents > 0) != (err == nil) {
				t.Fatalf("active=%v err=%v", active, err)
			}
			// status 是报价终态。
			var status string
			// scanErr 是报价状态读取错误。
			if scanErr := f.store.DB.QueryRowContext(ctx, `SELECT status FROM ai_bargain_quotes WHERE order_id='order-gap'`).Scan(&status); scanErr != nil {
				t.Fatal(scanErr)
			}
			if tc.wantCents > 0 {
				if status != "adjusted" || fake.adjustCentsIn != tc.wantCents {
					t.Fatalf("status=%s cents=%d want=%d", status, fake.adjustCentsIn, tc.wantCents)
				}
			} else if status != "needs_review" || !errors.Is(err, errActionNotPerformed) || fake.adjustCalls != 0 || isPlatformBlockErr(err) != tc.wantRisk {
				t.Fatalf("不得改价: status=%s err=%v", status, err)
			}
			// 重复投递同一事件不得再次查询平台。
			_, _ = center.handleAIPricingMode(ctx, task)
			if tc.fetcher != nil && tc.fetcher.calls != tc.wantCalls {
				t.Fatalf("详情查询次数=%d want=%d", tc.fetcher.calls, tc.wantCalls)
			}
		})
	}
}

// TestRenderTemplateDoesNotExpandFieldValues 验证字段值中的占位符原样保留，结果不随遍历顺序变化。
func TestRenderTemplateDoesNotExpandFieldValues(t *testing.T) {
	// round 多次执行以排除偶然顺序。
	for round := 0; round < 50; round++ {
		// got 是渲染结果。
		if got := renderTemplate("{spec_value}|{order_id}|{unknown}", Task{SpecValue: "{order_id}", OrderID: "o1"}); got != "{order_id}|o1|{unknown}" {
			t.Fatalf("渲染结果=%q", got)
		}
	}
}

// TestReleaseReservedCardIgnoresCancellation 验证运行被取消后，确定未发送的卡密仍能放回库存。
func TestReleaseReservedCardIgnoresCancellation(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx、cancel 是稍后取消的运行上下文。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// admin 是卡密组所有者。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// cardID、createErr 是卡密组夹具。
	cardID, createErr := store.Cards.Create(ctx, &db.CardFull{Name: "c", Type: "data", DataContent: "A", UserID: admin.ID, Enabled: true})
	if createErr != nil {
		t.Fatal(createErr)
	}
	// content、recordID、reserveErr 是预留结果。
	content, recordID, reserveErr := store.Cards.ReserveBatchData(ctx, cardID, db.CardSaleMeta{})
	if reserveErr != nil {
		t.Fatal(reserveErr)
	}
	cancel()
	// executor 只装配回补所需的仓储。
	executor := &automationActionExecutor{store: store}
	// releaseErr 是取消后的回补结果。
	if releaseErr := executor.releaseReservedCard(ctx, cardID, recordID, content); releaseErr != nil {
		t.Fatal(releaseErr)
	}
	// card、getErr 是回补后的卡密组。
	card, getErr := store.Cards.Get(context.Background(), cardID)
	if getErr != nil || card.DataContent != "A" {
		t.Fatalf("库存=%+v err=%v", card, getErr)
	}
}

// TestRunDeferredTasksReportsExhaustedTask 验证崩溃遗留的次数用尽任务会转人工并通知一次，损坏快照也不例外。
func TestRunDeferredTasksReportsExhaustedTask(t *testing.T) {
	// store、cleanup 是隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// taskJSON 分别是正常与损坏的任务快照。
	for key, taskJSON := range map[string]string{"ok": `{"OrderID":"o1"}`, "broken": `{`} {
		// deferErr 是任务入队错误。
		if deferErr := store.Automation.DeferTask(ctx, db.DeferredAutomationTask{TaskKey: key, CookieID: "cid", TriggerType: TriggerBuyerReviewed, TaskJSON: taskJSON}); deferErr != nil {
			t.Fatal(deferErr)
		}
	}
	execGapSQL(t, store, `UPDATE automation_pending_tasks SET status='running',attempt_count=5,lease_expires_at=1`)
	// scheduler 是被测调度器。
	scheduler := &Scheduler{center: New(store, nil, nil)}
	// runErr 是扫描错误。
	if runErr := scheduler.runDeferredTasks(ctx); runErr != nil {
		t.Fatal(runErr)
	}
	// dead 是转为死信的任务数。
	var dead int
	// scanErr 是统计错误。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_pending_tasks WHERE status='dead_letter'`).Scan(&dead); scanErr != nil || dead != 2 {
		t.Fatalf("死信数量=%d err=%v", dead, scanErr)
	}
	execGapSQL(t, store, `ALTER TABLE automation_pending_tasks RENAME TO automation_pending_tasks_hidden`)
	// brokenErr 是表不可用时的扫描错误。
	if brokenErr := scheduler.runDeferredTasks(ctx); brokenErr == nil {
		t.Fatal("清扫失败应返回错误")
	}
}
