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
