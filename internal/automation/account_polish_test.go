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

// scriptedPolishClient 记录擦亮顺序，并可在指定商品上阻塞到上下文取消或返回错误。
type scriptedPolishClient struct {
	// fakeAccountTaskClient 提供商品列表等其他平台响应。
	*fakeAccountTaskClient
	// mu 保护 polished。
	mu sync.Mutex
	// polished 按顺序记录请求过的商品标识。
	polished []string
	// blockOn 是需要阻塞到上下文取消的商品标识。
	blockOn string
	// blocked 在进入阻塞时关闭，仅使用一次。
	blocked chan struct{}
	// errs 是按商品预置的失败。
	errs map[string]error
}

// PolishItem 记录请求；命中 blockOn 时等待 ctx 取消并返回取消原因。
func (c *scriptedPolishClient) PolishItem(ctx context.Context, _, itemID string) (*mtop.AccountTaskResult, error) {
	c.mu.Lock()
	c.polished = append(c.polished, itemID)
	c.mu.Unlock()
	if itemID == c.blockOn {
		close(c.blocked)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	// err 是该商品预置的失败。
	if err := c.errs[itemID]; err != nil {
		return nil, err
	}
	return &mtop.AccountTaskResult{Success: true, Message: "ok"}, nil
}

// calls 返回已请求商品的副本。
func (c *scriptedPolishClient) calls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.polished...)
}

// newScriptedPolishClient 构造第 1 页包含四个在售商品的客户端，blockOn 为空表示不阻塞。
func newScriptedPolishClient(blockOn string) *scriptedPolishClient {
	return &scriptedPolishClient{
		fakeAccountTaskClient: &fakeAccountTaskClient{items: []mtop.ItemListItem{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}},
		blockOn:               blockOn, blocked: make(chan struct{}), errs: map[string]error{},
	}
}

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
	// client 在第一个商品上阻塞，模拟耗时的请求。
	client := newScriptedPolishClient("a")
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
	resumed := newScriptedPolishClient("")
	newPolishCenter(store, resumed).scanAccountTasks(context.Background())
	if !reflect.DeepEqual(resumed.calls(), []string{"a"}) {
		t.Fatalf("续跑请求=%v", resumed.calls())
	}
	// finished 是续跑完成后的运行记录。
	if finished := latestRun(t, store); finished.Status != "success" || finished.SuccessCount != 1 || finished.ErrorMessage != polishDoneMessage {
		t.Fatalf("finished=%+v", finished)
	}
	newPolishCenter(store, resumed).scanAccountTasks(context.Background())
	if len(resumed.calls()) != 1 {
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
	// client 在第一个商品上阻塞。
	client := newScriptedPolishClient("a")
	// ctx、stop 模拟调度器生命周期。
	ctx, stop := context.WithCancel(context.Background())
	go func() { <-client.blocked; stop() }()
	newPolishCenter(store, client).scanAccountTasks(ctx)
	// accounts、err 是手动续跑登记，定时任务不应出现。
	if accounts, err := store.AccountTasks.ResumableRunAccounts(context.Background(), TaskAutoPolish, beijingNow().Format("2006-01-02"), time.Now().Unix()); err != nil || len(accounts) != 0 {
		t.Fatalf("accounts=%v err=%v", accounts, err)
	}
	// resumed 是重启后的客户端。
	resumed := newScriptedPolishClient("")
	newPolishCenter(store, resumed).scanAccountTasks(context.Background())
	if !reflect.DeepEqual(resumed.calls(), []string{"a"}) || latestRun(t, store).Status != "success" {
		t.Fatalf("calls=%v run=%+v", resumed.calls(), latestRun(t, store))
	}
}

// TestPolishStopsAtFirstSuccess 验证首个商品失败才换下一个，成功后立即收口，不再请求其余商品。
func TestPolishStopsAtFirstSuccess(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 让第一个商品失败。
	client := newScriptedPolishClient("")
	client.errs["a"] = errors.New("商品暂不可擦亮")
	// center 是被测自动化中心；调度器未启动时同步执行。
	center := newPolishCenter(store, client)
	// summary、err 是执行结果；前一个商品失败不计入账号结果。
	summary, err := center.StartAccountTask(context.Background(), "cid", TaskAutoPolish)
	if err != nil || summary.Found != 1 || summary.Success != 1 || summary.Failed != 0 || summary.Message != polishDoneMessage {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
	if !reflect.DeepEqual(client.calls(), []string{"a", "b"}) || client.fetchItemsCalls != 1 || client.fetchPageNumber != 1 {
		t.Fatalf("calls=%v fetch=%d page=%d", client.calls(), client.fetchItemsCalls, client.fetchPageNumber)
	}
}

// TestPolishLimitsCandidates 验证连续失败时最多尝试 polishMaxCandidates 个商品，并保留平台原因供重试。
func TestPolishLimitsCandidates(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 的全部商品都失败。
	client := newScriptedPolishClient("")
	// itemID 是预置失败的商品。
	for _, itemID := range []string{"a", "b", "c", "d"} {
		client.errs[itemID] = errors.New("账号类型不支持")
	}
	// summary、err 是执行结果。
	summary, err := newPolishCenter(store, client).StartAccountTask(context.Background(), "cid", TaskAutoPolish)
	if err == nil || !strings.Contains(err.Error(), "账号类型不支持") || summary.Success != 0 || summary.Failed != 1 {
		t.Fatalf("summary=%+v err=%v", summary, err)
	}
	if !reflect.DeepEqual(client.calls(), []string{"a", "b", "c"}) {
		t.Fatalf("calls=%v", client.calls())
	}
	// run 是失败后的运行记录，必须延后重试。
	if run := latestRun(t, store); run.Status != "failed" || run.FailedCount != 1 || run.NextRetryAt <= time.Now().Unix() {
		t.Fatalf("run=%+v", run)
	}
}

// TestPolishPrefersLocalItem 验证先擦亮本地商品，失败后才读取列表换其他商品，且阻断性错误不再读取列表。
func TestPolishPrefersLocalItem(t *testing.T) {
	// failure 是普通失败原因。
	failure := errors.New("商品已下架")
	// riskErr 是平台风控错误。
	riskErr := errors.New("FAIL_SYS_USER_VALIDATE::RGV587_ERROR")
	if !mtop.IsRiskVerificationErr(riskErr) {
		t.Fatal("风控夹具无效")
	}
	// scenario 是一种本地与平台状态组合。
	for _, scenario := range []struct {
		// name 是场景名称；local 是本地商品。
		name, local string
		// localErr 是本地读取错误；fetchErr 是列表读取错误。
		localErr, fetchErr error
		// errs 是各商品的预置失败。
		errs map[string]error
		// emptyList 表示平台没有在售商品。
		emptyList bool
		// calls 是期望的擦亮顺序；fetches 是期望的列表请求数。
		calls   []string
		fetches int
		// want 是期望错误包含的文本，空表示应成功；found 是期望的统计。
		want  string
		found int
	}{
		{name: "本地成功不读列表", local: "x", calls: []string{"x"}, found: 1},
		{name: "本地失败改用列表并跳过已试商品", local: "a", errs: map[string]error{"a": failure}, calls: []string{"a", "b"}, fetches: 1, found: 1},
		{name: "本地读取失败改用列表", local: "x", localErr: failure, calls: []string{"a"}, fetches: 1, found: 1},
		{name: "本地过时且平台无商品", local: "x", errs: map[string]error{"x": failure}, emptyList: true, calls: []string{"x"}, fetches: 1},
		{name: "两者都失败时保留两个原因", local: "x", errs: map[string]error{"x": failure}, fetchErr: errors.New("upstream 502"), calls: []string{"x"}, fetches: 1, want: "商品已下架）", found: 1},
		{name: "风控后不读列表", local: "x", errs: map[string]error{"x": riskErr}, calls: []string{"x"}, want: "RGV587", found: 1},
		{name: "全部失败时限制次数", local: "x", errs: map[string]error{"x": failure, "a": failure, "b": failure, "c": failure}, calls: []string{"x", "a", "b", "c"}, fetches: 1, want: "已尝试 4 个商品", found: 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			// repository 提供本地商品。
			repository := &accountTaskFlowRepository{value: "cookie", immediateClaimed: true, localItemID: scenario.local, localItemErr: scenario.localErr}
			// client 按场景返回平台结果。
			client := newScriptedPolishClient("")
			client.fetchItemsErr = scenario.fetchErr
			if scenario.errs != nil {
				client.errs = scenario.errs
			}
			if scenario.emptyList {
				client.items = nil
			}
			// summary、err 是执行结果。
			summary, err := newAccountTaskFlowCoordinator(repository, client).runAutoPolish(context.Background(), db.AccountTaskSettings{CookieID: "account"}, beijingNow(), true)
			if (err == nil) != (scenario.want == "") || err != nil && !strings.Contains(err.Error(), scenario.want) {
				t.Fatalf("err=%v", err)
			}
			if !reflect.DeepEqual(client.calls(), scenario.calls) || client.fetchItemsCalls != scenario.fetches || summary.Found != scenario.found {
				t.Fatalf("calls=%v fetch=%d summary=%+v", client.calls(), client.fetchItemsCalls, summary)
			}
			if (repository.markPolishCalls == 1) != (scenario.want == "") {
				t.Fatalf("完成标记=%d", repository.markPolishCalls)
			}
		})
	}
}

// TestPolishStopsWhenPausedOrListIncomplete 验证账号中途暂停后不再请求，且平台仍有商品但第 1 页为空时不误记为完成。
func TestPolishStopsWhenPausedOrListIncomplete(t *testing.T) {
	// settings 是账号任务设置。
	settings := db.AccountTaskSettings{CookieID: "account"}
	// paused 在首个商品之后报告账号已暂停。
	paused := &accountTaskFlowRepository{value: "cookie", immediateClaimed: true, pausedAfter: 1}
	// client 的首个商品失败，使任务准备尝试下一个。
	client := newScriptedPolishClient("")
	client.errs["a"] = errors.New("商品暂不可擦亮")
	// err 是暂停后的停止原因。
	if _, err := newAccountTaskFlowCoordinator(paused, client).runAutoPolish(context.Background(), settings, beijingNow(), true); err == nil || !strings.Contains(err.Error(), "已暂停") || len(client.calls()) != 1 {
		t.Fatalf("calls=%v err=%v", client.calls(), err)
	}
	// page 是平台明确还有商品但第 1 页为空的响应。
	for _, page := range []*mtop.ItemListResult{{TotalPages: 2}, {ReportedTotalCount: 5}} {
		// repository 用于确认没有写入完成日期。
		repository := &accountTaskFlowRepository{value: "cookie", immediateClaimed: true}
		// err 是列表不完整的失败原因。
		if _, err := newAccountTaskFlowCoordinator(repository, &accountTaskFlowClient{itemResult: page}).runAutoPolish(context.Background(), settings, beijingNow(), true); err == nil || repository.markPolishCalls != 0 {
			t.Fatalf("page=%+v mark=%d err=%v", page, repository.markPolishCalls, err)
		}
	}
}

// TestStartAccountTaskReturnsImmediately 验证点击立即返回，请求取消不影响执行，最终结果和失败原因可查询。
func TestStartAccountTaskReturnsImmediately(t *testing.T) {
	// store、cleanup 是测试数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// client 在第一个商品上阻塞。
	client := newScriptedPolishClient("a")
	// center 是被测自动化中心。
	center := newPolishCenter(store, client)
	// runCtx、stop 模拟服务生命周期。
	runCtx, stop := context.WithCancel(context.Background())
	center.taskRunner.manualRuns.open(runCtx)
	// requestCtx、cancel 模拟在返回前已断开的页面请求。
	requestCtx, cancel := context.WithCancel(context.Background())
	cancel()
	// started、err 是点击后的返回；商品仍阻塞，返回说明没有等待执行结果。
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
	client.blockOn = ""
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
	_, interruptErr := newAccountTaskFlowCoordinator(broken, &accountTaskFlowClient{itemErr: context.Canceled}).runAutoPolish(canceled, settings, beijingNow(), true)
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
		client := newScriptedPolishClient("")
		return repository, client, newAccountTaskFlowCoordinator(repository, client)
	}
	// repository、client、coordinator 用于风控阻断场景。
	repository, client, coordinator := newCase()
	coordinator.riskBlocked.Store("account", accountTaskRiskBlock{blockedAt: time.Now(), minHold: accountTaskRiskMinHold})
	coordinator.resumeInterruptedPolish(ctx)
	if client.fetchItemsCalls != 0 {
		t.Fatal("风控阻断期间不应续跑")
	}
	coordinator.riskBlocked.Delete("account")
	repository.pausedAfter, repository.statusChecks = 1, 1
	coordinator.resumeInterruptedPolish(ctx)
	if client.fetchItemsCalls != 0 {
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
	if client.fetchItemsCalls != 0 {
		t.Fatal("会话失效期间不应续跑")
	}
	coordinator.sessionExpired.Delete("account")
	client.fetchItemsErr = errors.New("平台暂不可用")
	coordinator.resumeInterruptedPolish(ctx)
	if client.fetchItemsCalls != 1 {
		t.Fatalf("解除后应续跑一次: %d", client.fetchItemsCalls)
	}
	coordinator.recoverOrphanedPolish(ctx)
	// busy 占用账号执行权，模拟同账号其他任务正在执行。
	busy, _ := coordinator.slots.tryAcquire("account")
	coordinator.resumeInterruptedPolish(ctx)
	if client.fetchItemsCalls != 1 {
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
	if client.fetchItemsCalls != 1 {
		t.Fatal("查询失败或服务停止时不应请求平台")
	}
}

// credentialRotatingClient 在读取列表或擦亮时模拟其他流程更新凭证，同时平台响应也轮换 Cookie。
type credentialRotatingClient struct {
	// scriptedPolishClient 记录擦亮顺序。
	*scriptedPolishClient
	// onFetch、onPolish 更新持久化凭证，各只执行一次；为空表示该阶段不发生冲突。
	onFetch, onPolish func()
}

// FetchItemsPage 首次调用时先更新持久化凭证，再返回携带新 Cookie 的商品列表。
func (c *credentialRotatingClient) FetchItemsPage(ctx context.Context, cookiesStr string, pageNumber, pageSize int) (*mtop.ItemListResult, error) {
	// result、err 是基础替身的响应。
	result, err := c.scriptedPolishClient.FetchItemsPage(ctx, cookiesStr, pageNumber, pageSize)
	if c.onFetch != nil {
		c.onFetch()
		c.onFetch = nil
		result.UpdatedCookies = cookiesStr + "; rotated=1"
	}
	return result, err
}

// PolishItem 首次调用时先更新持久化凭证，再返回携带新 Cookie 的成功响应。
func (c *credentialRotatingClient) PolishItem(ctx context.Context, cookiesStr, itemID string) (*mtop.AccountTaskResult, error) {
	// result、err 是基础替身的响应。
	result, err := c.scriptedPolishClient.PolishItem(ctx, cookiesStr, itemID)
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
	// client 在读取列表时触发一次冲突，重试擦亮时再触发一次。
	client := &credentialRotatingClient{scriptedPolishClient: newScriptedPolishClient(""), onFetch: relogin("unb=1; relogin=1"), onPolish: relogin("unb=1; relogin=2")}
	// center 是被测自动化中心；账号未开启每日擦亮。
	center := newPolishCenter(store, client)
	// err 是擦亮前的凭证冲突错误。
	if _, err := center.RunAccountTask(ctx, "cid", TaskAutoPolish); !errors.Is(err, errAccountTaskCredentialChanged) {
		t.Fatalf("err=%v", err)
	}
	center.scanAccountTasks(ctx)
	if len(client.calls()) != 0 || client.fetchItemsCalls != 1 {
		t.Fatalf("未到重试时间不应续跑: %v fetch=%d", client.calls(), client.fetchItemsCalls)
	}
	// err 是让重试时间到期的写入错误。
	if _, err := store.DB.ExecContext(ctx, `UPDATE account_task_runs SET next_retry_at=1`); err != nil {
		t.Fatal(err)
	}
	center.scanAccountTasks(ctx)
	if !reflect.DeepEqual(client.calls(), []string{"a"}) || latestRun(t, store).Status != "success" {
		t.Fatalf("calls=%v run=%+v", client.calls(), latestRun(t, store))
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
	client := newScriptedPolishClient("")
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
