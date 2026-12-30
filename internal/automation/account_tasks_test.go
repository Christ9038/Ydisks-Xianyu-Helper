package automation

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// fakeAccountTaskClient 用于本次流程后续判断的fake账号任务Client
type fakeAccountTaskClient struct {
	pendingCalls int
	rateCalls    int
	polishCalls  int
	pending      []mtop.PendingRateOrder
	pendingErr   error
	rateErr      error
	polishErr    error
	// stateCalls、stateErr 是擦亮状态查询次数和预置错误。
	stateCalls int
	stateErr   error
	// shop 表示账号是鱼小铺；polished 是平台记录的当日已擦亮。
	shop, polished bool
	// doTasks 记录每次擦亮请求的任务开关。
	doTasks []bool
	// flowerCalls、flowerOrders 记录求小红花请求次数和请求订单，用于断言每单只请求一次且批次中止后不再请求。
	flowerCalls  int
	flowerOrders []string
	// flowerErrs 按订单号预置求花错误；未预置的订单求花成功。
	flowerErrs map[string]error
}

// cancelingAccountTaskClient 在评价动作已经返回成功前取消调用方上下文，用于验证补偿收口不会依赖已取消请求。
type cancelingAccountTaskClient struct {
	// fakeAccountTaskClient 提供除取消场景外的账号任务平台响应。
	*fakeAccountTaskClient
	// cancel 负责模拟外部动作完成后请求生命周期结束。
	cancel context.CancelFunc
}

// RateBuyer 在记录远端动作成功结果前取消调用方上下文。
func (c *cancelingAccountTaskClient) RateBuyer(_ context.Context, cookiesStr, tradeID, feedback string) (*mtop.AccountTaskResult, error) {
	c.rateCalls++
	c.cancel()
	return &mtop.AccountTaskResult{Success: true, Message: "ok"}, nil
}

// FetchPendingRateOrders 封装FetchPendingRate订单列表业务协调。
func (f *fakeAccountTaskClient) FetchPendingRateOrders(context.Context, string, int, int) (*mtop.PendingRateResult, error) {
	f.pendingCalls++
	if f.pendingErr != nil {
		return nil, f.pendingErr
	}
	return &mtop.PendingRateResult{Orders: f.pending}, nil
}

// RateBuyer 封装Rate买家业务协调。
func (f *fakeAccountTaskClient) RateBuyer(context.Context, string, string, string) (*mtop.AccountTaskResult, error) {
	f.rateCalls++
	if f.rateErr != nil {
		return nil, f.rateErr
	}
	return &mtop.AccountTaskResult{Success: true, Message: "ok"}, nil
}

// RequireFlower 记录求花请求，并按订单返回预置错误或成功结果。
func (f *fakeAccountTaskClient) RequireFlower(_ context.Context, _ string, tradeID string) (*mtop.AccountTaskResult, error) {
	f.flowerCalls++
	f.flowerOrders = append(f.flowerOrders, tradeID)
	if // err 是该订单预置的求花错误。
	err := f.flowerErrs[tradeID]; err != nil {
		return nil, err
	}
	return &mtop.AccountTaskResult{Success: true, Message: "SUCCESS::调用成功"}, nil
}

// FetchPolishState 返回按 shop 与 polished 构造的账号状态。
func (f *fakeAccountTaskClient) FetchPolishState(context.Context, string) (*mtop.PolishState, error) {
	f.stateCalls++
	if f.stateErr != nil {
		return nil, f.stateErr
	}
	// accountType 是账号类型。
	accountType := mtop.PolishAccountNormal
	if f.shop {
		accountType = mtop.PolishAccountShop
	}
	return &mtop.PolishState{AccountType: accountType, Polished: f.polished}, nil
}

// FetchItemsPage 固定返回一件在售商品。
func (f *fakeAccountTaskClient) FetchItemsPage(context.Context, string, int, int) (*mtop.ItemListResult, error) {
	return &mtop.ItemListResult{Items: []mtop.ItemListItem{{ID: "item"}}}, nil
}

// PolishAccount 记录任务开关；成功时把账号标记为已擦亮。
func (f *fakeAccountTaskClient) PolishAccount(_ context.Context, _ string, doTask bool) (*mtop.AccountTaskResult, error) {
	f.polishCalls++
	f.doTasks = append(f.doTasks, doTask)
	if f.polishErr != nil {
		return nil, f.polishErr
	}
	f.polished = true
	return &mtop.AccountTaskResult{Success: true, Message: "ok"}, nil
}

// seedLocalCompletedOrders 写入已由买家确认收货事件确认的本地订单，供自动评价任务读取而无需查询平台列表。
func seedLocalCompletedOrders(t *testing.T, store *db.Store, ctx context.Context, orderIDs ...string) {
	t.Helper()
	// orderID 表示当前要写入确认收货事实的本地订单标识。
	for _, orderID := range orderIDs {
		// upsertErr 保存“已完成”订单事实写入错误；完成时间是自动评价任务的本地消费门槛。
		upsertErr := store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{CookieID: "cid", OrderStatus: "completed"})
		if upsertErr != nil {
			t.Fatalf("写入本地已完成订单 %q: %v", orderID, upsertErr)
		}
		// markErr 保存确认收货事件时间写入错误，缺少该时间的订单不得触发远端评价。
		markErr := store.Automation.MarkOrderEventTime(ctx, orderID, "completed_at")
		if markErr != nil {
			t.Fatalf("写入确认收货时间 %q: %v", orderID, markErr)
		}
	}
}

// TestAccountTaskRateIsOrderIdempotent 封装Test账号任务RateIs订单Idempotent业务协调。
func TestAccountTaskRateIsOrderIdempotent(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 用于本次流程后续判断的client
	client := &fakeAccountTaskClient{pending: []mtop.PendingRateOrder{{TradeID: "order-1"}, {TradeID: "order-2"}}}
	// center 用于本次流程后续判断的center
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	if // err 用于本次流程后续判断的err
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true,
		RateContent: "交易愉快", PolishTime: "03:00"}); err != nil {
		t.Fatal(err)
	}
	seedLocalCompletedOrders(t, store, ctx, "order-1", "order-2")
	// first、err 用于本次流程后续判断的first、err
	first, err := center.RunAccountTask(ctx, "cid", TaskAutoRate)
	if err != nil || first.Success != 2 || client.rateCalls != 2 {
		t.Fatalf("first=%+v calls=%d err=%v", first, client.rateCalls, err)
	}
	// second、err 用于本次流程后续判断的second、err
	second, err := center.RunAccountTask(ctx, "cid", TaskAutoRate)
	// 已办完的订单不再是候选（issue #96），二次扫描既不发请求也不计入候选。
	if err != nil || second.Found != 0 || second.Skipped != 0 || client.rateCalls != 2 {
		t.Fatalf("second=%+v calls=%d err=%v", second, client.rateCalls, err)
	}
}

// TestAccountTaskRatePermanentPlatformFailureStopsFutureRequests 验证平台明确返回超期不可评价后只请求一次并永久跳过该订单。
func TestAccountTaskRatePermanentPlatformFailureStopsFutureRequests(t *testing.T) {
	// store、cleanup 保存本测试使用的 SQLite 自动化存储及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是自动评价永久失败测试共用的数据库上下文。
	ctx := context.Background()
	// expiredErr 保存平台明确拒绝超过 30 天订单的业务错误。
	expiredErr := &mtop.MTopResponseError{API: "mtop.taobao.idle.rate.create", Kind: mtop.MTopErrorBusiness,
		Ret: []string{"FAIL_BIZ_BAD_REQUEST::超出30天的订单不允许评价||rate failed"}}
	// client 模拟待评价列表持续返回同一超期订单，并统计评价请求次数。
	client := &fakeAccountTaskClient{pending: []mtop.PendingRateOrder{{TradeID: "expired-order"}}, rateErr: expiredErr}
	// center 是注入平台错误替身后的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// settingsErr 保存自动评价设置写入错误。
	if settingsErr := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true,
		RateContent: "交易愉快", PolishTime: "03:00"}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	seedLocalCompletedOrders(t, store, ctx, "expired-order")
	// firstSummary、firstErr 保存首次识别永久失败后的执行结果。
	firstSummary, firstErr := center.RunAccountTask(ctx, "cid", TaskAutoRate)
	if firstErr != nil || firstSummary.Failed != 1 || client.rateCalls != 1 {
		t.Fatalf("首次超期评价结果错误: summary=%+v calls=%d err=%v", firstSummary, client.rateCalls, firstErr)
	}
	// status、message、nextRetryAt 保存永久失败运行记录的状态、原因和下一次重试时间。
	var status, message string
	// nextRetryAt 保存永久失败运行记录的下一次自动执行时间，永久失败必须保持为零。
	var nextRetryAt int64
	// queryErr 保存读取永久失败运行记录的数据库错误。
	queryErr := store.DB.QueryRowContext(ctx, `SELECT status,error_message,next_retry_at FROM account_task_runs WHERE run_key=?`,
		"rate:cid:expired-order").Scan(&status, &message, &nextRetryAt)
	if queryErr != nil {
		t.Fatal(queryErr)
	}
	if status != "failed" || !strings.HasPrefix(message, db.NoRetryErrorPrefix) || !strings.Contains(message, "超出30天的订单不允许评价") || nextRetryAt != 0 {
		t.Fatalf("永久失败运行记录错误: status=%q message=%q next_retry_at=%d", status, message, nextRetryAt)
	}
	// secondSummary、secondErr 保存后续扫描跳过永久失败订单的结果。
	secondSummary, secondErr := center.RunAccountTask(ctx, "cid", TaskAutoRate)
	// 永久失败订单不再是候选，后续扫描不再请求评价。
	if secondErr != nil || secondSummary.Found != 0 || secondSummary.Skipped != 0 || client.rateCalls != 1 {
		t.Fatalf("超期订单后续不应再次请求评价: summary=%+v calls=%d err=%v", secondSummary, client.rateCalls, secondErr)
	}
}

// TestAccountTaskRateAlreadyRatedCountsAsSuccessAndNotRateableStopsRetry 验证平台回答“已评价”时按成功收口且不再请求，
// 回答“当前订单不能评价”时与超期同等视为永久失败。
func TestAccountTaskRateAlreadyRatedCountsAsSuccessAndNotRateableStopsRetry(t *testing.T) {
	// cases 保存两种平台业务拒绝及其对运行记录与统计的期望。
	cases := []struct {
		name        string
		ret         string
		wantStatus  string
		wantSuccess int
		wantFailed  int
	}{
		{name: "already-rated", ret: "FAIL_BIZ_BAD_REQUEST::亲，您已经评价过了||rate failed", wantStatus: "success", wantSuccess: 1},
		{name: "not-rateable", ret: "FAIL_BIZ_BAD_REQUEST::当前订单不能评价||rate failed", wantStatus: "failed", wantFailed: 1},
	}
	// testCase 是当前子测试使用的平台拒绝样本。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// store、cleanup 保存本子测试使用的 SQLite 自动化存储及关闭责任。
			store, cleanup := newAutomationTestStore(t)
			defer cleanup()
			// ctx 是本子测试共用的数据库上下文。
			ctx := context.Background()
			// rejectErr 保存平台返回的业务拒绝错误。
			rejectErr := &mtop.MTopResponseError{API: "mtop.taobao.idle.rate.create", Kind: mtop.MTopErrorBusiness, Ret: []string{testCase.ret}}
			// client 模拟评价接口持续返回同一业务拒绝，并统计评价请求次数。
			client := &fakeAccountTaskClient{rateErr: rejectErr}
			// center 是注入平台错误替身后的自动化中心。
			center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
			// settingsErr 保存自动评价设置写入错误。
			if settingsErr := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true, RateContent: "交易愉快", PolishTime: "03:00"}); settingsErr != nil {
				t.Fatal(settingsErr)
			}
			seedLocalCompletedOrders(t, store, ctx, "order-x")
			// firstSummary、firstErr 保存首次执行结果。
			firstSummary, firstErr := center.RunAccountTask(ctx, "cid", TaskAutoRate)
			if firstErr != nil || firstSummary.Success != testCase.wantSuccess || firstSummary.Failed != testCase.wantFailed || client.rateCalls != 1 {
				t.Fatalf("首次结果错误: summary=%+v calls=%d err=%v", firstSummary, client.rateCalls, firstErr)
			}
			// status、message 保存运行记录状态与原因，nextRetryAt 保存下一次自动执行时间。
			var status, message string
			// nextRetryAt 保存运行记录的下一次自动执行时间，终态必须为零。
			var nextRetryAt int64
			// queryErr 保存读取运行记录的数据库错误。
			if queryErr := store.DB.QueryRowContext(ctx, `SELECT status,error_message,next_retry_at FROM account_task_runs WHERE run_key=?`, "rate:cid:order-x").Scan(&status, &message, &nextRetryAt); queryErr != nil {
				t.Fatal(queryErr)
			}
			if status != testCase.wantStatus || nextRetryAt != 0 {
				t.Fatalf("运行记录错误: status=%q message=%q next_retry_at=%d", status, message, nextRetryAt)
			}
			if testCase.wantFailed == 1 && !strings.HasPrefix(message, db.NoRetryErrorPrefix) {
				t.Fatalf("不能评价应带永久失败前缀: %q", message)
			}
			// secondSummary、secondErr 保存后续扫描结果；终态订单不应再次请求平台。
			secondSummary, secondErr := center.RunAccountTask(ctx, "cid", TaskAutoRate)
			if secondErr != nil || client.rateCalls != 1 {
				t.Fatalf("终态后不应再次请求评价: summary=%+v calls=%d err=%v", secondSummary, client.rateCalls, secondErr)
			}
		})
	}
}

// TestScanAccountTasksRunsEnabledRateConfiguration 验证账号任务扫描器发现启用配置后执行自动评价。
func TestScanAccountTasksRunsEnabledRateConfiguration(t *testing.T) {
	// store、cleanup 保存本测试使用的 SQLite 自动化存储及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本测试扫描和任务执行共用的上下文。
	ctx := context.Background()
	// client 保存扫描器使用的本地账号任务平台替身。
	client := &fakeAccountTaskClient{pending: []mtop.PendingRateOrder{{TradeID: "scan-order"}}}
	// logs 捕获扫描器的脱敏完成日志，验证下一轮成功状态可被观察。
	var logs bytes.Buffer
	// center 保存注入账号任务平台替身的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}},
		slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), CenterDependencies{AccountTaskClient: client})
	// settings 保存应被扫描器发现的启用账号任务配置。
	settings := db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true, RateContent: "交易愉快", PolishTime: "03:00"}
	// saveErr 保存账号任务配置写入错误。
	if saveErr := store.AccountTasks.Upsert(ctx, settings); saveErr != nil {
		t.Fatal(saveErr)
	}
	seedLocalCompletedOrders(t, store, ctx, "scan-order")
	center.scanAccountTasks(ctx)
	if client.pendingCalls != 0 || client.rateCalls != 1 {
		t.Fatalf("扫描器不应扫描平台待评价列表 pending=%d rate=%d", client.pendingCalls, client.rateCalls)
	}
	if !strings.Contains(logs.String(), "自动评价扫描完成") || !strings.Contains(logs.String(), "success=1") {
		t.Fatalf("缺少自动评价完成日志: %s", logs.String())
	}
	// emptyCoordinator 保存未装配客户端时应安全返回的扫描器。
	emptyCoordinator := &accountTaskCoordinator{client: func() AccountTaskClient { return nil }}
	emptyCoordinator.scanAccountTasks(ctx)
}

// TestAccountTaskRateFinishFailureQuarantinesExternalSuccess 验证评价动作已成功但运行结果写入失败时会隔离记录，避免下一轮重复评价。
func TestAccountTaskRateFinishFailureQuarantinesExternalSuccess(t *testing.T) {
	// store 是当前测试使用的 SQLite 自动化存储。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试数据库操作共用的上下文。
	ctx := context.Background()
	// triggerErr 表示故意阻止 success 状态写入的 SQLite 触发器创建错误。
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER reject_account_task_success
		BEFORE UPDATE OF status ON account_task_runs
		WHEN NEW.status='success'
		BEGIN SELECT RAISE(ABORT, 'forced account task finish failure'); END`); triggerErr != nil {
		t.Fatal(triggerErr)
	}
	// client 记录远端评价调用次数，验证本地状态异常不会触发同一轮的重复外部动作。
	client := &fakeAccountTaskClient{pending: []mtop.PendingRateOrder{{TradeID: "order-finish-failure"}}}
	// center 是待验证账号任务结果隔离逻辑的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// settingsErr 表示写入自动评价设置时的数据库错误。
	if settingsErr := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true,
		RateContent: "交易愉快", PolishTime: "03:00"}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	seedLocalCompletedOrders(t, store, ctx, "order-finish-failure")
	// runErr 保存外部动作成功但本地运行结果收口失败后的人工核对错误。
	_, runErr := center.RunAccountTask(ctx, "cid", TaskAutoRate)
	if !errors.Is(runErr, errAutomationNeedsReview) || !strings.Contains(runErr.Error(), "保存账号任务运行结果失败") {
		t.Fatalf("运行结果写入失败应返回人工核对错误，err=%v", runErr)
	}
	if client.rateCalls != 1 {
		t.Fatalf("外部评价动作应只执行一次，calls=%d", client.rateCalls)
	}
	// status、successCount、message 保存隔离后的任务状态、已完成动作数和人工核对原因。
	var status, message string
	// successCount 保存已确认完成的评价动作数量。
	var successCount int
	// queryErr 表示读取隔离后任务状态时的数据库错误。
	queryErr := store.DB.QueryRowContext(ctx, `SELECT status,success_count,error_message FROM account_task_runs WHERE run_key=?`,
		"rate:cid:order-finish-failure").Scan(&status, &successCount, &message)
	if queryErr != nil {
		t.Fatal(queryErr)
	}
	if status != "needs_review" || successCount != 1 || !strings.Contains(message, "禁止自动重放") {
		t.Fatalf("任务未正确隔离: status=%q success=%d message=%q", status, successCount, message)
	}
}

// TestAccountTaskRateFinishAndQuarantineFailureJoinsErrors 验证运行结果和人工核对状态均无法落库时不会吞掉任一错误。
func TestAccountTaskRateFinishAndQuarantineFailureJoinsErrors(t *testing.T) {
	// store 是当前测试使用的 SQLite 自动化存储。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试数据库操作共用的上下文。
	ctx := context.Background()
	// triggerErr 表示故意阻止 success 与 needs_review 状态写入的 SQLite 触发器创建错误。
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER reject_account_task_result_states
		BEFORE UPDATE OF status ON account_task_runs
		WHEN NEW.status IN ('success','needs_review')
		BEGIN SELECT RAISE(ABORT, 'forced account task result failure'); END`); triggerErr != nil {
		t.Fatal(triggerErr)
	}
	// client 记录已经成功执行的远端评价动作。
	client := &fakeAccountTaskClient{pending: []mtop.PendingRateOrder{{TradeID: "order-double-failure"}}}
	// center 是待验证双重落库错误传播逻辑的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// settingsErr 表示写入自动评价设置时的数据库错误。
	if settingsErr := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true,
		RateContent: "交易愉快", PolishTime: "03:00"}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	seedLocalCompletedOrders(t, store, ctx, "order-double-failure")
	// runErr 保存结果写入和隔离写入均失败后的组合错误。
	_, runErr := center.RunAccountTask(ctx, "cid", TaskAutoRate)
	if !errors.Is(runErr, errAutomationNeedsReview) || !strings.Contains(runErr.Error(), "保存账号任务运行结果失败") ||
		!strings.Contains(runErr.Error(), "保存账号任务人工核对状态失败") {
		t.Fatalf("双重落库失败应返回完整错误链，err=%v", runErr)
	}
	if client.rateCalls != 1 {
		t.Fatalf("外部评价动作应只执行一次，calls=%d", client.rateCalls)
	}
}

// TestAccountTaskRateCancellationKeepsSuccessAndBlocksRetry 验证外部评价成功后请求取消仍如实保存成功结果，并阻止重复评价。
func TestAccountTaskRateCancellationKeepsSuccessAndBlocksRetry(t *testing.T) {
	// store 是当前测试使用的 SQLite 自动化存储。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// setupCtx 是测试设置写入共用的数据库上下文。
	setupCtx := context.Background()
	// settingsErr 表示写入自动评价设置时的数据库错误。
	if settingsErr := store.AccountTasks.Upsert(setupCtx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true,
		RateContent: "交易愉快", PolishTime: "03:00"}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	seedLocalCompletedOrders(t, store, setupCtx, "order-cancelled")
	// requestCtx、cancel 模拟外部动作完成后被上层请求取消的生命周期。
	requestCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// client 在评价动作返回成功前取消 requestCtx，并保留调用次数用于重试断言。
	client := &cancelingAccountTaskClient{
		fakeAccountTaskClient: &fakeAccountTaskClient{pending: []mtop.PendingRateOrder{{TradeID: "order-cancelled"}}},
		cancel:                cancel,
	}
	// center 是待验证取消后补偿收口逻辑的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// runErr 保存外部评价已完成但调用方取消后的执行错误，结果应正常落库。
	_, runErr := center.RunAccountTask(requestCtx, "cid", TaskAutoRate)
	if runErr != nil {
		t.Fatalf("取消后仍应保存外部成功结果，err=%v", runErr)
	}
	if client.rateCalls != 1 {
		t.Fatalf("首次外部评价调用次数=%d want 1", client.rateCalls)
	}
	// status、successCount 保存补偿收口后的任务状态和已确认成功数量。
	var status string
	// successCount 保存数据库记录的外部评价成功数，用于确认取消请求未抹掉已经完成的动作结果。
	var successCount int
	// queryErr 表示读取补偿状态时的数据库错误。
	queryErr := store.DB.QueryRowContext(context.Background(), `SELECT status,success_count FROM account_task_runs WHERE run_key=?`,
		"rate:cid:order-cancelled").Scan(&status, &successCount)
	if queryErr != nil {
		t.Fatal(queryErr)
	}
	if status != "success" || successCount != 1 {
		t.Fatalf("取消后任务状态错误: status=%q success=%d", status, successCount)
	}
	// retrySummary、retryErr 保存新请求尝试重跑时的结果，确认已成功的评价不会被自动重放。
	retrySummary, retryErr := center.RunAccountTask(context.Background(), "cid", TaskAutoRate)
	// 已评价订单不再是候选，不会被自动重放。
	if retryErr != nil || retrySummary.Found != 0 || retrySummary.Skipped != 0 || client.rateCalls != 1 {
		t.Fatalf("已成功的评价不应自动重试: summary=%+v calls=%d err=%v", retrySummary, client.rateCalls, retryErr)
	}
}

// TestAccountTaskPolishMarkFailureQuarantinesExternalSuccess 验证商品擦亮成功但日期索引写入失败时会隔离运行记录。
func TestAccountTaskPolishMarkFailureQuarantinesExternalSuccess(t *testing.T) {
	// store 是当前测试使用的 SQLite 自动化存储。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试数据库操作共用的上下文。
	ctx := context.Background()
	// settingsErr 表示写入擦亮设置时的数据库错误。
	if settingsErr := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoPolishEnabled: true,
		RateContent: "交易愉快", PolishTime: "00:00"}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	// triggerErr 表示故意阻止擦亮日期索引写入的 SQLite 触发器创建错误。
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER reject_account_task_polish_mark
		BEFORE UPDATE OF last_polish_date ON account_task_settings
		WHEN NEW.last_polish_date <> ''
		BEGIN SELECT RAISE(ABORT, 'forced account task polish mark failure'); END`); triggerErr != nil {
		t.Fatal(triggerErr)
	}
	// client 记录远端擦亮调用次数，验证本地状态异常不会导致同一轮重复执行。
	client := &fakeAccountTaskClient{}
	// center 是待验证擦亮结果隔离逻辑的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// runErr 保存外部擦亮成功但日期索引收口失败后的人工核对错误。
	_, runErr := center.RunAccountTask(ctx, "cid", TaskAutoPolish)
	if !errors.Is(runErr, errAutomationNeedsReview) || !strings.Contains(runErr.Error(), "保存商品擦亮日期") {
		t.Fatalf("擦亮日期写入失败应返回人工核对错误，err=%v", runErr)
	}
	if client.polishCalls != 1 {
		t.Fatalf("外部擦亮动作应只执行一次，calls=%d", client.polishCalls)
	}
	// status 保存被隔离的擦亮运行状态。
	var status string
	// queryErr 表示读取隔离后擦亮运行状态时的数据库错误。
	queryErr := store.DB.QueryRowContext(ctx, `SELECT status FROM account_task_runs WHERE run_key LIKE 'polish:cid:%'`).Scan(&status)
	if queryErr != nil {
		t.Fatal(queryErr)
	}
	if status != "needs_review" {
		t.Fatalf("擦亮日期写入失败后应隔离任务，status=%q", status)
	}
}

// TestAccountTaskSessionExpiredRecoversOnceAndBlocksFurtherAPIRequests 封装Test账号任务会话ExpiredRecoversOnceAndBlocksFurtherAPI请求列表业务协调。
func TestAccountTaskSessionExpiredRecoversOnceAndBlocksFurtherAPIRequests(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// sessionErr 用于本次流程后续判断的会话Err
	sessionErr := &mtop.SessionExpiredError{API: "自动评价接口", Ret: []string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}}
	// client 用于本次流程后续判断的client
	client := &fakeAccountTaskClient{rateErr: sessionErr}
	// recoverer 用于本次流程后续判断的recoverer
	recoverer := &fakeCredentialRecoverer{store: store, fail: true}
	// center 用于本次流程后续判断的center
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{
		AccountTaskClient:  client,
		OrderDetailFetcher: recoverer,
	})
	if // err 用于本次流程后续判断的err
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true,
		RateContent: "交易愉快", PolishTime: "03:00"}); err != nil {
		t.Fatal(err)
	}
	seedLocalCompletedOrders(t, store, ctx, "session-order")

	if // err 用于本次流程后续判断的err
	_, err := center.RunAccountTask(ctx, "cid", TaskAutoRate); err == nil || !mtop.IsSessionExpiredErr(err) {
		t.Fatalf("首次 session 失效应触发续期并返回原始分类错误: %v", err)
	}
	if client.rateCalls != 1 || recoverer.calls != 1 {
		t.Fatalf("first calls: rate=%d recover=%d want 1/1", client.rateCalls, recoverer.calls)
	}
	if // err 用于本次流程后续判断的err
	_, err := center.RunAccountTask(ctx, "cid", TaskAutoRate); err == nil || !strings.Contains(err.Error(), "已停止自动化 API 请求") {
		t.Fatalf("未更新凭证时应保持阻断: %v", err)
	}
	if client.rateCalls != 1 || recoverer.calls != 1 {
		t.Fatalf("blocked run must not call API/recovery again: rate=%d recover=%d", client.rateCalls, recoverer.calls)
	}

	if // err 用于本次流程后续判断的err
	err := store.Cookies.UpdateValueExisting(ctx, "cid", "unb=1; _m_h5_tk=fresh_1; renewed=1"); err != nil {
		t.Fatal(err)
	}
	client.rateErr = nil
	if // err 用于本次流程后续判断的err
	_, err := center.RunAccountTask(ctx, "cid", TaskAutoRate); err != nil {
		t.Fatalf("凭证变化后应自动解除阻断: %v", err)
	}
	if client.rateCalls != 1 {
		t.Fatalf("凭证变化后失败订单仍在冷却期，不应再次评价 rate=%d", client.rateCalls)
	}
}

// TestAccountTaskStopsRemainingOrdersOnSessionExpired 封装Test账号任务StopsRemaining订单列表On会话Expired业务协调。
func TestAccountTaskStopsRemainingOrdersOnSessionExpired(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// sessionErr 用于本次流程后续判断的会话Err
	sessionErr := &mtop.SessionExpiredError{API: "评价接口", Ret: []string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}}
	// client 用于本次流程后续判断的client
	client := &fakeAccountTaskClient{
		pending: []mtop.PendingRateOrder{{TradeID: "order-1"}, {TradeID: "order-2"}},
		rateErr: sessionErr,
	}
	// recoverer 用于本次流程后续判断的recoverer
	recoverer := &fakeCredentialRecoverer{store: store, fail: true}
	// center 用于本次流程后续判断的center
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{
		AccountTaskClient:  client,
		OrderDetailFetcher: recoverer,
	})
	if // err 用于本次流程后续判断的err
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true,
		RateContent: "交易愉快", PolishTime: "03:00"}); err != nil {
		t.Fatal(err)
	}
	seedLocalCompletedOrders(t, store, ctx, "order-1", "order-2")

	if // err 用于本次流程后续判断的err
	_, err := center.RunAccountTask(ctx, "cid", TaskAutoRate); err == nil {
		t.Fatal("session expiry must be returned")
	}
	if client.rateCalls != 1 || recoverer.calls != 1 {
		t.Fatalf("remaining orders must stop immediately: rate=%d recover=%d", client.rateCalls, recoverer.calls)
	}
}

// TestAccountTaskStopsRemainingOrdersOnMTopTokenExpired 验证 Token 内部刷新耗尽后停止当前批次，但不恢复账号；t 管理本地 SQLite。
func TestAccountTaskStopsRemainingOrdersOnMTopTokenExpired(t *testing.T) {
	// store、cleanup 用于 Token 失效恢复测试的 SQLite 存储及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 用于任务与凭证恢复调用共用的上下文。
	ctx := context.Background()
	// tokenErr 模拟业务请求经过自身 Token 重试后仍无法恢复的错误。
	tokenErr := &mtop.MTopResponseError{API: "评价接口", Kind: mtop.MTopErrorTokenExpired, HTTPStatus: 200}
	// client 预置两个订单，确认第一个 Token 失效后不会继续消费第二个订单。
	client := &fakeAccountTaskClient{
		pending: []mtop.PendingRateOrder{{TradeID: "order-1"}, {TradeID: "order-2"}},
		rateErr: tokenErr,
	}
	// recoverer 记录 Token 失效后触发的统一凭证恢复。
	recoverer := &fakeCredentialRecoverer{store: store}
	// center 注入任务客户端和凭证恢复器。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{
		AccountTaskClient:  client,
		OrderDetailFetcher: recoverer,
	})
	// err 表示写入自动评价任务配置时的数据库错误。
	if err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true, RateContent: "交易愉快", PolishTime: "03:00"}); err != nil {
		t.Fatal(err)
	}
	seedLocalCompletedOrders(t, store, ctx, "order-1", "order-2")
	// err 表示运行自动评价任务后保留的凭证失效错误。
	if _, err := center.RunAccountTask(ctx, "cid", TaskAutoRate); err == nil || !mtop.IsMTopTokenExpiredErr(err) {
		t.Fatalf("Token 失效应返回原始分类错误: %v", err)
	}
	if client.rateCalls != 1 || recoverer.calls != 0 {
		t.Fatalf("Token 失效后必须停止剩余订单且不得恢复账号: rate=%d recover=%d", client.rateCalls, recoverer.calls)
	}
}

// TestAccountTaskStopsRemainingOrdersOnRiskVerification 验证一次评价动作触发风控后，当前本地批次不会继续请求其他订单。
func TestAccountTaskStopsRemainingOrdersOnRiskVerification(t *testing.T) {
	// store、cleanup 保存风控停止测试使用的 SQLite 存储及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本轮本地订单事实和自动评价任务共用的上下文。
	ctx := context.Background()
	// riskErr 模拟平台在评价动作时要求安全验证，而非可立即刷新的普通 Token 失效。
	riskErr := &mtop.RiskVerificationError{API: "评价接口", Ret: []string{"FAIL_SYS_USER_VALIDATE::RGV587_ERROR"}}
	// client 返回风控错误，并保留调用次数以确认第二个订单未触达平台。
	client := &fakeAccountTaskClient{rateErr: riskErr}
	// recoverer 记录统一凭证恢复调用次数；风控不允许触发该恢复路径。
	recoverer := &fakeCredentialRecoverer{store: store}
	// center 注入评价客户端和凭证恢复器。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{
		AccountTaskClient:  client,
		OrderDetailFetcher: recoverer,
	})
	// settingsErr 保存自动评价任务配置写入错误。
	settingsErr := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoRateEnabled: true, RateContent: "交易愉快", PolishTime: "03:00"})
	if settingsErr != nil {
		t.Fatal(settingsErr)
	}
	seedLocalCompletedOrders(t, store, ctx, "risk-order-1", "risk-order-2")
	// summary、runErr 保存风控动作后的任务统计和原始错误。
	summary, runErr := center.RunAccountTask(ctx, "cid", TaskAutoRate)
	if !mtop.IsRiskVerificationErr(runErr) || summary.Failed != 1 {
		t.Fatalf("风控结果应保留分类且记录首单失败: summary=%+v err=%v", summary, runErr)
	}
	if client.rateCalls != 1 || recoverer.calls != 0 {
		t.Fatalf("风控后不得继续评价或续期: rate=%d recover=%d", client.rateCalls, recoverer.calls)
	}
}

// TestAccountTaskPolishRunsOncePerBeijingDay 封装Test账号任务Polish运行记录OncePerBeijingDay业务协调。
func TestAccountTaskPolishRunsOncePerBeijingDay(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 用于本次流程后续判断的client
	client := &fakeAccountTaskClient{}
	// center 用于本次流程后续判断的center
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	if // err 用于本次流程后续判断的err
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoPolishEnabled: true,
		RateContent: "交易愉快", PolishTime: "00:00"}); err != nil {
		t.Fatal(err)
	}
	// first、err 用于本次流程后续判断的first、err
	first, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish)
	if err != nil || first.Success != 1 || first.Message != polishDoneMessage || client.polishCalls != 1 {
		t.Fatalf("first=%+v calls=%d err=%v", first, client.polishCalls, err)
	}
	if client.stateCalls != 2 || !reflect.DeepEqual(client.doTasks, []bool{true}) {
		t.Fatalf("state=%d doTask=%v", client.stateCalls, client.doTasks)
	}
	// second、err 用于本次流程后续判断的second、err
	second, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish)
	if err != nil || second.Skipped != 1 || client.polishCalls != 1 {
		t.Fatalf("second=%+v calls=%d err=%v", second, client.polishCalls, err)
	}
	// settings、err 用于本次流程后续判断的settings、err
	settings, err := store.AccountTasks.Get(ctx, "cid")
	if err != nil || settings.LastPolishDate != beijingNow().Format("2006-01-02") {
		t.Fatalf("settings=%+v err=%v", settings, err)
	}
}

// TestManualPolishReportsItemFailures 封装TestManualPolishReports商品Failures业务协调。
func TestManualPolishReportsItemFailures(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 用于本次流程后续判断的client
	client := &fakeAccountTaskClient{polishErr: errors.New("polish failed")}
	// center 用于本次流程后续判断的center
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	if // err 用于本次流程后续判断的err
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoPolishEnabled: true,
		RateContent: "交易愉快", PolishTime: "00:00"}); err != nil {
		t.Fatal(err)
	}
	// summary、err 用于本次流程后续判断的summary、err
	summary, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish)
	if err == nil || summary.Failed != 1 || summary.Success != 0 {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
}

// TestPolishStopsOnRiskVerification 验证擦亮遇到风控后立即停止，不再请求状态接口。
func TestPolishStopsOnRiskVerification(t *testing.T) {
	// store、cleanup 保存测试使用的 SQLite 存储及其释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// riskErr 模拟平台在擦亮时要求安全验证。
	riskErr := &mtop.RiskVerificationError{API: "擦亮接口", Ret: []string{"FAIL_SYS_USER_VALIDATE::RGV587_ERROR"}}
	// client 返回风控错误并统计擦亮调用次数。
	client := &fakeAccountTaskClient{polishErr: riskErr}
	// center 注入擦亮客户端。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// ctx 是任务共用的上下文。
	ctx := context.Background()
	// settingsErr 保存擦亮任务配置写入错误。
	settingsErr := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoPolishEnabled: true,
		RateContent: "交易愉快", PolishTime: "00:00"})
	if settingsErr != nil {
		t.Fatal(settingsErr)
	}
	// summary、err 保存风控后的任务统计与原始错误。
	summary, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish)
	if !mtop.IsRiskVerificationErr(err) || summary.Failed != 1 || client.polishCalls != 1 || client.stateCalls != 1 {
		t.Fatalf("风控后必须停止: summary=%+v calls=%d err=%v", summary, client.polishCalls, err)
	}
}

// TestManualPolishCanRetryImmediatelyAfterFailure 封装TestManualPolishCan重试ImmediatelyAfterFailure业务协调。
func TestManualPolishCanRetryImmediatelyAfterFailure(t *testing.T) {
	// store、cleanup 用于本次流程后续判断的store、cleanup
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 用于本次流程后续判断的client
	client := &fakeAccountTaskClient{stateErr: errors.New("upstream 502")}
	// center 用于本次流程后续判断的center
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	if // err 用于本次流程后续判断的err
	err := store.AccountTasks.Upsert(ctx, db.AccountTaskSettings{CookieID: "cid", AutoPolishEnabled: true,
		RateContent: "交易愉快", PolishTime: "00:00"}); err != nil {
		t.Fatal(err)
	}
	if // err 用于本次流程后续判断的err
	_, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish); err == nil {
		t.Fatal("first polish should expose the upstream failure")
	}
	client.stateErr = nil
	// second、err 用于本次流程后续判断的second、err
	second, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish)
	if err != nil || second.Success != 1 || second.Skipped != 0 || client.polishCalls != 1 {
		t.Fatalf("manual retry=%+v calls=%d err=%v", second, client.polishCalls, err)
	}
	// third、err 用于本次流程后续判断的third、err
	third, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish)
	if err != nil || third.Skipped != 1 || client.polishCalls != 1 {
		t.Fatalf("successful day must remain idempotent: summary=%+v calls=%d err=%v", third, client.polishCalls, err)
	}
}

// TestPolishDueHonorsConfiguredTimeAndDate 封装TestPolishDueHonorsConfigured时间And日期业务协调。
func TestPolishDueHonorsConfiguredTimeAndDate(t *testing.T) {
	// now 用于本次流程后续判断的now
	now := beijingNow()
	// settings 用于本次流程后续判断的设置
	settings := db.AccountTaskSettings{PolishTime: now.Add(2 * time.Hour).Format("15:04")}
	if polishDue(settings, now) && now.Hour() < 22 {
		t.Fatal("task must not run before configured time")
	}
	settings.PolishTime = "00:00"
	if !polishDue(settings, now) {
		t.Fatal("task should be due after midnight")
	}
	settings.LastPolishDate = now.Format("2006-01-02")
	if polishDue(settings, now) {
		t.Fatal("task must not run twice on the same Beijing date")
	}
}
