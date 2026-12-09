package automation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// flowerTestSettings 是只开启自动求小红花的账号任务配置。
var flowerTestSettings = db.AccountTaskSettings{CookieID: "cid", AutoFlowerEnabled: true, RateContent: "交易愉快", PolishTime: "03:00"}

// newFlowerTestCenter 构造注入求花平台替身的自动化中心，并写入只开启求花的账号任务配置。
// 返回中心、存储、平台替身和上下文；cleanup 由 t.Cleanup 负责。
func newFlowerTestCenter(t *testing.T, client *fakeAccountTaskClient) (*Center, *db.Store, context.Context) {
	t.Helper()
	// store、cleanup 保存本测试使用的 SQLite 自动化存储及关闭责任。
	store, cleanup := newAutomationTestStore(t)
	t.Cleanup(cleanup)
	// ctx 是本测试数据库读写和任务执行共用的上下文。
	ctx := context.Background()
	// center 是注入求花平台替身后的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
	// settingsErr 保存求花配置写入错误。
	if settingsErr := store.AccountTasks.Upsert(ctx, flowerTestSettings); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	return center, store, ctx
}

// flowerRunState 读取订单求花运行记录的状态、原因和下一次重试时间。
func flowerRunState(t *testing.T, store *db.Store, ctx context.Context, orderID string) (string, string, int64) {
	t.Helper()
	// status、message 是运行记录的状态与原因。
	var status, message string
	// nextRetryAt 是运行记录下一次自动执行的 Unix 秒时间。
	var nextRetryAt int64
	// queryErr 保存读取运行记录的数据库错误。
	if queryErr := store.DB.QueryRowContext(ctx, `SELECT status,error_message,next_retry_at FROM account_task_runs WHERE run_key=?`,
		"flower:cid:"+orderID).Scan(&status, &message, &nextRetryAt); queryErr != nil {
		t.Fatalf("读取求花运行记录 %q: %v", orderID, queryErr)
	}
	return status, message, nextRetryAt
}

// TestAutoFlowerRequestsOncePerCompletedOrder 验证确认收货订单各求花一次，再次执行不重复请求，且评价开关关闭时不调用评价接口。
func TestAutoFlowerRequestsOncePerCompletedOrder(t *testing.T) {
	// client 记录求花请求，默认全部成功。
	client := &fakeAccountTaskClient{}
	// center、store、ctx 是只开启求花的测试环境。
	center, store, ctx := newFlowerTestCenter(t, client)
	seedLocalCompletedOrders(t, store, ctx, "order-1", "order-2")

	// first、firstErr 保存首次手动执行结果。
	first, firstErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if firstErr != nil || first.TaskType != TaskAutoFlower || first.Found != 2 || first.Success != 2 || client.flowerCalls != 2 || client.rateCalls != 0 {
		t.Fatalf("首次求花结果错误: summary=%+v flower=%d rate=%d err=%v", first, client.flowerCalls, client.rateCalls, firstErr)
	}
	// status 是求花成功后的运行记录状态。
	if status, _, _ := flowerRunState(t, store, ctx, "order-1"); status != "success" {
		t.Fatalf("求花成功应记录 success: %q", status)
	}
	// second、secondErr 保存再次执行结果；已求花订单不再是候选。
	second, secondErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if secondErr != nil || second.Found != 0 || client.flowerCalls != 2 {
		t.Fatalf("已求花订单不应再次请求: summary=%+v flower=%d err=%v", second, client.flowerCalls, secondErr)
	}
}

// TestAutoFlowerBusinessRejectionRetriesWithBackoff 验证平台业务拒绝（可能只是确认收货后订单状态尚未同步）不按永久失败收口：
// 记录为可重试失败并按 1 小时退避，冷却期内不再请求，且不阻断同批其他订单。
func TestAutoFlowerBusinessRejectionRetriesWithBackoff(t *testing.T) {
	// rejectErr 是平台明确的求花业务拒绝。
	rejectErr := &mtop.MTopResponseError{API: "mtop.taobao.idlemessage.red.flower", Kind: mtop.MTopErrorBusiness,
		Ret: []string{"FAIL_BIZ_BAD_REQUEST::当前订单不能求小红花"}}
	// client 对 rejected 订单返回业务拒绝，其余订单成功。
	client := &fakeAccountTaskClient{flowerErrs: map[string]error{"rejected": rejectErr}}
	// center、store、ctx 是只开启求花的测试环境。
	center, store, ctx := newFlowerTestCenter(t, client)
	seedLocalCompletedOrders(t, store, ctx, "rejected", "accepted")

	// summary、runErr 保存执行结果；业务拒绝不应中止批次。
	summary, runErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if runErr != nil || summary.Failed != 1 || summary.Success != 1 || client.flowerCalls != 2 {
		t.Fatalf("业务拒绝不应中止批次: summary=%+v flower=%d err=%v", summary, client.flowerCalls, runErr)
	}
	// status、message、nextRetryAt 是被拒绝订单的运行记录。
	status, message, nextRetryAt := flowerRunState(t, store, ctx, "rejected")
	// minRetryAt 是 1 小时退避的最早时间（留出 1 分钟执行误差）。
	minRetryAt := time.Now().UTC().Add(autoFlowerRejectedRetryDelay - time.Minute).Unix()
	if status != "failed" || strings.HasPrefix(message, db.NoRetryErrorPrefix) || nextRetryAt < minRetryAt {
		t.Fatalf("业务拒绝应为可重试失败并按长退避延后: status=%q message=%q next=%d", status, message, nextRetryAt)
	}
	// again、againErr 保存冷却期内再次执行的结果；不得再次请求。
	again, againErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if againErr != nil || again.Found != 0 || client.flowerCalls != 2 {
		t.Fatalf("冷却期内不应再次请求: summary=%+v flower=%d err=%v", again, client.flowerCalls, againErr)
	}
	// 冷却到期后（模拟把下一次重试时间拨到过去），订单重新成为候选，平台已同步后求花成功。
	if _, expireErr := store.DB.ExecContext(ctx, `UPDATE account_task_runs SET next_retry_at=1 WHERE run_key=?`, "flower:cid:rejected"); expireErr != nil { // expireErr 是拨回重试时间的写入错误。
		t.Fatal(expireErr)
	}
	delete(client.flowerErrs, "rejected")
	// retried、retriedErr 保存冷却到期后的重试结果。
	retried, retriedErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if retriedErr != nil || retried.Success != 1 || client.flowerCalls != 3 {
		t.Fatalf("冷却到期后应重试成功: summary=%+v flower=%d err=%v", retried, client.flowerCalls, retriedErr)
	}
}

// TestAutoFlowerUncertainOutcomeIsNotRetried 验证网络中断等结果不确定的失败（平台可能已发出卡片）按永久失败收口：
// 不再自动重试以免重复打扰买家，且不阻断同批其他订单。
func TestAutoFlowerUncertainOutcomeIsNotRetried(t *testing.T) {
	// client 对 flaky 订单返回网络错误。
	client := &fakeAccountTaskClient{flowerErrs: map[string]error{"flaky": errors.New("连接被重置")}}
	// center、store、ctx 是只开启求花的测试环境。
	center, store, ctx := newFlowerTestCenter(t, client)
	seedLocalCompletedOrders(t, store, ctx, "flaky", "steady")

	// summary、runErr 保存执行结果。
	summary, runErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if runErr != nil || summary.Failed != 1 || summary.Success != 1 || client.flowerCalls != 2 {
		t.Fatalf("结果不确定的失败不应中止批次: summary=%+v flower=%d err=%v", summary, client.flowerCalls, runErr)
	}
	// status、message、nextRetryAt 是结果不确定订单的运行记录。
	status, message, nextRetryAt := flowerRunState(t, store, ctx, "flaky")
	if status != "failed" || !strings.HasPrefix(message, db.NoRetryErrorPrefix) || nextRetryAt != 0 {
		t.Fatalf("结果不确定应永久失败不再重试: status=%q message=%q next=%d", status, message, nextRetryAt)
	}
	// again、againErr 保存再次执行结果；不得再次请求该订单。
	again, againErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if againErr != nil || again.Found != 0 || client.flowerCalls != 2 {
		t.Fatalf("结果不确定的订单不应再次请求: summary=%+v flower=%d err=%v", again, client.flowerCalls, againErr)
	}
}

// TestAutoFlowerSecondRejectionStopsRetrying 验证业务拒绝最多重试一次：第二次仍被拒绝后订单不再成为候选，单单最多 2 次请求。
func TestAutoFlowerSecondRejectionStopsRetrying(t *testing.T) {
	// rejectErr 是平台持续返回的求花业务拒绝（例如卖家已手动求过）。
	rejectErr := &mtop.MTopResponseError{API: "mtop.taobao.idlemessage.red.flower", Kind: mtop.MTopErrorBusiness, Ret: []string{"FAIL_BIZ_BAD_REQUEST::已求过"}}
	// client 对该订单持续返回业务拒绝。
	client := &fakeAccountTaskClient{flowerErrs: map[string]error{"asked": rejectErr}}
	// center、store、ctx 是只开启求花的测试环境。
	center, store, ctx := newFlowerTestCenter(t, client)
	seedLocalCompletedOrders(t, store, ctx, "asked")
	// expire 把运行的下一次重试时间拨到过去，模拟 1 小时冷却结束。
	expire := func() {
		t.Helper()
		if _, err := store.DB.ExecContext(ctx, `UPDATE account_task_runs SET next_retry_at=1 WHERE run_key=?`, "flower:cid:asked"); err != nil { // err 是拨回重试时间的写入错误。
			t.Fatal(err)
		}
	}
	// round 是当前执行轮次。
	for round := 1; round <= 3; round++ {
		if _, err := center.RunAccountTask(ctx, "cid", TaskAutoFlower); err != nil { // err 是本轮执行错误。
			t.Fatalf("第 %d 轮执行错误: %v", round, err)
		}
		expire()
	}
	if client.flowerCalls != 2 {
		t.Fatalf("业务拒绝最多重试一次（共 2 次请求），实际 %d 次", client.flowerCalls)
	}
	// message 是最终运行记录原因，必须保留业务拒绝前缀以便排查。
	if _, message, _ := flowerRunState(t, store, ctx, "asked"); !strings.HasPrefix(message, db.FlowerRejectedPrefix) {
		t.Fatalf("业务拒绝原因应带前缀: %q", message)
	}
}

// TestFlowerFailurePlanClassifiesOutcomes 验证求花失败分类：凭证/风控 10 分钟重试、业务拒绝 1 小时重试并带前缀、其余结果不确定永久失败。
func TestFlowerFailurePlanClassifiesOutcomes(t *testing.T) {
	// now 是固定当前时间。
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	// cases 是失败错误到期望原因前缀与重试时间的表。
	cases := []struct {
		// name 是用例名称。
		name string
		// err 是求花失败错误。
		err error
		// wantPrefix 是期望的原因前缀，空串表示无前缀。
		wantPrefix string
		// wantRetryAt 是期望的下一次自动执行时间。
		wantRetryAt int64
	}{
		{name: "风控", err: &mtop.RiskVerificationError{API: "x"}, wantRetryAt: now.Add(10 * time.Minute).Unix()},
		{name: "会话失效", err: &mtop.MTopResponseError{Kind: mtop.MTopErrorSessionExpired}, wantRetryAt: now.Add(10 * time.Minute).Unix()},
		{name: "Token 耗尽", err: &mtop.MTopResponseError{Kind: mtop.MTopErrorTokenExpired}, wantRetryAt: now.Add(10 * time.Minute).Unix()},
		{name: "业务拒绝", err: &mtop.MTopResponseError{Kind: mtop.MTopErrorBusiness}, wantPrefix: db.FlowerRejectedPrefix, wantRetryAt: now.Add(autoFlowerRejectedRetryDelay).Unix()},
		{name: "系统错误", err: &mtop.MTopResponseError{Kind: mtop.MTopErrorSystem}, wantPrefix: db.NoRetryErrorPrefix},
		{name: "网络错误", err: errors.New("timeout"), wantPrefix: db.NoRetryErrorPrefix},
		{name: "未确认成功", err: nil, wantPrefix: db.NoRetryErrorPrefix},
	}
	// tc 是当前分类用例。
	for _, tc := range cases {
		// message、retryAt 是分类结果。
		message, retryAt := flowerFailurePlan(tc.err, "原因", now)
		if retryAt != tc.wantRetryAt || (tc.wantPrefix != "" && !strings.HasPrefix(message, tc.wantPrefix)) || (tc.wantPrefix == "" && message != "原因") {
			t.Errorf("%s: message=%q retryAt=%d want prefix %q retryAt %d", tc.name, message, retryAt, tc.wantPrefix, tc.wantRetryAt)
		}
	}
}

// TestAutoFlowerStopsBatchOnRiskAndBlocksScan 验证风控后立即中止本批次、登记账号阻断，后续调度扫描不再请求求花。
func TestAutoFlowerStopsBatchOnRiskAndBlocksScan(t *testing.T) {
	// riskErr 模拟平台在求花时要求安全验证。
	riskErr := &mtop.RiskVerificationError{API: "求小红花接口", Ret: []string{"FAIL_SYS_USER_VALIDATE::RGV587_ERROR"}}
	// client 对任意订单都返回风控错误。
	client := &fakeAccountTaskClient{flowerErrs: map[string]error{"risk-1": riskErr, "risk-2": riskErr}}
	// center、store、ctx 是只开启求花的测试环境。
	center, store, ctx := newFlowerTestCenter(t, client)
	seedLocalCompletedOrders(t, store, ctx, "risk-1", "risk-2")

	// summary、runErr 保存风控后的执行结果。
	summary, runErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if !mtop.IsRiskVerificationErr(runErr) || summary.Failed != 1 || client.flowerCalls != 1 {
		t.Fatalf("风控后应中止批次: summary=%+v flower=%d err=%v", summary, client.flowerCalls, runErr)
	}
	center.scanAccountTasks(ctx)
	if client.flowerCalls != 1 {
		t.Fatalf("风控阻断期间调度扫描不得再求花: flower=%d", client.flowerCalls)
	}
}

// TestAutoFlowerSessionAndTokenErrorsStopBatch 验证 Session 失效与 Token 刷新耗尽都会立即中止本批次，不再请求剩余订单。
func TestAutoFlowerSessionAndTokenErrorsStopBatch(t *testing.T) {
	// cases 是会中止批次的两类凭证错误。
	cases := map[string]error{
		"session": &mtop.MTopResponseError{Kind: mtop.MTopErrorSessionExpired, Ret: []string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}},
		"token":   &mtop.MTopResponseError{Kind: mtop.MTopErrorTokenExpired, Ret: []string{"FAIL_SYS_TOKEN_EXOIRED::令牌过期"}},
	}
	// name、stopErr 是当前子测试的名称和凭证错误。
	for name, stopErr := range cases {
		t.Run(name, func(t *testing.T) {
			// client 对首个订单返回凭证错误。
			client := &fakeAccountTaskClient{flowerErrs: map[string]error{"stop-1": stopErr, "stop-2": stopErr}}
			// center、store、ctx 是只开启求花的测试环境。
			center, store, ctx := newFlowerTestCenter(t, client)
			seedLocalCompletedOrders(t, store, ctx, "stop-1", "stop-2")
			// summary、runErr 保存执行结果；错误会经过账号恢复包装，只断言请求次数与失败计数。
			summary, runErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
			if runErr == nil || summary.Failed != 1 || client.flowerCalls != 1 {
				t.Fatalf("凭证错误后应中止批次: summary=%+v flower=%d err=%v", summary, client.flowerCalls, runErr)
			}
		})
	}
}

// TestAutoFlowerSkipsOrdersOutsideWindowAndCapsBatch 验证窗口外的历史订单不求花，且单轮最多处理 autoFlowerBatchLimit 单。
func TestAutoFlowerSkipsOrdersOutsideWindowAndCapsBatch(t *testing.T) {
	// client 记录求花请求的订单。
	client := &fakeAccountTaskClient{}
	// center、store、ctx 是只开启求花的测试环境。
	center, store, ctx := newFlowerTestCenter(t, client)
	// recent 是窗口内的近期订单，数量超过单轮上限。
	recent := make([]string, 0, autoFlowerBatchLimit+5)
	// index 是近期订单序号。
	for index := 0; index < autoFlowerBatchLimit+5; index++ {
		recent = append(recent, fmt.Sprintf("recent-%02d", index))
	}
	seedLocalCompletedOrders(t, store, ctx, recent...)
	seedLocalCompletedOrders(t, store, ctx, "history")
	// backdateErr 保存把历史订单确认收货时间回拨到窗口外的写入错误。
	if _, backdateErr := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`,
		time.Now().UTC().Add(-db.AutoFlowerWindow-time.Hour).Format(time.RFC3339Nano), "history"); backdateErr != nil {
		t.Fatal(backdateErr)
	}

	// first、firstErr 保存第一轮执行结果：只处理单轮上限数量。
	first, firstErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if firstErr != nil || first.Success != autoFlowerBatchLimit || client.flowerCalls != autoFlowerBatchLimit {
		t.Fatalf("单轮应只处理上限数量: summary=%+v flower=%d err=%v", first, client.flowerCalls, firstErr)
	}
	// second、secondErr 保存第二轮执行结果：处理剩余近期订单。
	second, secondErr := center.RunAccountTask(ctx, "cid", TaskAutoFlower)
	if secondErr != nil || second.Success != 5 || client.flowerCalls != autoFlowerBatchLimit+5 {
		t.Fatalf("第二轮应处理剩余近期订单: summary=%+v flower=%d err=%v", second, client.flowerCalls, secondErr)
	}
	// orderID 是已请求求花的订单。
	for _, orderID := range client.flowerOrders {
		if orderID == "history" {
			t.Fatalf("窗口外历史订单不应求花: %v", client.flowerOrders)
		}
	}
}

// TestScanAccountTasksRunsFlowerOnlyWhenEnabled 验证调度扫描：只开启求花时请求求花而不评价；关闭求花后不再请求。
func TestScanAccountTasksRunsFlowerOnlyWhenEnabled(t *testing.T) {
	// client 记录求花与评价请求。
	client := &fakeAccountTaskClient{}
	// center、store、ctx 是只开启求花的测试环境。
	center, store, ctx := newFlowerTestCenter(t, client)
	seedLocalCompletedOrders(t, store, ctx, "scan-1")
	center.scanAccountTasks(ctx)
	if client.flowerCalls != 1 || client.rateCalls != 0 || !reflect.DeepEqual(client.flowerOrders, []string{"scan-1"}) {
		t.Fatalf("只开启求花时应只求花: flower=%v rate=%d", client.flowerOrders, client.rateCalls)
	}
	// disabled 是关闭求花、开启评价的配置。
	disabled := flowerTestSettings
	disabled.AutoFlowerEnabled, disabled.AutoRateEnabled = false, true
	// saveErr 保存关闭求花配置的写入错误。
	if saveErr := store.AccountTasks.Upsert(ctx, disabled); saveErr != nil {
		t.Fatal(saveErr)
	}
	seedLocalCompletedOrders(t, store, ctx, "scan-2")
	center.scanAccountTasks(ctx)
	if client.flowerCalls != 1 {
		t.Fatalf("关闭求花后调度扫描不得再求花: flower=%v", client.flowerOrders)
	}
}

// TestAutoFlowerCoversRepositoryAndCompensationBranches 验证求花任务的候选读取、客户端缺失、抢占、Cookie 与终态写入失败分支。
func TestAutoFlowerCoversRepositoryAndCompensationBranches(t *testing.T) {
	// ctx 是本测试共用的上下文。
	ctx := context.Background()
	// nilRepository 是未装配存储的协调器。
	nilRepository := &accountTaskCoordinator{client: func() AccountTaskClient { return &accountTaskFlowClient{} }}
	// nilRepositoryErr 保存存储缺失错误。
	if _, nilRepositoryErr := nilRepository.runAutoFlower(ctx, flowerTestSettings); nilRepositoryErr == nil {
		t.Fatal("缺少存储不应成功")
	}
	// dueErr 是本地候选读取失败的底层错误。
	dueErr := errors.New("flower candidates failed")
	// dueCoordinator 保存候选读取失败的协调器。
	dueCoordinator := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{dueFlowerErr: dueErr}, &accountTaskFlowClient{})
	// dueResultErr 保存候选读取错误。
	if _, dueResultErr := dueCoordinator.runAutoFlower(ctx, flowerTestSettings); !errors.Is(dueResultErr, dueErr) {
		t.Fatalf("候选读取错误=%v", dueResultErr)
	}
	// emptySummary、emptyErr 保存无候选时的结果：不读取凭证也不请求平台。
	emptySummary, emptyErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{valueErr: errors.New("不应读取凭证")}, &accountTaskFlowClient{}).runAutoFlower(ctx, flowerTestSettings)
	if emptyErr != nil || emptySummary.Found != 0 {
		t.Fatalf("无候选时应直接成功: summary=%+v err=%v", emptySummary, emptyErr)
	}
	// nilClientErr 保存客户端缺失错误。
	if _, nilClientErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{value: "cookie", dueFlowerIDs: []string{"trade"}}, nil).runAutoFlower(ctx, flowerTestSettings); nilClientErr == nil {
		t.Fatal("缺少求花客户端不应成功")
	}
	// valueErr 是凭证读取失败的底层错误。
	valueErr := errors.New("cookie read failed")
	// valueResultErr 保存凭证读取错误。
	if _, valueResultErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{valueErr: valueErr, dueFlowerIDs: []string{"trade"}}, &accountTaskFlowClient{}).runAutoFlower(ctx, flowerTestSettings); !errors.Is(valueResultErr, valueErr) {
		t.Fatalf("凭证读取错误=%v", valueResultErr)
	}
	// claimErr 是运行记录抢占失败的底层错误。
	claimErr := errors.New("claim failed")
	// claimResultErr 保存抢占错误。
	if _, claimResultErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{value: "cookie", dueFlowerIDs: []string{"trade"}, claimErr: claimErr}, &accountTaskFlowClient{}).runAutoFlower(ctx, flowerTestSettings); !errors.Is(claimResultErr, claimErr) {
		t.Fatalf("抢占错误=%v", claimResultErr)
	}
	// skippedSummary、skippedErr 保存运行记录已被其他 worker 抢占时的结果。
	skippedSummary, skippedErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{value: "cookie", dueFlowerIDs: []string{"trade"}}, &accountTaskFlowClient{}).runAutoFlower(ctx, flowerTestSettings)
	if skippedErr != nil || skippedSummary.Skipped != 1 {
		t.Fatalf("并发跳过结果=%+v err=%v", skippedSummary, skippedErr)
	}
	// failedSummary、failedErr 保存平台返回非成功结果时的统计。
	failedSummary, failedErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{value: "cookie", dueFlowerIDs: []string{"trade"}, claimed: true},
		&accountTaskFlowClient{flowerResult: &mtop.AccountTaskResult{Success: false, Message: "平台未确认"}}).runAutoFlower(ctx, flowerTestSettings)
	if failedErr != nil || failedSummary.Failed != 1 {
		t.Fatalf("非成功结果应计为失败: summary=%+v err=%v", failedSummary, failedErr)
	}
	// finishErr 是失败终态写入失败的底层错误。
	finishErr := errors.New("finish failed")
	// failedFinishErr 保存失败终态写入错误。
	if _, failedFinishErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{value: "cookie", dueFlowerIDs: []string{"trade"}, claimed: true, finishErrors: []error{finishErr, finishErr}},
		&accountTaskFlowClient{flowerErr: errors.New("网络错误")}).runAutoFlower(ctx, flowerTestSettings); !errors.Is(failedFinishErr, finishErr) {
		t.Fatalf("失败终态写入错误=%v", failedFinishErr)
	}
	// cookieUpdateErr 是成功后 Cookie 持久化失败的底层错误。
	cookieUpdateErr := errors.New("task cookie update failed")
	// cookieResultErr 保存 Cookie 持久化失败后的隔离结果。
	if _, cookieResultErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{value: "old", dueFlowerIDs: []string{"trade"}, claimed: true, updateErr: cookieUpdateErr},
		&accountTaskFlowClient{flowerResult: &mtop.AccountTaskResult{Success: true, UpdatedCookies: "new"}}).runAutoFlower(ctx, flowerTestSettings); !errors.Is(cookieResultErr, cookieUpdateErr) {
		t.Fatalf("求花 Cookie 持久化错误=%v", cookieResultErr)
	}
	// successFinishErr 保存成功终态写入失败（含隔离写入失败）的错误。
	if _, successFinishErr := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{value: "cookie", dueFlowerIDs: []string{"trade"}, claimed: true, finishErrors: []error{finishErr, finishErr}},
		&accountTaskFlowClient{}).runAutoFlower(ctx, flowerTestSettings); !errors.Is(successFinishErr, finishErr) {
		t.Fatalf("成功终态写入错误=%v", successFinishErr)
	}
}
