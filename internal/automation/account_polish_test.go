package automation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// scriptedPolishClient 记录平台请求顺序，并可在擦亮请求上阻塞到上下文取消。
type scriptedPolishClient struct {
	// fakeAccountTaskClient 提供账号状态与其他平台响应。
	*fakeAccountTaskClient
	// mu 保护 requests。
	mu sync.Mutex
	// requests 按顺序记录 "state" 与 "polish"。
	requests []string
	// block 表示擦亮请求阻塞到上下文取消。
	block bool
	// blocked 在进入阻塞时关闭，仅使用一次。
	blocked chan struct{}
}

// record 追加一条请求记录。
func (c *scriptedPolishClient) record(request string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, request)
}

// FetchPolishState 记录状态查询。
func (c *scriptedPolishClient) FetchPolishState(ctx context.Context, cookies string) (*mtop.PolishState, error) {
	c.record("state")
	return c.fakeAccountTaskClient.FetchPolishState(ctx, cookies)
}

// PolishAccount 记录擦亮请求；block 时等待 ctx 取消并返回取消原因。
func (c *scriptedPolishClient) PolishAccount(ctx context.Context, cookies string, doTask bool) (*mtop.AccountTaskResult, error) {
	c.record("polish")
	if c.block {
		close(c.blocked)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return c.fakeAccountTaskClient.PolishAccount(ctx, cookies, doTask)
}

// calls 返回请求记录的副本。
func (c *scriptedPolishClient) calls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.requests...)
}

// newScriptedPolishClient 构造普通账号客户端，block 为 false 表示不阻塞。
func newScriptedPolishClient(block bool) *scriptedPolishClient {
	return &scriptedPolishClient{fakeAccountTaskClient: &fakeAccountTaskClient{}, block: block, blocked: make(chan struct{})}
}

// polishedCalls 是一次成功擦亮应发出的请求顺序。
var polishedCalls = []string{"state", "polish", "state"}

// newPolishCenter 构造使用 client 的自动化中心。
func newPolishCenter(store *db.Store, client AccountTaskClient) *Center {
	return NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{AccountTaskClient: client})
}

// latestRun 返回账号最近一条运行记录。
func latestRun(t *testing.T, store *db.Store) db.AccountTaskRun {
	t.Helper()
	// runs、err 是最近运行及读取错误。
	runs, err := store.AccountTasks.RecentRuns(context.Background(), "cid", 1)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	return runs[0]
}

// TestManualPolishSurvivesRequestAndResumesAfterRestart 验证页面断开不影响擦亮，服务停止不消耗重试次数，重启后自动完成且只执行一次。
func TestManualPolishSurvivesRequestAndResumesAfterRestart(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 在擦亮请求上阻塞，模拟耗时的请求。
	client := newScriptedPolishClient(true)
	// center 是首次运行的自动化中心；账号未开启每日擦亮。
	center := newPolishCenter(store, client)
	// runCtx、stop 模拟服务生命周期。
	runCtx, stop := context.WithCancel(context.Background())
	defer stop()
	// scheduler 拥有手动擦亮的后台协程。
	scheduler := NewScheduler(center)
	center.taskRunner.manualRuns.open(runCtx)
	go scheduler.Run(runCtx)
	// summary、err 是点击后立即得到的返回。
	summary, err := center.StartAccountTask(context.Background(), "cid", TaskAutoPolish)
	if err != nil || !summary.InProgress || summary.Message == "" {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
	<-client.blocked
	// requestCtx、cancelRequest 模拟页面在执行期间再次点击后断开。
	requestCtx, cancelRequest := context.WithCancel(context.Background())
	// repeated、repeatErr 是执行期间重复点击的结果，不得重复请求平台。
	repeated, repeatErr := center.StartAccountTask(requestCtx, "cid", TaskAutoPolish)
	cancelRequest()
	if repeatErr != nil || !repeated.InProgress || repeated.Skipped != 1 {
		t.Fatalf("repeated=%+v err=%v", repeated, repeatErr)
	}
	// running 是执行中的运行记录，供页面显示。
	if running := latestRun(t, store); running.Status != "running" {
		t.Fatalf("running=%+v", running)
	}
	stop()
	scheduler.Wait()
	// interrupted 是服务停止后的运行记录，中断不消耗重试次数。
	interrupted := latestRun(t, store)
	if interrupted.Status != "failed" || interrupted.SuccessCount != 0 || interrupted.FailedCount != 0 || interrupted.AttemptCount != 0 || interrupted.NextRetryAt != 0 || interrupted.ErrorMessage != polishInterruptedMessage {
		t.Fatalf("interrupted=%+v", interrupted)
	}
	// closedErr 是服务停止后的拒绝原因。
	if _, closedErr := center.StartAccountTask(context.Background(), "cid", TaskAutoPolish); !errors.Is(closedErr, errManualTasksClosed) {
		t.Fatalf("closedErr=%v", closedErr)
	}

	// resumed 是重启后的客户端，不再阻塞。
	resumed := newScriptedPolishClient(false)
	newPolishCenter(store, resumed).scanAccountTasks(context.Background())
	if !reflect.DeepEqual(resumed.calls(), polishedCalls) {
		t.Fatalf("续跑请求=%v", resumed.calls())
	}
	// finished 是续跑完成后的运行记录。
	if finished := latestRun(t, store); finished.Status != "success" || finished.SuccessCount != 1 || finished.ErrorMessage != polishDoneMessage {
		t.Fatalf("finished=%+v", finished)
	}
	newPolishCenter(store, resumed).scanAccountTasks(context.Background())
	if len(resumed.calls()) != len(polishedCalls) {
		t.Fatalf("完成后仍重复续跑: %v", resumed.calls())
	}
}

// TestScheduledPolishInterruptedResumes 验证定时擦亮被中断后由下一次扫描继续，且不登记手动续跑。
func TestScheduledPolishInterruptedResumes(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// err 是写入每日擦亮设置的错误。
	if err := store.AccountTasks.Upsert(context.Background(), db.AccountTaskSettings{CookieID: "cid", AutoPolishEnabled: true, PolishTime: "00:00"}); err != nil {
		t.Fatal(err)
	}
	// client 在擦亮请求上阻塞。
	client := newScriptedPolishClient(true)
	// ctx、stop 模拟调度器生命周期。
	ctx, stop := context.WithCancel(context.Background())
	go func() { <-client.blocked; stop() }()
	newPolishCenter(store, client).scanAccountTasks(ctx)
	// accounts、err 是手动续跑登记，定时任务不应出现。
	if accounts, err := store.AccountTasks.ResumableRunAccounts(context.Background(), TaskAutoPolish, beijingNow().Format("2006-01-02"), time.Now().Unix()); err != nil || len(accounts) != 0 {
		t.Fatalf("accounts=%v err=%v", accounts, err)
	}
	// resumed 是重启后的客户端。
	resumed := newScriptedPolishClient(false)
	newPolishCenter(store, resumed).scanAccountTasks(context.Background())
	if !reflect.DeepEqual(resumed.calls(), polishedCalls) || latestRun(t, store).Status != "success" {
		t.Fatalf("calls=%v run=%+v", resumed.calls(), latestRun(t, store))
	}
}

// TestPolishVerifiesStateByAccountType 验证按账号类型决定任务开关，并以状态接口核实结果。
func TestPolishVerifiesStateByAccountType(t *testing.T) {
	// shop 是账号类型。
	for name, shop := range map[string]bool{"普通账号": false, "鱼小铺": true} {
		t.Run(name, func(t *testing.T) {
			// store、cleanup 是测试数据库及释放函数。
			store, cleanup := newAutomationTestStore(t)
			defer cleanup()
			// client 是对应类型的账号客户端。
			client := newScriptedPolishClient(false)
			client.shop = shop
			// summary、err 是执行结果；调度器未启动时同步执行。
			summary, err := newPolishCenter(store, client).StartAccountTask(context.Background(), "cid", TaskAutoPolish)
			if err != nil || summary.Found != 1 || summary.Success != 1 || summary.Failed != 0 || summary.Message != polishDoneMessage {
				t.Fatalf("summary=%+v err=%v", summary, err)
			}
			if !reflect.DeepEqual(client.calls(), polishedCalls) || !reflect.DeepEqual(client.doTasks, []bool{!shop}) {
				t.Fatalf("calls=%v doTask=%v", client.calls(), client.doTasks)
			}
		})
	}
}

// TestPolishOutcomes 验证已擦亮不重复请求、受理但未生效记为失败，以及各阶段错误和账号暂停的收口。
func TestPolishOutcomes(t *testing.T) {
	// failure 是普通失败原因。
	failure := errors.New("upstream 502")
	// riskErr 是平台风控错误。
	riskErr := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")
	// normal 是普通账号未擦亮状态。
	normal := &mtop.PolishState{AccountType: mtop.PolishAccountNormal}
	// scenario 是一种平台响应组合。
	for _, scenario := range []struct {
		// name 是场景名称；client 是按场景返回结果的平台替身。
		name   string
		client *accountTaskFlowClient
		// pauseAt 表示第几次账号状态检查起报告已暂停，零表示不暂停。
		pauseAt int
		// states、polishes 是期望请求数。
		states, polishes int
		// want 是期望错误包含的文本，空表示应成功；message 是成功说明。
		want, message string
	}{
		{name: "今天已擦亮", client: &accountTaskFlowClient{states: []*mtop.PolishState{{AccountType: mtop.PolishAccountNormal, Polished: true}}}, states: 1, message: polishAlreadyMessage},
		{name: "平台回答重复擦亮", client: &accountTaskFlowClient{states: []*mtop.PolishState{normal, {AccountType: mtop.PolishAccountNormal, Polished: true}}, polishResult: &mtop.AccountTaskResult{Success: true, AlreadyDone: true}}, states: 2, polishes: 1, message: polishAlreadyMessage},
		{name: "受理但状态未变", client: &accountTaskFlowClient{states: []*mtop.PolishState{normal, normal}}, states: 2, polishes: 1, want: "仍显示未擦亮"},
		{name: "重复擦亮但状态仍未擦亮", client: &accountTaskFlowClient{states: []*mtop.PolishState{normal, normal}, polishResult: &mtop.AccountTaskResult{Success: true, AlreadyDone: true}}, states: 2, polishes: 1, want: "仍显示未擦亮"},
		{name: "没有在售商品", client: &accountTaskFlowClient{states: []*mtop.PolishState{normal, normal}, list: &mtop.ItemListResult{}}, states: 2, polishes: 1, message: polishNoItemsMessage},
		{name: "状态未变且列表不完整", client: &accountTaskFlowClient{states: []*mtop.PolishState{normal, normal}, list: &mtop.ItemListResult{TotalPages: 2}}, states: 2, polishes: 1, want: "仍显示未擦亮"},
		{name: "状态未变且列表读取失败", client: &accountTaskFlowClient{states: []*mtop.PolishState{normal, normal}, listErr: failure}, states: 2, polishes: 1, want: "读取商品列表失败"},
		{name: "账号类型无法识别", client: &accountTaskFlowClient{stateErrs: []error{mtop.ErrPolishUnsupported}}, states: 1, want: "可识别的账号类型"},
		{name: "状态读取失败", client: &accountTaskFlowClient{stateErrs: []error{failure}}, states: 1, want: "upstream 502"},
		{name: "擦亮失败", client: &accountTaskFlowClient{polishErr: failure}, states: 1, polishes: 1, want: "upstream 502"},
		{name: "擦亮遇风控", client: &accountTaskFlowClient{polishErr: riskErr}, states: 1, polishes: 1, want: "RGV587"},
		{name: "核实失败", client: &accountTaskFlowClient{stateErrs: []error{nil, failure}}, states: 2, polishes: 1, want: "核实结果失败"},
		{name: "读取状态后账号暂停", client: &accountTaskFlowClient{}, pauseAt: 1, states: 1, want: "已暂停"},
		{name: "擦亮发出后账号暂停", client: &accountTaskFlowClient{}, pauseAt: 2, states: 1, polishes: 1, want: "已暂停"},
		{name: "核实后账号暂停不读列表", client: &accountTaskFlowClient{states: []*mtop.PolishState{normal, normal}, listErr: failure}, pauseAt: 3, states: 2, polishes: 1, want: "已暂停"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			// repository 记录完成标记。
			repository := &accountTaskFlowRepository{value: "cookie", immediateClaimed: true}
			if scenario.pauseAt > 0 {
				// 预置已检查次数，使第 pauseAt 次检查起超过阈值。
				repository.pausedAfter, repository.statusChecks = 3, 4-scenario.pauseAt
			}
			// summary、err 是执行结果。
			summary, err := newAccountTaskFlowCoordinator(repository, scenario.client).runAutoPolish(context.Background(), db.AccountTaskSettings{CookieID: "account"}, beijingNow(), true)
			if (err == nil) != (scenario.want == "") || err != nil && !strings.Contains(err.Error(), scenario.want) {
				t.Fatalf("err=%v", err)
			}
			if scenario.client.stateCalls != scenario.states || scenario.client.polishCalls != scenario.polishes {
				t.Fatalf("state=%d polish=%d", scenario.client.stateCalls, scenario.client.polishCalls)
			}
			if (repository.markPolishCalls == 1) != (scenario.want == "") || scenario.want == "" && summary.Message != scenario.message {
				t.Fatalf("完成标记=%d summary=%+v", repository.markPolishCalls, summary)
			}
		})
	}
}

// TestPolishCookieSaveFailures 验证各阶段响应的 Cookie 无法写回时结束运行，且不再发出后续请求。
func TestPolishCookieSaveFailures(t *testing.T) {
	// failure 是预置的写回错误。
	failure := errors.New("cookie write failed")
	// normal 是普通账号未擦亮状态。
	normal := &mtop.PolishState{AccountType: mtop.PolishAccountNormal}
	// scenario 是写回失败发生的阶段及期望的状态查询次数。
	for _, scenario := range []struct {
		// name 是阶段名称；client 返回带新 Cookie 的响应。
		name   string
		client *accountTaskFlowClient
		// states、polishes 是期望状态查询与擦亮次数。
		states, polishes int
	}{
		{"擦亮响应", &accountTaskFlowClient{polishResult: &mtop.AccountTaskResult{Success: true, UpdatedCookies: "new"}}, 1, 1},
		{"擦亮前状态响应", &accountTaskFlowClient{states: []*mtop.PolishState{{AccountType: mtop.PolishAccountNormal, UpdatedCookies: "new"}}}, 1, 0},
		{"核实响应", &accountTaskFlowClient{states: []*mtop.PolishState{normal, {AccountType: mtop.PolishAccountNormal, Polished: true, UpdatedCookies: "new"}}}, 2, 1},
		{"商品列表响应", &accountTaskFlowClient{states: []*mtop.PolishState{normal, normal}, list: &mtop.ItemListResult{UpdatedCookies: "new"}}, 2, 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			// repository 的 Cookie 写回固定失败。
			repository := &accountTaskFlowRepository{value: "old", immediateClaimed: true, updateErr: failure}
			// err 是执行结果。
			_, err := newAccountTaskFlowCoordinator(repository, scenario.client).runAutoPolish(context.Background(), db.AccountTaskSettings{CookieID: "account"}, beijingNow(), true)
			if !errors.Is(err, failure) || scenario.client.stateCalls != scenario.states || scenario.client.polishCalls != scenario.polishes || repository.markPolishCalls != 0 {
				t.Fatalf("err=%v states=%d", err, scenario.client.stateCalls)
			}
		})
	}
}

// reopenFailRepository 让凭证写回时发现版本已变化，随后重建会话的读取失败。
type reopenFailRepository struct {
	*accountTaskFlowRepository
	// reads 是凭证读取次数。
	reads int
}

// GetCookieRuntimeData 依次返回原凭证、更新后的凭证和读取错误。
func (repository *reopenFailRepository) GetCookieRuntimeData(context.Context, string) (db.CookieRuntimeData, error) {
	repository.reads++
	switch repository.reads {
	case 1:
		return db.CookieRuntimeData{Value: "old"}, nil
	case 2:
		return db.CookieRuntimeData{Value: "relogin"}, nil
	default:
		return db.CookieRuntimeData{}, errors.New("database busy")
	}
}

// TestPolishReopenFailureStaysRetryable 验证擦亮期间凭证更新且重建会话失败时按可重试处理，不转人工核对。
func TestPolishReopenFailureStaysRetryable(t *testing.T) {
	// client 的擦亮响应带新 Cookie。
	client := &accountTaskFlowClient{polishResult: &mtop.AccountTaskResult{Success: true, UpdatedCookies: "new"}}
	// repository 在重建会话时失败。
	repository := &reopenFailRepository{accountTaskFlowRepository: &accountTaskFlowRepository{value: "old", immediateClaimed: true}}
	// coordinator 使用会在重建会话时失败的仓储。
	coordinator := newAccountTaskFlowCoordinator(repository.accountTaskFlowRepository, client)
	coordinator.repository = repository
	// err 是执行结果。
	_, err := coordinator.runAutoPolish(context.Background(), db.AccountTaskSettings{CookieID: "account"}, beijingNow(), true)
	if !errors.Is(err, errAccountTaskCredentialChanged) || errors.Is(err, errAutomationNeedsReview) || client.stateCalls != 1 {
		t.Fatalf("err=%v states=%d", err, client.stateCalls)
	}
}

// pacingRecorderClient 记录每次状态查询是否带后台节流标记。
type pacingRecorderClient struct {
	*accountTaskFlowClient
	// background 按调用顺序保存节流标记。
	background []bool
}

// FetchPolishState 记录节流标记后返回预置状态。
func (client *pacingRecorderClient) FetchPolishState(ctx context.Context, cookies string) (*mtop.PolishState, error) {
	client.background = append(client.background, mtop.IsBackgroundPacing(ctx))
	return client.accountTaskFlowClient.FetchPolishState(ctx, cookies)
}

// settingsRepository 补齐手动执行读取账号任务设置的方法。
type settingsRepository struct{ *accountTaskFlowRepository }

// Get 返回指定账号的默认任务设置。
func (settingsRepository) Get(_ context.Context, accountID string) (db.AccountTaskSettings, error) {
	return db.AccountTaskSettings{CookieID: accountID}, nil
}

// TestPolishPacingDependsOnTrigger 验证用户点击的擦亮按交互节流，定时擦亮仍按后台节流。
func TestPolishPacingDependsOnTrigger(t *testing.T) {
	// manual 表示是否由用户点击触发。
	for _, manual := range []bool{true, false} {
		// client 记录节流标记。
		client := &pacingRecorderClient{accountTaskFlowClient: &accountTaskFlowClient{}}
		// coordinator 使用可领取运行的内存仓储。
		coordinator := newAccountTaskFlowCoordinator(&accountTaskFlowRepository{value: "old", claimed: true, immediateClaimed: true}, client)
		coordinator.repository = settingsRepository{coordinator.repository.(*accountTaskFlowRepository)}
		// err 是执行结果。
		var err error
		if manual {
			_, err = coordinator.runAccountTask(context.Background(), "account", TaskAutoPolish)
		} else {
			_, err = coordinator.runAutoPolish(context.Background(), db.AccountTaskSettings{CookieID: "account"}, beijingNow(), false)
		}
		if err != nil || len(client.background) != 2 || client.background[0] == manual || client.background[1] == manual {
			t.Fatalf("manual=%v err=%v background=%v", manual, err, client.background)
		}
	}
}

// TestStartAccountTaskReturnsImmediately 验证点击立即返回，请求取消不影响执行，最终结果和失败原因可查询。
func TestStartAccountTaskReturnsImmediately(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 在擦亮请求上阻塞。
	client := newScriptedPolishClient(true)
	// center 是被测自动化中心。
	center := newPolishCenter(store, client)
	// runCtx、stop 模拟服务生命周期。
	runCtx, stop := context.WithCancel(context.Background())
	center.taskRunner.manualRuns.open(runCtx)
	// requestCtx、cancel 模拟在返回前已断开的页面请求。
	requestCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// started、err 是点击后的返回；擦亮仍阻塞，返回说明没有等待执行结果。
	if started, err := center.StartAccountTask(requestCtx, "cid", TaskAutoPolish); err != nil || !started.InProgress {
		t.Fatalf("started=%+v err=%v", started, err)
	}
	<-client.blocked
	if latestRun(t, store).Status != "running" {
		t.Fatal("页面断开不应中断擦亮")
	}
	stop()
	center.taskRunner.manualRuns.closeAndWait()
	center.taskRunner.manualRuns.open(context.Background())
	client.block = false
	// status 是完成后的最终结果。
	if status := runManualTask(t, center, TaskAutoPolish); status.Error != "" || status.Summary.Success != 1 {
		t.Fatalf("status=%+v", status)
	}
	// status 是没有候选订单的评价任务结果。
	if status := runManualTask(t, center, TaskAutoRate); status.Error != "" {
		t.Fatalf("status=%+v", status)
	}
	center.taskRunner.manualRuns.closeAndWait()
}

// runManualTask 在后台执行 cid 的 taskType 任务并等待结束，返回可查询的最终状态。
func runManualTask(t *testing.T, center *Center, taskType string) ManualTaskStatus {
	t.Helper()
	// started、err 是点击后的返回。
	if started, err := center.StartAccountTask(context.Background(), "cid", taskType); err != nil || !started.InProgress {
		t.Fatalf("started=%+v err=%v", started, err)
	}
	center.taskRunner.manualRuns.wg.Wait()
	// status 是当前遍历的任务状态。
	for _, status := range center.ManualTasks("cid") {
		if status.Summary.TaskType == taskType {
			if status.Summary.InProgress {
				t.Fatalf("结束后仍显示执行中: %+v", status)
			}
			return status
		}
	}
	t.Fatalf("没有 %s 的执行状态", taskType)
	return ManualTaskStatus{}
}

// TestPolishPersistenceFailures 验证中断写入失败时隔离，以及未能领取时的原因说明。
func TestPolishPersistenceFailures(t *testing.T) {
	// failure 是预置的数据库错误。
	failure := errors.New("db down")
	// settings 是账号任务设置。
	settings := db.AccountTaskSettings{CookieID: "account"}
	// canceled、cancel 是已取消的执行上下文。
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	// broken 的中断写入失败，应隔离为人工核对。
	broken := &accountTaskFlowRepository{value: "cookie", immediateClaimed: true, interruptErr: failure}
	// interruptErr 是中断状态无法保存时的返回。
	_, interruptErr := newAccountTaskFlowCoordinator(broken, &accountTaskFlowClient{stateErrs: []error{context.Canceled}}).runAutoPolish(canceled, settings, beijingNow(), true)
	if !errors.Is(interruptErr, errAccountTaskInterrupted) || !errors.Is(interruptErr, errAutomationNeedsReview) {
		t.Fatalf("interruptErr=%v", interruptErr)
	}
	// review 是当天已进入人工核对的运行，不得误报为已执行。
	review := &accountTaskFlowRepository{runStatus: "needs_review"}
	// skipped、skipErr 是重复点击的说明。
	if skipped, skipErr := newAccountTaskFlowCoordinator(review, &accountTaskFlowClient{}).runAutoPolish(context.Background(), settings, beijingNow(), true); skipErr != nil || !strings.Contains(skipped.Message, "人工核对") {
		t.Fatalf("skipped=%+v err=%v", skipped, skipErr)
	}
	// unknown 的状态读取失败，仍应按跳过返回。
	unknown := &accountTaskFlowRepository{runStatusErr: failure}
	// skipped、skipErr 是状态不可读时的说明。
	if skipped, skipErr := newAccountTaskFlowCoordinator(unknown, &accountTaskFlowClient{}).runAutoPolish(context.Background(), settings, beijingNow(), true); skipErr != nil || skipped.Skipped != 1 {
		t.Fatalf("skipped=%+v err=%v", skipped, skipErr)
	}
}

// TestResumeInterruptedPolishRespectsHolds 验证暂停、风控与会话阻断期间不续跑，查询失败与执行失败安全返回。
func TestResumeInterruptedPolishRespectsHolds(t *testing.T) {
	// ctx 是续跑上下文。
	ctx := context.Background()
	// newCase 构造待续跑账号的仓储、客户端与协调器。
	newCase := func() (*accountTaskFlowRepository, *scriptedPolishClient, *accountTaskCoordinator) {
		// repository 是登记了一个待续跑账号的仓储。
		repository := &accountTaskFlowRepository{value: "cookie", runtimeData: db.CookieRuntimeData{Value: "sid=1"}, immediateClaimed: true, resumable: []string{"account"}}
		// client 记录平台请求。
		client := newScriptedPolishClient(false)
		return repository, client, newAccountTaskFlowCoordinator(repository, client)
	}
	// repository、client、coordinator 用于风控阻断场景。
	repository, client, coordinator := newCase()
	coordinator.riskBlocked.Store("account", accountTaskRiskBlock{blockedAt: time.Now(), minHold: accountTaskRiskMinHold})
	coordinator.resumeInterruptedPolish(ctx)
	if client.stateCalls != 0 {
		t.Fatal("风控阻断期间不应续跑")
	}
	coordinator.riskBlocked.Delete("account")
	repository.pausedAfter, repository.statusChecks = 1, 1
	coordinator.resumeInterruptedPolish(ctx)
	if client.stateCalls != 0 {
		t.Fatal("账号暂停期间不应续跑")
	}
	repository.pausedAfter = 0
	// fingerprint、fingerprintErr 是当前凭证指纹，用于登记会话失效。
	fingerprint, fingerprintErr := coordinator.accountCredentialFingerprint(ctx, "account")
	if fingerprintErr != nil {
		t.Fatal(fingerprintErr)
	}
	coordinator.sessionExpired.Store("account", fingerprint)
	coordinator.resumeInterruptedPolish(ctx)
	if client.stateCalls != 0 {
		t.Fatal("会话失效期间不应续跑")
	}
	coordinator.sessionExpired.Delete("account")
	client.stateErr = errors.New("平台暂不可用")
	coordinator.resumeInterruptedPolish(ctx)
	if client.stateCalls != 1 {
		t.Fatalf("解除后应续跑一次: %d", client.stateCalls)
	}
	coordinator.recoverOrphanedPolish(ctx)
	// busy 占用账号执行权，模拟同账号其他任务正在执行。
	busy, _ := coordinator.slots.tryAcquire("account")
	coordinator.resumeInterruptedPolish(ctx)
	if client.stateCalls != 1 {
		t.Fatal("账号任务执行期间不应并行续跑")
	}
	busy()
	repository.resumableErr = errors.New("db down")
	coordinator.recoverOrphanedPolish(ctx)
	coordinator.resumeInterruptedPolish(ctx)
	// canceled、cancel 是已停止的服务上下文。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	coordinator.resumeInterruptedPolish(canceled)
	if client.stateCalls != 1 {
		t.Fatal("查询失败或服务停止时不应请求平台")
	}
}

// credentialRotatingClient 在读取状态或擦亮时模拟其他流程更新凭证，同时平台响应也轮换 Cookie。
type credentialRotatingClient struct {
	// scriptedPolishClient 记录请求顺序。
	*scriptedPolishClient
	// onState、onPolish 更新持久化凭证，各只执行一次；为空表示该阶段不发生冲突。
	onState, onPolish func()
	// lastStateCookie 是最近一次状态查询收到的 Cookie。
	lastStateCookie string
}

// FetchPolishState 首次调用时先更新持久化凭证，再返回携带新 Cookie 的账号状态。
func (c *credentialRotatingClient) FetchPolishState(ctx context.Context, cookiesStr string) (*mtop.PolishState, error) {
	// state、err 是基础替身的响应。
	state, err := c.scriptedPolishClient.FetchPolishState(ctx, cookiesStr)
	c.lastStateCookie = cookiesStr
	if c.onState != nil {
		c.onState()
		c.onState = nil
		state.UpdatedCookies = cookiesStr + "; rotated=1"
	}
	return state, err
}

// PolishAccount 首次调用时先更新持久化凭证，再返回携带新 Cookie 的成功响应。
func (c *credentialRotatingClient) PolishAccount(ctx context.Context, cookiesStr string, doTask bool) (*mtop.AccountTaskResult, error) {
	// result、err 是基础替身的响应。
	result, err := c.scriptedPolishClient.PolishAccount(ctx, cookiesStr, doTask)
	if c.onPolish != nil {
		c.onPolish()
		c.onPolish = nil
		result.UpdatedCookies = cookiesStr + "; rotated=1"
	}
	return result, err
}

// TestManualPolishToleratesCredentialChange 验证擦亮前凭证被更新时延后重试，擦亮成功后凭证被更新时直接完成，且都不覆盖新凭证。
func TestManualPolishToleratesCredentialChange(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// relogin 返回写入 value 的模拟重新登录。
	relogin := func(value string) func() {
		return func() {
			// err 是模拟重新登录的写入错误。
			if err := store.Cookies.UpdateValueExisting(ctx, "cid", value); err != nil {
				t.Error(err)
			}
		}
	}
	// client 在读取状态时触发一次冲突，重试擦亮时再触发一次。
	client := &credentialRotatingClient{scriptedPolishClient: newScriptedPolishClient(false), onState: relogin("unb=1; relogin=1"), onPolish: relogin("unb=1; relogin=2")}
	// center 是被测自动化中心；账号未开启每日擦亮。
	center := newPolishCenter(store, client)
	// err 是擦亮前的凭证冲突错误。
	if _, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish); !errors.Is(err, errAccountTaskCredentialChanged) {
		t.Fatalf("err=%v", err)
	}
	center.scanAccountTasks(ctx)
	if !reflect.DeepEqual(client.calls(), []string{"state"}) {
		t.Fatalf("未到重试时间不应续跑: %v", client.calls())
	}
	// err 是让重试时间到期的写入错误。
	if _, err := store.DB.ExecContext(ctx, `UPDATE account_task_runs SET next_retry_at=1`); err != nil {
		t.Fatal(err)
	}
	center.scanAccountTasks(ctx)
	if !reflect.DeepEqual(client.calls(), append([]string{"state"}, polishedCalls...)) || latestRun(t, store).Status != "success" {
		t.Fatalf("calls=%v run=%+v", client.calls(), latestRun(t, store))
	}
	if client.lastStateCookie != "unb=1; relogin=2" {
		t.Fatal("擦亮期间重新登录后应使用新凭证核实")
	}
	// value、err 是最终持久化的凭证，必须是重新登录写入的值。
	if value, err := store.Cookies.GetValue(ctx, "cid"); err != nil || value != "unb=1; relogin=2" {
		t.Fatalf("旧响应覆盖了新凭证 err=%v", err)
	}
}

// TestSchedulerRecoversOrphanedPolish 验证进程异常退出遗留的执行中擦亮在启动后自动继续。
func TestSchedulerRecoversOrphanedPolish(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx、stop 是调度器生命周期。
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	// date 是当前业务日期。
	date := beijingNow().Format("2006-01-02")
	// run 是上次进程领取后未收口的手动运行。
	run := db.AccountTaskRun{RunKey: "polish:cid:" + date, CookieID: "cid", TaskType: TaskAutoPolish, RunDate: date, AutoResume: true}
	// claimed、err 是遗留运行的领取结果。
	if claimed, err := store.AccountTasks.ClaimRun(ctx, run, time.Now().Add(-time.Minute).Unix()); err != nil || !claimed {
		t.Fatalf("claimed=%v err=%v", claimed, err)
	}
	// client 是重启后的客户端。
	client := newScriptedPolishClient(false)
	// scheduler 是重启后的调度器。
	scheduler := NewScheduler(newPolishCenter(store, client))
	go scheduler.Run(ctx)
	// deadline 限制等待时间。
	deadline := time.Now().Add(20 * time.Second)
	for latestRun(t, store).Status != "success" {
		if time.Now().After(deadline) {
			t.Fatalf("遗留运行未恢复: %+v", latestRun(t, store))
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	scheduler.Wait()
}
