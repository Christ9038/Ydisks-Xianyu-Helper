package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// drainOutbox 派发一轮并等待本轮全部发送结束，供需要同步断言的测试使用。
func (n *Notifier) drainOutbox(ctx context.Context) {
	n.dispatchOutbox(ctx)
	n.senders.Wait()
}

// TestDispatchOutboxBusyChannelDoesNotBlockOthers 验证渠道卡住期间派发立即返回、
// 其他渠道的后续消息照常发送，且忙碌渠道不会被重复领取。
func TestDispatchOutboxBusyChannelDoesNotBlockOthers(t *testing.T) {
	// store、cleanup 提供真实 SQLite 仓储及关闭责任。
	store, cleanup := newNotifyStoreBare(t)
	defer cleanup()
	// release 关闭后放行慢渠道。
	release := make(chan struct{})
	// releaseSlow 可重复调用，保证任何失败路径都不会让服务器关闭时卡住。
	releaseSlow := sync.OnceFunc(func() { close(release) })
	// slowCalls 统计慢渠道收到的请求数。
	var slowCalls atomic.Int32
	// reached 在慢渠道首次收到请求时发信号。
	reached := make(chan struct{}, 2)
	// slow 在放行前不返回。
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		slowCalls.Add(1)
		reached <- struct{}{}
		<-release
	}))
	defer slow.Close()
	defer releaseSlow()
	// delivered 在健康渠道每次收到请求时发信号。
	delivered := make(chan struct{}, 2)
	// healthy 立即成功。
	healthy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { delivered <- struct{}{} }))
	defer healthy.Close()
	addWebhookChannel(t, store, "cid", "slow", slow.URL)
	addWebhookChannel(t, store, "cid", "healthy", healthy.URL)
	// notifier 使用真实仓储，手动派发以控制时序。
	notifier := New("cid", store, nilLogger())
	notifier.started.Store(true)
	// ctx 是本用例的根上下文。
	ctx := context.Background()
	// round 是当前轮次：每轮新增事件并派发，慢渠道始终卡在第一轮。
	for round := range 2 {
		notifier.NotifyEvent(ctx, NotificationEvent{AccountID: "cid", Type: EventSystemError, Title: "t"})
		notifier.dispatchOutbox(ctx)
		select {
		case <-delivered:
		case <-time.After(5 * time.Second):
			releaseSlow()
			t.Fatalf("第 %d 轮健康渠道未收到通知", round+1)
		}
		// 等健康渠道释放占用，避免下一轮因其仍在收口而跳过。
		waitChannelCount(t, notifier, 1)
	}
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Error("慢渠道未收到请求")
	}
	if slowCalls.Load() != 1 {
		t.Errorf("忙碌渠道不应重复发送: calls=%d", slowCalls.Load())
	}
	releaseSlow()
	notifier.senders.Wait()
}

// waitChannelCount 等待在途渠道数降到 want。
func waitChannelCount(t *testing.T, n *Notifier, want int) {
	t.Helper()
	// deadline 是等待上限。
	deadline := time.Now().Add(5 * time.Second)
	for {
		n.sendingMu.Lock()
		// count 是当前在途渠道数。
		count := len(n.sending)
		n.sendingMu.Unlock()
		if count == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("在途渠道数=%d want %d", count, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestDrainOutboxCancelledStopsSending 验证 Context 取消后不再发起新的投递。
func TestDrainOutboxCancelledStopsSending(t *testing.T) {
	// repository 保存一条不应被发送的消息。
	repository := &scriptedOutboxRepository{pending: []db.NotificationOutboxMessage{{ID: 1, ChannelID: 1, AttemptCount: 1}}}
	// ctx、cancel 构造已取消的 worker 上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	NewWithRepository("cid", repository, nilLogger()).drainOutbox(ctx)
	if repository.retryCalls != 0 {
		t.Fatalf("retry calls=%d", repository.retryCalls)
	}
}
