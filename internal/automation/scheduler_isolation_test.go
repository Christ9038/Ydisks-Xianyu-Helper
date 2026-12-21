package automation

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// blockingRateClient 在 RateBuyer 中阻塞到 release 关闭或 ctx 取消，用来模拟被 MTOP 节流拖住的慢账号任务。
type blockingRateClient struct {
	// fakeAccountTaskClient 提供除评价外的其余账号任务平台响应。
	*fakeAccountTaskClient
	// entered 在评价请求开始阻塞时关闭一次，供测试确认账号任务已卡住。
	entered chan struct{}
	// release 关闭后阻塞中的评价请求返回成功。
	release chan struct{}
}

// RateBuyer 通知测试已进入评价请求，然后阻塞到放行或取消。
func (c *blockingRateClient) RateBuyer(ctx context.Context, _, _, _ string) (*mtop.AccountTaskResult, error) {
	select {
	case <-c.entered:
	default:
		close(c.entered)
	}
	select {
	case <-c.release:
		return &mtop.AccountTaskResult{Success: true, Message: "ok"}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TestSchedulerReviewRequestCapsPerAccountPerScan 验证同账号集中到期的求评价订单按每轮限额分批发出，未处理的订单下一轮继续。
func TestSchedulerReviewRequestCapsPerAccountPerScan(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本测试的数据库与扫描上下文。
	ctx := context.Background()
	// admin 是创建规则所需的管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	if // err 保存该步骤的数据库或调度错误，非空即中断测试。
	_, err := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", Name: "review-cap", TriggerType: TriggerReviewMissingTimeout, Enabled: true,
		ConfigJSON: `{"after_shipped_hours":1,"max_attempts":1}`,
		Actions:    []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "review", Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	// shipped 是早已超过首次等待小时的发货时间，使 30 笔订单同时到期。
	shipped := time.Now().UTC().Add(-2 * time.Hour).Format("2006-01-02 15:04:05")
	for /* i 是订单序号，用于生成唯一订单号与会话号 */ i := range 30 {
		if // err 保存该步骤的数据库或调度错误，非空即中断测试。
		_, err := store.DB.ExecContext(ctx, `INSERT INTO orders
			(order_id,cookie_id,buyer_id,chat_id,system_shipped,shipped_at,review_request_count,updated_at,order_status)
			VALUES (?,?,?,?,1,?,0,?,'shipped')`, fmt.Sprintf("cap-%03d", i), "cid", "buyer", fmt.Sprintf("chat-%03d", i), shipped, shipped); err != nil {
			t.Fatal(err)
		}
	}
	// sender 记录实际发出的消息。
	sender := &testSender{}
	// scheduler 是被测调度器。
	scheduler := NewScheduler(New(store, testSenderProvider{sender: sender}, nil))
	scheduler.scan(ctx)
	if len(sender.texts) != reviewRequestPerAccountPerScan {
		t.Fatalf("首轮应只发 %d 条，实际 %d", reviewRequestPerAccountPerScan, len(sender.texts))
	}
	scheduler.scan(ctx)
	// want 是两轮扫描后累计应发出的求评价条数。
	want := 2 * reviewRequestPerAccountPerScan
	if len(sender.texts) != want {
		t.Fatalf("第二轮应继续发出下一批，累计应为 %d，实际 %d", want, len(sender.texts))
	}
}

// TestAutoRateBatchLimitCapsPerScan 验证自动评价单轮最多提交 autoRateBatchLimit 笔，剩余订单留给下一轮。
func TestAutoRateBatchLimitCapsPerScan(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本测试的扫描上下文。
	ctx := context.Background()
	// client 统计评价请求次数。
	client := &fakeAccountTaskClient{}
	// center 注入账号任务平台替身。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, slog.New(slog.DiscardHandler), CenterDependencies{AccountTaskClient: client})
	if // err 保存该步骤的数据库或调度错误，非空即中断测试。
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true, RateContent: "交易愉快", PolishTime: "03:00"}); err != nil {
		t.Fatal(err)
	}
	// extra 是超出单轮上限的订单数。
	const extra = 5
	// orderIDs 是本地已确认收货的候选订单。
	orderIDs := make([]string, 0, autoRateBatchLimit+extra)
	for /* i 是候选订单序号，用于生成唯一订单号 */ i := range autoRateBatchLimit + extra {
		orderIDs = append(orderIDs, fmt.Sprintf("rate-%03d", i))
	}
	seedLocalCompletedOrders(t, store, ctx, orderIDs...)
	center.scanAccountTasks(ctx)
	if client.rateCalls != autoRateBatchLimit {
		t.Fatalf("首轮评价请求=%d，应为上限 %d", client.rateCalls, autoRateBatchLimit)
	}
	center.scanAccountTasks(ctx)
	if client.rateCalls != autoRateBatchLimit+extra {
		t.Fatalf("次轮应补完剩余订单，累计请求=%d，应为 %d", client.rateCalls, autoRateBatchLimit+extra)
	}
}

// TestSchedulerDeferredActionNotBlockedBySlowAccountTask 验证账号任务（自动评价）被节流拖住时，已到期的延迟动作（如评价赠品）仍能发出，
// 且调度器取消后所有循环都能汇合退出。
func TestSchedulerDeferredActionNotBlockedBySlowAccountTask(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是创建规则与读取状态使用的非取消上下文。
	ctx := context.Background()
	// admin 是创建规则所需的管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	if // err 保存该步骤的数据库或调度错误，非空即中断测试。
	_, err := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", Name: "gift", TriggerType: TriggerBuyerReviewed, Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "gift-message", Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	// client 的评价请求会一直阻塞，模拟自动评价被节流拖住。
	client := &blockingRateClient{fakeAccountTaskClient: &fakeAccountTaskClient{}, entered: make(chan struct{}), release: make(chan struct{})}
	// sender 记录赠品消息。
	sender := &testSender{}
	// center 同时装配发送器与阻塞的账号任务客户端。
	center := NewWithDependencies(store, testSenderProvider{sender: sender}, slog.New(slog.DiscardHandler), CenterDependencies{AccountTaskClient: client})
	if // err 保存该步骤的数据库或调度错误，非空即中断测试。
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true, RateContent: "交易愉快", PolishTime: "03:00"}); err != nil {
		t.Fatal(err)
	}
	seedLocalCompletedOrders(t, store, ctx, "slow-order")
	// scheduler 的延迟扫描周期缩短以加快测试；通用周期保持长，排除分钟级扫描影响。
	scheduler := NewScheduler(center)
	scheduler.interval = time.Hour
	scheduler.deferredInterval = 10 * time.Millisecond
	// runCtx、cancel 控制调度器生命周期。
	runCtx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		scheduler.Wait()
	}()
	go scheduler.Run(runCtx)
	select {
	case <-client.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("自动评价请求未开始，无法构造慢账号任务")
	}
	// 账号任务已卡住后再写入一条已到期的赠品延迟任务。
	if // err 保存该步骤的数据库或调度错误，非空即中断测试。
	err := center.deferTask(ctx, Task{Source: "scheduler-test", AccountID: "cid", TriggerType: TriggerBuyerReviewed, OrderID: "gift-order", ChatID: "chat", BuyerID: "buyer"}, time.Now().UTC().Unix()); err != nil {
		t.Fatal(err)
	}
	// deadline 是延迟动作应被执行的最长等待。
	deadline := time.Now().Add(4 * time.Second)
	for {
		// pending 是尚未执行的延迟任务数，执行成功后应归零。
		var pending int
		if // err 保存该步骤的数据库或调度错误，非空即中断测试。
		err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_pending_tasks`).Scan(&pending); err != nil {
			t.Fatal(err)
		}
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("账号任务阻塞期间延迟动作没有被执行")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	// waitCtx 限制关闭等待：取消后阻塞的评价请求随 ctx 返回，所有循环都应汇合。
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer waitCancel()
	if // err 保存该步骤的数据库或调度错误，非空即中断测试。
	err := scheduler.WaitContext(waitCtx); err != nil {
		t.Fatalf("取消后调度器未能汇合退出: %v", err)
	}
	if len(sender.texts) != 1 || sender.texts[0] != "gift-message" {
		t.Fatalf("赠品发送=%v", sender.texts)
	}
}

// failingCountSender 记录发送尝试次数并总是返回错误，用来验证失败的尝试同样占用求评价额度。
type failingCountSender struct {
	// testSender 提供 SendImage、UpdateCookie 等其余 MessageSender 方法的测试实现。
	testSender
	// attempts 是 SendText 被调用的总次数。
	attempts int
}

// SendText 记录一次尝试并返回发送失败。
func (s *failingCountSender) SendText(context.Context, string, string, string) error {
	s.attempts++
	return fmt.Errorf("模拟发送失败")
}

// failingSenderProvider 把 failingCountSender 提供给自动化中心，对任何账号都返回就绪的发送器。
type failingSenderProvider struct {
	// sender 是被所有账号共用的失败发送器。
	sender *failingCountSender
}

// Sender 返回共用的失败发送器，表示账号 WebSocket 已就绪。
func (p failingSenderProvider) Sender(string) (MessageSender, bool) { return p.sender, true }

// TestSchedulerReviewRequestFailedAttemptsConsumeQuota 验证持续发送失败的账号每轮也只尝试限额内的订单，不会对全部到期订单逐一重试。
func TestSchedulerReviewRequestFailedAttemptsConsumeQuota(t *testing.T) {
	// store、cleanup 是隔离的 SQLite 存储及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本测试的数据库与扫描上下文。
	ctx := context.Background()
	// admin 是创建规则所需的管理员。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	if // err 是创建求评价规则的错误。
	_, err := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", Name: "review-fail", TriggerType: TriggerReviewMissingTimeout, Enabled: true,
		ConfigJSON: `{"after_shipped_hours":1,"max_attempts":1}`,
		Actions:    []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "review", Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	// shipped 是早已超过首次等待小时的发货时间。
	shipped := time.Now().UTC().Add(-2 * time.Hour).Format("2006-01-02 15:04:05")
	for /* i 是订单序号，用于生成唯一订单号与会话号 */ i := range 20 {
		if // err 是写入到期订单夹具的错误。
		_, err := store.DB.ExecContext(ctx, `INSERT INTO orders
			(order_id,cookie_id,buyer_id,chat_id,system_shipped,shipped_at,review_request_count,updated_at,order_status)
			VALUES (?,?,?,?,1,?,0,?,'shipped')`, fmt.Sprintf("fail-%03d", i), "cid", "buyer", fmt.Sprintf("chat-%03d", i), shipped, shipped); err != nil {
			t.Fatal(err)
		}
	}
	// sender 对每次发送都失败并计数。
	sender := &failingCountSender{}
	NewScheduler(New(store, failingSenderProvider{sender: sender}, nil)).scan(ctx)
	if sender.attempts == 0 || sender.attempts > reviewRequestPerAccountPerScan {
		t.Fatalf("单轮发送尝试=%d，应在 1..%d 之间", sender.attempts, reviewRequestPerAccountPerScan)
	}
}
