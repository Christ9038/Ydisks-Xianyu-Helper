package automation

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// blockingOrderClient 让评价和求花在首单上等待上下文取消，用于验证后台执行与中断收口。
type blockingOrderClient struct {
	// fakeAccountTaskClient 提供其余平台响应并统计调用次数。
	*fakeAccountTaskClient
	// started 在收到请求时发送一次信号，容量为 1。
	started chan struct{}
	// notSent 表示取消发生在节流排队阶段，请求没有发出。
	notSent bool
}

// wait 发送开始信号并等待取消，返回与真实客户端一致的取消错误。
func (c *blockingOrderClient) wait(ctx context.Context) error {
	c.started <- struct{}{}
	<-ctx.Done()
	if c.notSent {
		return fmt.Errorf("%w: %w", mtop.ErrRequestNotSent, ctx.Err())
	}
	return ctx.Err()
}

// RateBuyer 等待取消后返回错误。
func (c *blockingOrderClient) RateBuyer(ctx context.Context, _, _, _ string) (*mtop.AccountTaskResult, error) {
	return nil, c.wait(ctx)
}

// RequireFlower 等待取消后返回错误。
func (c *blockingOrderClient) RequireFlower(ctx context.Context, _, _ string) (*mtop.AccountTaskResult, error) {
	return nil, c.wait(ctx)
}

// TestManualOrderTasksRunInBackground 验证立即评价与立即求花转入后台、不重复启动，服务停止后按是否可能已发出决定能否重领。
func TestManualOrderTasksRunInBackground(t *testing.T) {
	// tc 是当前任务类型、取消时机与重启后应再次请求的次数。
	for _, tc := range []struct {
		name, taskType string
		notSent        bool
		wantRetry      int
	}{
		{"评价可安全重领", TaskAutoRate, false, 1},
		{"求花未发出可重领", TaskAutoFlower, true, 1},
		{"求花可能已发出不重领", TaskAutoFlower, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// store、cleanup 是测试数据库及释放函数。
			store, cleanup := newAutomationTestStore(t)
			defer cleanup()
			seedLocalCompletedOrders(t, store, context.Background(), "order-1")
			// client 在首单上阻塞。
			client := &blockingOrderClient{fakeAccountTaskClient: &fakeAccountTaskClient{}, started: make(chan struct{}, 1), notSent: tc.notSent}
			// center 是被测自动化中心。
			center := newPolishCenter(store, client)
			// runCtx、stop 模拟服务生命周期。
			runCtx, stop := context.WithCancel(context.Background())
			defer stop()
			center.taskRunner.manualRuns.open(runCtx)
			// first、firstErr 是等待超时后的返回。
			first, firstErr := center.startAccountTask(context.Background(), "cid", tc.taskType, 10*time.Millisecond)
			if firstErr != nil || !first.InProgress {
				t.Fatalf("first=%+v err=%v", first, firstErr)
			}
			<-client.started
			// repeated、repeatErr 是执行期间重复点击的结果。
			repeated, repeatErr := center.StartAccountTask(context.Background(), "cid", tc.taskType)
			if repeatErr != nil || !repeated.InProgress || repeated.Skipped != 1 || len(client.started) != 0 {
				t.Fatalf("repeated=%+v err=%v", repeated, repeatErr)
			}
			// tasks 是执行中的后台状态。
			if tasks := center.ManualTasks("cid"); len(tasks) != 1 || !tasks[0].Summary.InProgress {
				t.Fatalf("tasks=%+v", tasks)
			}
			stop()
			center.taskRunner.manualRuns.closeAndWait()
			// tasks 是中断后的最终状态。
			if tasks := center.ManualTasks("cid"); len(tasks) != 1 || tasks[0].Summary.InProgress || (tc.wantRetry == 1 && tasks[0].Error == "") {
				t.Fatalf("中断后 tasks=%+v", tasks)
			}
			// run 是该订单的运行记录，不得停留在执行中或人工核对。
			if run := latestRun(t, store); run.Status != "failed" {
				t.Fatalf("run=%+v", run)
			}
			// restarted 是重启后的客户端。
			restarted := &fakeAccountTaskClient{}
			// err 是重启后再次执行的错误。
			if _, err := newPolishCenter(store, restarted).StartAccountTask(context.Background(), "cid", tc.taskType); err != nil {
				t.Fatal(err)
			}
			if restarted.rateCalls+restarted.flowerCalls != tc.wantRetry {
				t.Fatalf("重启后请求次数=%d，期望 %d", restarted.rateCalls+restarted.flowerCalls, tc.wantRetry)
			}
		})
	}
}

// TestOrderTaskInterruptBoundaries 验证批次开始前已停止时不领取订单，以及中断状态保存失败时隔离。
func TestOrderTaskInterruptBoundaries(t *testing.T) {
	// canceled、cancel 是已停止的服务上下文。
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	// repository 的中断写入固定失败。
	repository := &accountTaskFlowRepository{value: "cookie", dueOrderIDs: []string{"a"}, dueFlowerIDs: []string{"a"}, interruptErr: errors.New("db down")}
	// client 统计平台请求。
	client := &fakeAccountTaskClient{}
	// coordinator 是被测协调器。
	coordinator := newAccountTaskFlowCoordinator(repository, client)
	// err 是评价批次的返回。
	if _, err := coordinator.runAutoRate(canceled, db.AccountTaskSettings{CookieID: "account"}); !errors.Is(err, errAccountTaskInterrupted) {
		t.Fatalf("rate err=%v", err)
	}
	// err 是求花批次的返回。
	if _, err := coordinator.runAutoFlower(canceled, db.AccountTaskSettings{CookieID: "account"}); !errors.Is(err, errAccountTaskInterrupted) {
		t.Fatalf("flower err=%v", err)
	}
	if client.rateCalls+client.flowerCalls != 0 {
		t.Fatal("服务停止后不应请求平台")
	}
	// err 是中断状态保存失败后的隔离错误。
	if err := coordinator.interruptOrderTask(canceled, "rate:a"); !errors.Is(err, errAutomationNeedsReview) {
		t.Fatalf("err=%v", err)
	}
	// missing 是未装配的自动化中心。
	var missing *Center
	if missing.ManualTasks("a") != nil {
		t.Fatal("未装配时应为空")
	}
	// err 是未装配时的执行错误。
	if _, err := missing.StartAccountTask(context.Background(), "a", TaskAutoRate); err == nil {
		t.Fatal("未装配时应返回错误")
	}
}

// TestAccountTasksAreSerializedPerAccount 验证同账号的手动任务排队执行、定时扫描让行，且结束后不会残留执行中状态。
func TestAccountTasksAreSerializedPerAccount(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	seedLocalCompletedOrders(t, store, ctx, "order-1")
	// err 是开启自动评价与每日擦亮的写入错误。
	if err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true, AutoPolishEnabled: true, PolishTime: "00:00"}); err != nil {
		t.Fatal(err)
	}
	// client 不阻塞，用于统计请求。
	client := newScriptedPolishClient("")
	// center 是被测自动化中心。
	center := newPolishCenter(store, client)
	center.taskRunner.manualRuns.open(ctx)
	defer center.taskRunner.manualRuns.closeAndWait()
	// release 模拟同账号正在执行的长任务。
	release, _ := center.taskRunner.slots.tryAcquire("cid")
	center.scanAccountTasks(ctx)
	// queued、queuedErr 是排队中的手动擦亮。
	queued, queuedErr := center.startAccountTask(ctx, "cid", TaskAutoPolish, 10*time.Millisecond)
	if queuedErr != nil || !queued.InProgress || client.rateCalls != 0 || len(client.calls()) != 0 {
		t.Fatalf("queued=%+v err=%v rate=%d polish=%v", queued, queuedErr, client.rateCalls, client.calls())
	}
	// canceled、cancel 是排队期间被取消的上下文。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	// err 是排队取消后的返回。
	if _, err := center.RunAccountTask(canceled, "cid", TaskAutoRate); !errors.Is(err, errAccountTaskInterrupted) {
		t.Fatalf("err=%v", err)
	}
	release()
	center.taskRunner.manualRuns.wg.Wait()
	if len(client.calls()) != 3 {
		t.Fatalf("排队任务未执行: %v", client.calls())
	}

	// 另一个执行者已领取当日运行时，手动任务应立即结束，之后仍可再次点击。
	// err 是把当日运行改为执行中的写入错误。
	if _, err := store.DB.ExecContext(ctx, `UPDATE account_task_runs SET status='running',started_at=? WHERE task_type='auto_polish'`, time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	// attempt 是重复点击次数。
	for attempt := 0; attempt < 2; attempt++ {
		// summary、err 是点击结果。
		summary, err := center.StartAccountTask(ctx, "cid", TaskAutoPolish)
		if err != nil || summary.Message != "擦亮正在后台执行" {
			t.Fatalf("attempt=%d summary=%+v err=%v", attempt, summary, err)
		}
	}
	if tasks := center.ManualTasks("cid"); len(tasks) != 1 || tasks[0].Summary.InProgress { // tasks 是结束后的状态。
		t.Fatalf("tasks=%+v", tasks)
	}
}

// TestManualRunKeepsHoldsRegisteredAfterRequest 验证用户点击之后才登记的风控阻断不会被本次手动任务解除。
func TestManualRunKeepsHoldsRegisteredAfterRequest(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// repository 是可领取擦亮的仓储。
	repository := &accountTaskFlowRepository{value: "cookie", runtimeData: db.CookieRuntimeData{Value: "sid=1"}, immediateClaimed: true}
	// client 在擦亮第一个商品时阻塞。
	client := newScriptedPolishClient("")
	// coordinator 是被测协调器。
	coordinator := newAccountTaskFlowCoordinator(repository, client)
	// startedAt 是手动任务的开始时间。
	startedAt := time.Now().Add(-time.Minute)
	coordinator.deferredBlocked.Store("account", accountTaskRiskBlock{blockedAt: time.Now()})
	coordinator.settleDeferredHoldAfterManualRun(ctx, "account", startedAt, "", nil)
	if _, held := coordinator.deferredBlocked.Load("account"); !held { // held 表示阻断仍在。
		t.Fatal("执行期间新登记的阻断不应解除")
	}
	coordinator.settleDeferredHoldAfterManualRun(ctx, "account", time.Now().Add(time.Second), "", nil)
	if _, held := coordinator.deferredBlocked.Load("account"); held { // held 表示阻断仍在。
		t.Fatal("点击前登记的阻断应由手动执行解除")
	}
	// release 占用执行权，使手动任务排队。
	release, _ := coordinator.slots.tryAcquire("account")
	// result 接收排队任务的错误。
	result := make(chan error, 1)
	go func() {
		// err 是排队任务的返回错误。
		_, err := coordinator.runAccountTask(ctx, "account", TaskAutoPolish)
		result <- err
	}()
	time.Sleep(50 * time.Millisecond)
	coordinator.riskBlocked.Store("account", accountTaskRiskBlock{blockedAt: time.Now().Add(time.Second), minHold: accountTaskRiskMinHold})
	release()
	// err 是排队任务的返回错误。
	if err := <-result; err == nil || client.fetchItemsCalls != 0 {
		t.Fatalf("err=%v calls=%d", err, client.fetchItemsCalls)
	}
	if _, held := coordinator.riskBlocked.Load("account"); !held { // held 表示阻断仍在。
		t.Fatal("排队期间触发的风控不应解除")
	}
}
