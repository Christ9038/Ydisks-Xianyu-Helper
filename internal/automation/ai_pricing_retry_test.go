package automation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

// aiRetryState 返回报价状态、延期任务数量与延期任务快照。
func aiRetryState(t *testing.T, f aiPricingGapFixture) (string, int, Task) {
	t.Helper()
	// status 是报价状态，raw 是最近的延期任务快照。
	var status, raw string
	// count 是延期任务数量。
	var count int
	// scanErr 是读取夹具结果的错误。
	if scanErr := f.store.DB.QueryRowContext(context.Background(), `SELECT q.status,(SELECT COUNT(*) FROM automation_pending_tasks),COALESCE((SELECT MAX(task_json) FROM automation_pending_tasks),'{}') FROM ai_bargain_quotes q WHERE order_id='order-gap'`).Scan(&status, &count, &raw); scanErr != nil {
		t.Fatal(scanErr)
	}
	// task 是解码后的重试任务。
	var task Task
	// decodeErr 是快照解析错误。
	if decodeErr := json.Unmarshal([]byte(raw), &task); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	return status, count, task
}

// TestAIPricingRetriesTransientQuantityFailureOnce 验证数量查询暂时失败时只延期重试一次，并覆盖重试后的各种收口。
func TestAIPricingRetriesTransientQuantityFailureOnce(t *testing.T) {
	// tc 是重试时的条件与期望结果。
	for _, tc := range []struct {
		name       string
		setup      string
		detail     *OrderDetail
		err        error
		wantStatus string
		wantCents  int64
		wantCalls  int
	}{
		{name: "重试取到数量后改价", detail: &OrderDetail{Quantity: "2"}, wantStatus: "adjusted", wantCents: 1980, wantCalls: 2},
		{name: "再次失败转人工", err: errors.New("network timeout"), wantStatus: "needs_review", wantCalls: 2},
		{name: "期间关闭自动改价", setup: `UPDATE ai_reply_settings SET auto_adjust_price_enabled=0`, wantStatus: "failed", wantCalls: 1},
		{name: "期间已付款", setup: `UPDATE orders SET order_status='pending_ship' WHERE order_id='order-gap'`, wantStatus: "failed", wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// ctx 是当前场景上下文。
			ctx := context.Background()
			// fake 是平台改价替身。
			fake := &fakeMTop{adjustOk: true, adjustRet: []string{"SUCCESS::ok"}}
			// f 是带待领取报价的夹具。
			f := newAIPricingGapFixture(t, fake)
			// fetcher 首次返回暂时性网络错误。
			fetcher := &countingFetcher{err: errors.New("network timeout")}
			f.center = NewWithDependencies(f.store, nil, nil, CenterDependencies{MTop: fake, OrderDetailFetcher: fetcher})
			// task 是没有购买数量的拍下事件。
			task := f.task
			task.Quantity = ""
			// deferred、firstErr 是首次处理结果，应报告事件已延期。
			deferred, firstErr := f.center.handleTask(ctx, task)
			if !deferred || firstErr != nil {
				t.Fatalf("deferred=%v err=%v", deferred, firstErr)
			}
			// status、count、retry 是首次失败后的状态与重试任务。
			status, count, retry := aiRetryState(t, f)
			if status != "awaiting_quantity" || count != 1 || !isAIQuantityRetry(retry) || retry.CookieStr != "" {
				t.Fatalf("status=%s count=%d retry=%+v", status, count, retry)
			}
			// duplicateErr 是等待期间重复事件的结果，不得再次查询平台。
			if _, duplicateErr := f.center.handleTask(ctx, task); duplicateErr != nil || fetcher.calls != 1 {
				t.Fatalf("重复事件 err=%v calls=%d", duplicateErr, fetcher.calls)
			}
			if tc.setup != "" {
				execGapSQL(t, f.store, tc.setup)
			}
			fetcher.detail, fetcher.err = tc.detail, tc.err
			// again、retryErr 是重试结果，不得再次延期。
			again, retryErr := f.center.handleTask(ctx, retry)
			if again || (tc.wantStatus == "needs_review") != (retryErr != nil) {
				t.Fatalf("again=%v err=%v", again, retryErr)
			}
			if status, _, _ = aiRetryState(t, f); status != tc.wantStatus || fake.adjustCentsIn != tc.wantCents || fetcher.calls != tc.wantCalls {
				t.Fatalf("status=%s cents=%d calls=%d", status, fake.adjustCentsIn, fetcher.calls)
			}
			// order、orderErr 是重试后的订单；重放不得把已付款状态覆盖为旧值。
			if order, orderErr := f.store.Orders.Get(ctx, task.OrderID); tc.name == "期间已付款" && (orderErr != nil || order.OrderStatus != "pending_ship") {
				t.Fatalf("订单状态被旧快照覆盖: %+v err=%v", order, orderErr)
			}
			// replayErr 是重复重放的结果，已收口的报价不得再次改价或查询。
			if _, replayErr := f.center.handleTask(ctx, retry); replayErr != nil || fetcher.calls != tc.wantCalls {
				t.Fatalf("重复重放 err=%v calls=%d", replayErr, fetcher.calls)
			}
		})
	}
}

// TestAIPricingRetryPersistenceFailures 验证延期写入失败时转人工，恢复读取失败时返回错误且不改价。
func TestAIPricingRetryPersistenceFailures(t *testing.T) {
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// name、sql 是使状态转换或入队失败的触发器。
	for name, sql := range map[string]string{
		"状态转换失败": `CREATE TRIGGER abort_wait BEFORE UPDATE ON ai_bargain_quotes WHEN NEW.status='awaiting_quantity' BEGIN SELECT RAISE(ABORT,'x'); END`,
		"入队失败":   `CREATE TRIGGER abort_queue BEFORE INSERT ON automation_pending_tasks BEGIN SELECT RAISE(ABORT,'x'); END`,
	} {
		t.Run(name, func(t *testing.T) {
			// fake 是平台改价替身。
			fake := &fakeMTop{adjustOk: true}
			// f 是带待领取报价的夹具。
			f := newAIPricingGapFixture(t, fake)
			f.center = NewWithDependencies(f.store, nil, nil, CenterDependencies{MTop: fake, OrderDetailFetcher: &countingFetcher{err: errors.New("network timeout")}})
			f.task.Quantity = ""
			execGapSQL(t, f.store, sql)
			// deferred、err 是处理结果。
			deferred, err := f.center.handleTask(ctx, f.task)
			// status 是报价终态。
			status, _, _ := aiRetryState(t, f)
			if deferred || !errors.Is(err, errActionNotPerformed) || status != "needs_review" || fake.adjustCalls != 0 {
				t.Fatalf("deferred=%v err=%v status=%s", deferred, err, status)
			}
		})
	}
	// f 是报价表不可用的夹具。
	f := newAIPricingGapFixture(t, &fakeMTop{})
	execGapSQL(t, f.store, `ALTER TABLE ai_bargain_quotes RENAME TO ai_quotes_hidden`)
	// err 是恢复报价的读取错误。
	if err := f.center.retryAIPricing(ctx, f.task, true); err == nil {
		t.Fatal("报价读取失败应返回错误")
	}
}
