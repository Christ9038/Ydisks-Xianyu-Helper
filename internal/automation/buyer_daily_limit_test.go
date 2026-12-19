package automation

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// reviewedTask 返回 buyer-1 对订单 orderID 的实时评价事件。
func reviewedTask(orderID string) Task {
	return Task{Source: "ws", AccountID: "cid", OrderRole: OrderRoleSeller, TriggerType: TriggerBuyerReviewed,
		OrderID: orderID, ItemID: "item-1", BuyerID: "buyer-1", ChatID: "chat-1"}
}

// newDailyGiftFixture 创建带评价赠品规则和两笔同买家订单的夹具，config 是规则配置 JSON，logs 收集中心日志。
func newDailyGiftFixture(t *testing.T, config string) (reviewGiftFixture, *bytes.Buffer) {
	t.Helper()
	// fixture 是不带默认规则的评价赠品环境。
	fixture := newReviewGiftFixture(t, false)
	// err 是创建规则错误。
	if _, err := fixture.store.Automation.Create(context.Background(), db.AutomationRuleInput{
		UserID: fixture.adminID, CookieID: "cid", Name: "daily-gift", TriggerType: TriggerBuyerReviewed, Enabled: true, ConfigJSON: config,
		Actions: []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "gift", Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	// logs 收集文本日志。
	logs := &bytes.Buffer{}
	fixture.center = New(fixture.store, testSenderProvider{sender: fixture.sender}, slog.New(slog.NewTextHandler(logs, nil)))
	fixture.seedOrder(t, "order-a", "cid", "completed", true)
	fixture.seedOrder(t, "order-b", "cid", "completed", true)
	return fixture, logs
}

// lockedSender 为并发用例串行化 testSender 的文本记录。
type lockedSender struct {
	*testSender
	// mu 保护内嵌 testSender 的文本切片。
	mu sync.Mutex
}

// SendText 加锁后记录文本消息。
func (s *lockedSender) SendText(ctx context.Context, chatID, toUserID, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.testSender.SendText(ctx, chatID, toUserID, text)
}

// lockedSenderProvider 向中心提供加锁发送器。
type lockedSenderProvider struct {
	// sender 是并发安全的发送器。
	sender *lockedSender
}

// Sender 返回加锁发送器。
func (p lockedSenderProvider) Sender(string) (MessageSender, bool) { return p.sender, true }

// sentCount 返回发送器已记录的文本消息数；仅在事件处理全部结束后调用。
func sentCount(sender *testSender) int {
	return len(sender.texts)
}

// TestBuyerDailyGiftLimit 验证开启限制后同一买家当天第二单不再发赠品并写明原因，关闭时两单都发。
func TestBuyerDailyGiftLimit(t *testing.T) {
	// cases 列出开关配置与期望发送次数。
	for _, tc := range []struct {
		// config 是规则配置。
		config string
		// want 是两单评价后的期望赠品数。
		want int
	}{{`{"buyer_daily_once":true}`, 1}, {`{}`, 2}} {
		// fixture、logs 是当前配置的环境和日志。
		fixture, logs := newDailyGiftFixture(t, tc.config)
		// orderID 是依次评价的订单。
		for _, orderID := range []string{"order-a", "order-b", "order-a"} {
			// err 是事件处理错误。
			if err := fixture.center.HandleTask(context.Background(), reviewedTask(orderID)); err != nil {
				t.Fatal(err)
			}
		}
		// got 是实际发出的文本消息数。
		if got := sentCount(fixture.sender); got != tc.want {
			t.Fatalf("config=%s sent=%d want=%d\n%s", tc.config, got, tc.want, logs.String())
		}
		if !strings.Contains(logs.String(), "reason=already_handled") || !strings.Contains(logs.String(), "评价赠品开始执行") {
			t.Fatalf("缺少诊断日志:\n%s", logs.String())
		}
		if strings.Contains(logs.String(), "reason=already_sent_today") != (tc.want == 1) {
			t.Fatalf("每日限制日志与配置不符:\n%s", logs.String())
		}
	}
}

// TestBuyerDailyGiftConcurrent 验证同一买家两条评价并发到达时只有一单取得名额。
func TestBuyerDailyGiftConcurrent(t *testing.T) {
	// fixture 是开启限制的环境。
	fixture, _ := newDailyGiftFixture(t, `{"buyer_daily_once":true}`)
	fixture.center = New(fixture.store, lockedSenderProvider{sender: &lockedSender{testSender: fixture.sender}}, nil)
	// wait 等待两条并发事件处理完成。
	var wait sync.WaitGroup
	// orderID 是并发评价的订单。
	for _, orderID := range []string{"order-a", "order-b"} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			// err 是事件处理错误。
			if err := fixture.center.HandleTask(context.Background(), reviewedTask(orderID)); err != nil {
				t.Error(err)
			}
		}()
	}
	wait.Wait()
	// got 是实际发出的文本消息数。
	if got := sentCount(fixture.sender); got != 1 {
		t.Fatalf("sent=%d want=1", got)
	}
}

// TestBuyerDailyClaimScope 验证只有两类规则受限，人工补发和缺少买家标识时不限制。
func TestBuyerDailyClaimScope(t *testing.T) {
	// rule 是开启限制的评价规则。
	rule := db.AutomationRule{TriggerType: TriggerBuyerReviewed, ConfigJSON: `{"buyer_daily_once":true}`}
	// limited 表示实时事件是否受限。
	if _, limited := buyerDailyClaimFor(reviewedTask("o"), rule); !limited {
		t.Fatal("实时评价事件应受限")
	}
	// manual、noBuyer 是不受限的任务。
	manual, noBuyer := reviewedTask("o"), reviewedTask("o")
	manual.Source, noBuyer.BuyerID = "manual", " "
	// task 是当前不受限任务。
	for _, task := range []Task{manual, noBuyer, reviewedTask("")} {
		// limited 表示是否受限。
		if _, limited := buyerDailyClaimFor(task, rule); limited {
			t.Fatalf("不应受限: %+v", task)
		}
	}
	rule.TriggerType = TriggerOrderPaid
	if ruleBuyerDailyOnce(rule) {
		t.Fatal("付款发货规则不支持每日限制")
	}
}

// TestBuyerDailyReviewRequest 验证求评价扫描对同一买家当天只发一单，另一单不计次数，名额过期后再发。
func TestBuyerDailyReviewRequest(t *testing.T) {
	// fixture 是评价测试环境。
	fixture := newReviewGiftFixture(t, false)
	// ctx 是测试上下文。
	ctx := context.Background()
	// err 是创建规则错误。
	if _, err := fixture.store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: fixture.adminID, CookieID: "cid", Name: "daily-request", TriggerType: TriggerReviewMissingTimeout, Enabled: true,
		ConfigJSON: `{"after_shipped_hours":0,"buyer_daily_once":true}`,
		Actions:    []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "please", Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	// orderID 是同一买家的待求评订单。
	for _, orderID := range []string{"order-a", "order-b"} {
		fixture.seedOrder(t, orderID, "cid", "shipped", true)
		// err 是写入发货时间错误。
		if err := fixture.store.Automation.MarkOrderEventTime(ctx, orderID, "shipped_at"); err != nil {
			t.Fatal(err)
		}
	}
	// scheduler 是被测调度器。
	scheduler := NewScheduler(fixture.center)
	scheduler.scan(ctx)
	scheduler.scan(ctx)
	// got 是实际发出的文本消息数。
	if got := sentCount(fixture.sender); got != 1 {
		t.Fatalf("当天 sent=%d want=1", got)
	}
	// requests 是两单累计求评次数。
	var requests int
	// err 是读取错误。
	if err := fixture.store.DB.QueryRowContext(ctx, `SELECT SUM(review_request_count) FROM orders`).Scan(&requests); err != nil || requests != 1 {
		t.Fatalf("requests=%d err=%v", requests, err)
	}
	// yesterday 把占位挪到前一天，模拟跨日。
	yesterday := beijingNow().Add(-24 * time.Hour).Format(buyerDailyClaimDayLayout)
	// err 是改写错误。
	if _, err := fixture.store.DB.ExecContext(ctx, `UPDATE automation_buyer_daily_claims SET claim_day=?`, yesterday); err != nil {
		t.Fatal(err)
	}
	scheduler.scan(ctx)
	// got 是实际发出的文本消息数。
	if got := sentCount(fixture.sender); got != 2 {
		t.Fatalf("次日 sent=%d want=2", got)
	}
}

// TestReviewGiftDiagnosticLogs 验证各类未执行原因和延迟滞后日志，且日志不含消息正文与凭证。
func TestReviewGiftDiagnosticLogs(t *testing.T) {
	// fixture 是不带规则的环境。
	fixture := newReviewGiftFixture(t, false)
	// logs 收集日志。
	logs := &bytes.Buffer{}
	// logger 是文本日志器。
	logger := slog.New(slog.NewTextHandler(logs, nil))
	fixture.center = New(fixture.store, testSenderProvider{sender: fixture.sender}, logger)
	// task 是带敏感字段的评价事件。
	task := reviewedTask("order-x")
	task.CookieStr, task.Text = "secret-cookie", "secret-text"
	fixture.seedOrder(t, "order-x", "cid", "completed", true)
	// err 是事件处理错误。
	if err := fixture.center.HandleTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	task.OrderRole = OrderRoleBuyer
	// err 是买家副本处理错误。
	if err := fixture.center.HandleTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	logDeferredReviewGiftLag(context.Background(), logger, task, reviewGiftLagWarnThreshold+1, 1)
	logDeferredReviewGiftLag(context.Background(), logger, task, 1, 1)
	// want 是必须出现的日志片段。
	for _, want := range []string{"reason=no_matching_rule", "enabled_rules=0", "reason=explicit_buyer_role", "level=WARN", "lag_seconds=61", "lag_seconds=1"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("缺少 %q:\n%s", want, logs.String())
		}
	}
	if strings.Contains(logs.String(), "secret-") {
		t.Fatalf("日志泄露敏感内容:\n%s", logs.String())
	}
}

// TestBuyerDailyReviewRequestTenOrders 验证同一买家 10 笔订单同时到期时当天只发一条求评价。
func TestBuyerDailyReviewRequestTenOrders(t *testing.T) {
	// fixture 是评价测试环境。
	fixture := newReviewGiftFixture(t, false)
	// ctx 是测试上下文。
	ctx := context.Background()
	// err 是创建规则错误。
	if _, err := fixture.store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: fixture.adminID, CookieID: "cid", Name: "daily-request", TriggerType: TriggerReviewMissingTimeout, Enabled: true,
		ConfigJSON: `{"after_shipped_hours":0,"buyer_daily_once":true}`,
		Actions:    []db.AutomationActionInput{{ActionType: ActionSendText, MessageTemplate: "please", Enabled: true}},
	}); err != nil {
		t.Fatal(err)
	}
	// index 是订单序号。
	for index := range 10 {
		// orderID 是当前订单号。
		orderID := fmt.Sprintf("order-%02d", index)
		fixture.seedOrder(t, orderID, "cid", "shipped", true)
		// err 是写入发货时间错误。
		if err := fixture.store.Automation.MarkOrderEventTime(ctx, orderID, "shipped_at"); err != nil {
			t.Fatal(err)
		}
	}
	// scheduler 是被测调度器。
	scheduler := NewScheduler(fixture.center)
	// round 是扫描轮次，多于订单数以覆盖每轮限额。
	for range 8 {
		scheduler.scan(ctx)
	}
	if got := sentCount(fixture.sender); got != 1 { // got 是实际发出的求评价条数。
		t.Fatalf("sent=%d want=1", got)
	}
}

// TestBuyerDailyStorageFailures 验证占位表读写失败时赠品不放行、求评价本轮跳过，且清理失败只记录日志。
func TestBuyerDailyStorageFailures(t *testing.T) {
	// fixture、logs 是开启限制的环境和日志。
	fixture, logs := newDailyGiftFixture(t, `{"buyer_daily_once":true}`)
	// ctx 是测试上下文。
	ctx := context.Background()
	// err 是删除占位表的错误。
	if _, err := fixture.store.DB.ExecContext(ctx, `DROP TABLE automation_buyer_daily_claims`); err != nil {
		t.Fatal(err)
	}
	// err 是事件处理结果；前置失败会延期重试，不应发送。
	if err := fixture.center.HandleTask(ctx, reviewedTask("order-a")); err != nil {
		t.Fatal(err)
	}
	if sentCount(fixture.sender) != 0 || !strings.Contains(logs.String(), "占用买家每日发送名额") {
		t.Fatalf("占位失败不得发送: sent=%d\n%s", sentCount(fixture.sender), logs.String())
	}
	// scheduler 是被测调度器。
	scheduler := NewScheduler(fixture.center)
	// rule 是开启限制的求评价规则。
	rule := db.AutomationRule{TriggerType: TriggerReviewMissingTimeout, ConfigJSON: `{"buyer_daily_once":true}`}
	if !scheduler.reviewRequestBuyerTaken(ctx, reviewedTask("order-a"), rule) {
		t.Fatal("读取失败时本轮不应发送")
	}
	scheduler.pruneBuyerDailyClaims(ctx)
	// want 是两类失败日志。
	for _, want := range []string{"查询买家每日发送名额失败", "清理过期买家每日发送记录失败"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("缺少 %q:\n%s", want, logs.String())
		}
	}
}

// TestReviewGiftDiagnosticFallbacks 验证规则计数与运行读取失败时的占位字段、自动评价三种买家评价状态和事件形状。
func TestReviewGiftDiagnosticFallbacks(t *testing.T) {
	// fixture、logs 是测试环境和日志。
	fixture, logs := newDailyGiftFixture(t, `{}`)
	// canceled、cancel 用已取消上下文触发读取失败。
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	fixture.center.logReviewGiftNoRule(canceled, reviewedTask("order-a"))
	fixture.center.runs.logReviewGiftDuplicate(canceled, reviewedTask("order-a"), 1, "missing")
	// 非评价任务不输出重复处理诊断。
	fixture.center.runs.logReviewGiftDuplicate(canceled, Task{TriggerType: TriggerOrderPaid}, 1, "missing")
	// err 是写入评价时间错误。
	if err := fixture.store.Automation.MarkOrderEventTime(context.Background(), "order-a", "buyer_reviewed_at"); err != nil {
		t.Fatal(err)
	}
	// orderID 依次覆盖已评价、未评价和读取失败。
	for _, orderID := range []string{"order-a", "order-b", "order-missing"} {
		fixture.center.taskRunner.logAutoRateResult(context.Background(), "cid", orderID, "success")
	}
	// want 是必须出现的字段。
	for _, want := range []string{"enabled_rules=-1", "run_status=unknown", "buyer_reviewed=yes", "buyer_reviewed=no", "buyer_reviewed=unknown"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("缺少 %q:\n%s", want, logs.String())
		}
	}
	// contentType、shape 是事件诊断字段。
	contentType, shape := ReviewEventShape(Task{UpdateKey: "c:o:10:BUYER_RATE_SELLER:26", ChatID: "c", OrderID: "o",
		Raw: map[string]any{"1": map[string]any{"6": map[string]any{"3": map[string]any{"4": "26"}}}}})
	if shape != "{chat}:{order}:10:BUYER_RATE_SELLER:26" {
		t.Fatalf("contentType=%q shape=%q", contentType, shape)
	}
	// conflict 是角色字段矛盾的评价卡片原因。
	conflict := unrecognizedReviewReason(rawFields{orderRoleConflict: true, updateKey: "c:o:10:BUYER_RATE_SELLER:26"})
	if conflict != "role_conflict" {
		t.Fatalf("reason=%q", conflict)
	}
}
