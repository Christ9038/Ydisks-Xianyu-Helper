package db

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

// TestAccountTaskStoreSQLiteLifecycle 验证账号任务设置、运行声明、重试和历史读取的 SQLite 闭环。
func TestAccountTaskStoreSQLiteLifecycle(t *testing.T) {
	// store、cleanup 保存本地迁移数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是账号任务仓储测试使用的数据库上下文。
	ctx := context.Background()
	// created、createErr 保存测试用户初始化结果。
	created, createErr := store.Users.Create(ctx, "task-user", "task-user@example.com", "pw")
	if createErr != nil || !created {
		t.Fatalf("创建测试用户失败: created=%v err=%v", created, createErr)
	}
	// user、userErr 保存测试用户及其查询错误。
	user, userErr := store.Users.GetByUsername(ctx, "task-user")
	if userErr != nil {
		t.Fatal(userErr)
	}
	// cookieErr 保存测试账号 Cookie 初始化错误。
	if cookieErr := store.Cookies.Save(ctx, "task-cookie", "sid=test", user.ID); cookieErr != nil {
		t.Fatal(cookieErr)
	}
	// defaultSettings、settingsErr 保存未配置账号的默认任务设置。
	defaultSettings, settingsErr := store.AccountTasks.Get(ctx, "task-cookie")
	if settingsErr != nil || defaultSettings.RateContent == "" || defaultSettings.PolishTime != "03:00" {
		t.Fatalf("默认任务设置异常: settings=%+v err=%v", defaultSettings, settingsErr)
	}
	// settings 保存待写入的启用任务设置。
	settings := AccountTaskSettings{CookieID: "task-cookie", AutoRateEnabled: true, AutoPolishEnabled: true}
	// upsertErr 保存任务设置写入错误。
	if upsertErr := store.AccountTasks.Upsert(ctx, settings); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// stored、storedErr 保存写入后的任务设置。
	stored, storedErr := store.AccountTasks.Get(ctx, "task-cookie")
	if storedErr != nil || !stored.AutoRateEnabled || !stored.AutoPolishEnabled || stored.RateContent == "" || stored.PolishTime != "03:00" {
		t.Fatalf("任务设置写入异常: settings=%+v err=%v", stored, storedErr)
	}
	if stored.AutoFlowerEnabled {
		t.Fatalf("未开启求小红花时开关应默认关闭: settings=%+v", stored)
	}
	// enabled、enabledErr 保存启用任务列表。
	enabled, enabledErr := store.AccountTasks.Enabled(ctx)
	if enabledErr != nil || len(enabled) != 1 || enabled[0].CookieID != "task-cookie" {
		t.Fatalf("启用任务列表异常: settings=%+v err=%v", enabled, enabledErr)
	}
	// flowerOnly 是只开启自动求小红花的设置；它也必须让账号进入启用任务列表。
	flowerOnly := AccountTaskSettings{CookieID: "task-cookie", AutoFlowerEnabled: true}
	// flowerErr 保存只开启求小红花设置的写入错误。
	if flowerErr := store.AccountTasks.Upsert(ctx, flowerOnly); flowerErr != nil {
		t.Fatal(flowerErr)
	}
	// flowerStored、flowerStoredErr 保存只开启求小红花后的设置和读取错误。
	flowerStored, flowerStoredErr := store.AccountTasks.Get(ctx, "task-cookie")
	if flowerStoredErr != nil || !flowerStored.AutoFlowerEnabled || flowerStored.AutoRateEnabled || flowerStored.AutoPolishEnabled {
		t.Fatalf("求小红花开关写入异常: settings=%+v err=%v", flowerStored, flowerStoredErr)
	}
	// flowerEnabled、flowerEnabledErr 保存只开启求小红花时的启用任务列表。
	flowerEnabled, flowerEnabledErr := store.AccountTasks.Enabled(ctx)
	if flowerEnabledErr != nil || len(flowerEnabled) != 1 || !flowerEnabled[0].AutoFlowerEnabled {
		t.Fatalf("只开启求小红花的账号应进入启用列表: settings=%+v err=%v", flowerEnabled, flowerEnabledErr)
	}
	// keep 是未携带求花开关的旧客户端保存：只改评价设置，KeepAutoFlower 要求原子保留已开启的求花开关。
	keep := AccountTaskSettings{CookieID: "task-cookie", AutoRateEnabled: true, KeepAutoFlower: true}
	// keepErr 保存保留模式写入错误。
	if keepErr := store.AccountTasks.Upsert(ctx, keep); keepErr != nil {
		t.Fatal(keepErr)
	}
	// kept、keptErr 保存保留模式写入后的设置。
	kept, keptErr := store.AccountTasks.Get(ctx, "task-cookie")
	if keptErr != nil || !kept.AutoFlowerEnabled || !kept.AutoRateEnabled || kept.KeepAutoFlower {
		t.Fatalf("保留模式应只更新其他字段并保留求花开关: settings=%+v err=%v", kept, keptErr)
	}
	// freshCookieErr 保存保留模式新建行所属账号的写入错误。
	if freshCookieErr := store.Cookies.Save(ctx, "fresh-keep", "sid=fresh", user.ID); freshCookieErr != nil {
		t.Fatal(freshCookieErr)
	}
	// freshKeepErr 保存保留模式下首次新建设置行的写入错误；新建行求花开关必须为关闭。
	if freshKeepErr := store.AccountTasks.Upsert(ctx, AccountTaskSettings{CookieID: "fresh-keep", AutoFlowerEnabled: true, KeepAutoFlower: true}); freshKeepErr != nil {
		t.Fatal(freshKeepErr)
	}
	// fresh、freshErr 保存保留模式新建行的读取结果。
	if fresh, freshErr := store.AccountTasks.Get(ctx, "fresh-keep"); freshErr != nil || fresh.AutoFlowerEnabled {
		t.Fatalf("保留模式新建行应按关闭写入: settings=%+v err=%v", fresh, freshErr)
	}
	// restoreErr 保存恢复评价与擦亮设置的写入错误，供后续生命周期断言使用。
	if restoreErr := store.AccountTasks.Upsert(ctx, settings); restoreErr != nil {
		t.Fatal(restoreErr)
	}
	// markErr 保存任务执行时间标记更新错误。
	if markErr := store.AccountTasks.MarkRateScan(ctx, "task-cookie", 100); markErr != nil {
		t.Fatal(markErr)
	}
	// markErr 保存抛光日期和时间标记更新错误。
	if markErr := store.AccountTasks.MarkPolished(ctx, "task-cookie", "2026-08-26", 200); markErr != nil {
		t.Fatal(markErr)
	}
	// marked、markedErr 保存标记更新后的任务设置。
	marked, markedErr := store.AccountTasks.Get(ctx, "task-cookie")
	if markedErr != nil || marked.LastRateScanAt != 100 || marked.LastPolishDate != "2026-08-26" || marked.LastPolishAt != 200 {
		t.Fatalf("任务标记更新异常: settings=%+v err=%v", marked, markedErr)
	}
	// run 描述一条可重试的账号任务运行记录。
	run := AccountTaskRun{RunKey: "task-run-1", CookieID: "task-cookie", TaskType: "auto_rate", TargetID: "order-1", RunDate: "2026-08-26"}
	// claimed、claimErr 保存首次声明运行结果。
	claimed, claimErr := store.AccountTasks.ClaimRun(ctx, run, 300)
	if claimErr != nil || !claimed {
		t.Fatalf("首次声明运行失败: claimed=%v err=%v", claimed, claimErr)
	}
	// duplicateClaim、duplicateErr 保存重复声明运行结果。
	duplicateClaim, duplicateErr := store.AccountTasks.ClaimRun(ctx, run, 300)
	if duplicateErr != nil || duplicateClaim {
		t.Fatalf("重复声明运行应失败: claimed=%v err=%v", duplicateClaim, duplicateErr)
	}
	// finishErr 保存首次运行失败及下次重试时间的写入错误。
	if finishErr := store.AccountTasks.FinishRun(ctx, run.RunKey, "failed", 0, 1, "retry", 500); finishErr != nil {
		t.Fatal(finishErr)
	}
	// earlyClaim、earlyErr 保存尚未到重试时间的声明结果。
	earlyClaim, earlyErr := store.AccountTasks.ClaimRun(ctx, run, 499)
	if earlyErr != nil || earlyClaim {
		t.Fatalf("提前重试不应成功: claimed=%v err=%v", earlyClaim, earlyErr)
	}
	// immediateClaim、immediateErr 保存用户主动立即重试的声明结果。
	immediateClaim, immediateErr := store.AccountTasks.ClaimRunImmediately(ctx, run, 499)
	if immediateErr != nil || !immediateClaim {
		t.Fatalf("立即重试应成功: claimed=%v err=%v", immediateClaim, immediateErr)
	}
	// recent、recentErr 保存任务历史查询结果。
	recent, recentErr := store.AccountTasks.RecentRuns(ctx, "task-cookie", 0)
	if recentErr != nil || len(recent) != 1 || recent[0].RunKey != run.RunKey || recent[0].Status != "running" || recent[0].AttemptCount != 2 {
		t.Fatalf("任务历史异常: runs=%+v err=%v", recent, recentErr)
	}
	// retryNumber 验证第 2 至第 5 次失败重试仍可按上限继续执行。
	for retryNumber := 2; retryNumber <= accountTaskMaxRetries; retryNumber++ {
		// finishErr 保存本次失败重试结果及下一次重试时间的写入错误。
		if finishErr := store.AccountTasks.FinishRun(ctx, run.RunKey, "failed", 0, 1, "retry", int64(600+retryNumber)); finishErr != nil {
			t.Fatal(finishErr)
		}
		// retryClaim、retryClaimErr 保存当前允许的失败重试抢占结果。
		retryClaim, retryClaimErr := store.AccountTasks.ClaimRun(ctx, run, int64(600+retryNumber))
		if retryClaimErr != nil || !retryClaim {
			t.Fatalf("第 %d 次重试应成功: claimed=%v err=%v", retryNumber, retryClaim, retryClaimErr)
		}
	}
	// finishErr 保存达到最大执行次数后的最终失败状态。
	if finishErr := store.AccountTasks.FinishRun(ctx, run.RunKey, "failed", 0, 1, "retry exhausted", 999); finishErr != nil {
		t.Fatal(finishErr)
	}
	// exhausted、exhaustedErr 保存达到上限后的运行历史和读取错误。
	exhausted, exhaustedErr := store.AccountTasks.RecentRuns(ctx, "task-cookie", 0)
	if exhaustedErr != nil || len(exhausted) != 1 || exhausted[0].AttemptCount != accountTaskMaxAttempts || exhausted[0].NextRetryAt != 0 || exhausted[0].Status != "failed" {
		t.Fatalf("重试上限状态错误: runs=%+v err=%v", exhausted, exhaustedErr)
	}
	// finalClaim、finalClaimErr 验证自动与人工入口都不能越过五次重试上限。
	finalClaim, finalClaimErr := store.AccountTasks.ClaimRun(ctx, run, 1000)
	if finalClaimErr != nil || finalClaim {
		t.Fatalf("达到上限后自动重试不应成功: claimed=%v err=%v", finalClaim, finalClaimErr)
	}
	finalClaim, finalClaimErr = store.AccountTasks.ClaimRunImmediately(ctx, run, 1000)
	if !errors.Is(finalClaimErr, ErrAccountTaskRetryLimit) || finalClaim {
		t.Fatalf("达到上限后人工重试应返回限制错误: claimed=%v err=%v", finalClaim, finalClaimErr)
	}
}

// TestDueAutoRateOrderIDsOnlyReturnsLocallyCompletedOrders 验证自动评价候选只来自本地确认收货事实，且不会混入其他状态或账号订单。
func TestDueAutoRateOrderIDsOnlyReturnsLocallyCompletedOrders(t *testing.T) {
	// store、cleanup 保存本地迁移数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本地订单事实写入和候选读取共用的数据库上下文。
	ctx := context.Background()
	// created、createErr 保存候选订单测试用户初始化结果。
	created, createErr := store.Users.Create(ctx, "rate-candidate-user", "rate-candidate@example.com", "pw")
	if createErr != nil || !created {
		t.Fatalf("创建测试用户失败: created=%v err=%v", created, createErr)
	}
	// user、userErr 保存账号归属所需用户身份及读取错误。
	user, userErr := store.Users.GetByUsername(ctx, "rate-candidate-user")
	if userErr != nil || user == nil {
		t.Fatalf("读取测试用户失败: user=%+v err=%v", user, userErr)
	}
	// primaryCookieErr 保存目标账号凭证归属写入错误。
	primaryCookieErr := store.Cookies.Save(ctx, "rate-candidate-account", "sid=primary", user.ID)
	// otherCookieErr 保存其他账号凭证归属写入错误。
	otherCookieErr := store.Cookies.Save(ctx, "rate-other-account", "sid=other", user.ID)
	if primaryCookieErr != nil || otherCookieErr != nil {
		t.Fatalf("保存测试账号失败: primary=%v other=%v", primaryCookieErr, otherCookieErr)
	}
	// completedErr 保存有完整确认收货事实的订单写入错误。
	completedErr := store.Orders.Upsert(ctx, "completed-order", OrderUpsertOpts{CookieID: "rate-candidate-account", OrderStatus: "completed"})
	// reviewedErr 保存买家评价已发生但不应触发自动评价的订单写入错误。
	reviewedErr := store.Orders.Upsert(ctx, "reviewed-order", OrderUpsertOpts{CookieID: "rate-candidate-account", OrderStatus: "reviewed"})
	// unmarkedErr 保存缺少确认收货时间的已完成订单写入错误。
	unmarkedErr := store.Orders.Upsert(ctx, "unmarked-order", OrderUpsertOpts{CookieID: "rate-candidate-account", OrderStatus: "completed"})
	// otherErr 保存其他账号已完成订单写入错误。
	otherErr := store.Orders.Upsert(ctx, "other-account-order", OrderUpsertOpts{CookieID: "rate-other-account", OrderStatus: "completed"})
	if completedErr != nil || reviewedErr != nil || unmarkedErr != nil || otherErr != nil {
		t.Fatalf("写入测试订单失败: completed=%v reviewed=%v unmarked=%v other=%v", completedErr, reviewedErr, unmarkedErr, otherErr)
	}
	// completedTimeErr 保存目标订单确认收货事实的写入错误。
	completedTimeErr := store.Automation.MarkOrderEventTime(ctx, "completed-order", "completed_at")
	// reviewedTimeErr 保存评价事实的写入错误，证明买家评价不是自动评价候选条件。
	reviewedTimeErr := store.Automation.MarkOrderEventTime(ctx, "reviewed-order", "buyer_reviewed_at")
	// otherTimeErr 保存其他账号订单确认收货事实的写入错误。
	otherTimeErr := store.Automation.MarkOrderEventTime(ctx, "other-account-order", "completed_at")
	if completedTimeErr != nil || reviewedTimeErr != nil || otherTimeErr != nil {
		t.Fatalf("写入订单事件时间失败: completed=%v reviewed=%v other=%v", completedTimeErr, reviewedTimeErr, otherTimeErr)
	}
	// candidates、candidateErr 保存目标账号的本地自动评价候选和查询错误。
	candidates, candidateErr := store.AccountTasks.DueAutoRateOrderIDs(ctx, "rate-candidate-account", 1)
	if candidateErr != nil || len(candidates) != 1 || candidates[0] != "completed-order" {
		t.Fatalf("本地自动评价候选错误: candidates=%v err=%v", candidates, candidateErr)
	}
}

// TestDueAutoRateOrderIDsSkipsOrdersThatCannotBeClaimedAgain 回归 issue #96：
// 累计已办完订单超过候选窗口后，新订单仍必须进入候选；仍可重试的失败记录继续保留。
func TestDueAutoRateOrderIDsSkipsOrdersThatCannotBeClaimedAgain(t *testing.T) {
	// store、cleanup 保存本地迁移数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试共用的数据库上下文。
	ctx := context.Background()
	if created, err := store.Users.Create(ctx, "rate-window-user", "rate-window@example.com", "pw"); err != nil || !created { // created、err 保存测试用户初始化结果。
		t.Fatalf("创建测试用户失败: created=%v err=%v", created, err)
	}
	// user、userErr 保存账号归属用户。
	user, userErr := store.Users.GetByUsername(ctx, "rate-window-user")
	if userErr != nil || user == nil {
		t.Fatalf("读取测试用户失败: %v", userErr)
	}
	if cookieErr := store.Cookies.Save(ctx, "rate-window-account", "sid=window", user.ID); cookieErr != nil { // cookieErr 保存账号写入错误。
		t.Fatal(cookieErr)
	}
	// seed 写入一个已确认收货的订单；completedAt 控制它在候选窗口中的先后。
	seed := func(orderID, completedAt string) {
		t.Helper()
		if err := store.Orders.Upsert(ctx, orderID, OrderUpsertOpts{CookieID: "rate-window-account", OrderStatus: "completed"}); err != nil { // err 保存订单写入错误。
			t.Fatal(err)
		}
		if _, err := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`, completedAt, orderID); err != nil { // err 保存确认收货时间写入错误。
			t.Fatal(err)
		}
	}
	// finish 为订单写入指定终态的评价运行记录。
	finish := func(orderID, status, message string, attempts int, nextRetryAt int64) {
		t.Helper()
		// insertErr 保存运行记录写入错误。
		if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO account_task_runs
			(run_key,cookie_id,task_type,target_id,run_date,status,error_message,attempt_count,next_retry_at,started_at,finished_at)
			VALUES (?,?,?,?,'',?,?,?,?,1,1)`, "rate:rate-window-account:"+orderID, "rate-window-account", "auto_rate", orderID, status, message, attempts, nextRetryAt); insertErr != nil {
			t.Fatal(insertErr)
		}
	}
	// 窗口为 200：先放入 200 个更早的已评价成功订单，把窗口占满。
	for index := 0; index < 200; index++ {
		// orderID 是第 index 个历史已评价订单，时间戳按序递增保证排在新订单之前。
		orderID := fmt.Sprintf("done-%03d", index)
		seed(orderID, fmt.Sprintf("2024-01-01 00:%02d:%02d", index/60, index%60))
		finish(orderID, "success", "", 1, 0)
	}
	// 其余订单均晚于历史订单：新订单、各类终态记录与可重试失败。
	seed("fresh-1", "2024-02-01 00:00:01")
	seed("fresh-2", "2024-02-01 00:00:02")
	seed("review", "2024-02-01 00:00:03")
	finish("review", "needs_review", "人工核对", 1, 0)
	seed("stuck-running", "2024-02-01 00:00:04")
	finish("stuck-running", "running", "", 1, 0)
	// 执行中且刚开始的记录仍归原执行者所有，不得成为候选；开始时间久远的记录是进程中断遗留，可以重新领取。
	seed("active-running", "2024-02-01 00:00:04")
	finish("active-running", "running", "", 1, 0)
	if _, startErr := store.DB.ExecContext(ctx, `UPDATE account_task_runs SET started_at=? WHERE target_id='active-running'`, time.Now().UTC().Unix()); startErr != nil { // startErr 保存开始时间写入错误。
		t.Fatal(startErr)
	}
	seed("no-retry", "2024-02-01 00:00:05")
	finish("no-retry", "failed", NoRetryErrorPrefix+": 超出期限", 1, 0)
	seed("exhausted", "2024-02-01 00:00:06")
	finish("exhausted", "failed", "平台错误", accountTaskMaxAttempts, 0)
	seed("cooling", "2024-02-01 00:00:07")
	finish("cooling", "failed", "平台错误", 1, 4102444800)
	seed("retryable", "2024-02-01 00:00:08")
	finish("retryable", "failed", "平台错误", 1, 1)

	// candidates、candidatesErr 保存窗口内的候选订单；必须只含两个新订单与可重试订单。
	candidates, candidatesErr := store.AccountTasks.DueAutoRateOrderIDs(ctx, "rate-window-account", 200)
	if candidatesErr != nil {
		t.Fatal(candidatesErr)
	}
	// want 是期望的候选集合，按完成时间升序。
	want := []string{"fresh-1", "fresh-2", "stuck-running", "retryable"}
	if !reflect.DeepEqual(candidates, want) {
		t.Fatalf("候选应排除不可再领取的订单: got=%v want=%v", candidates, want)
	}
	// claim 尝试领取指定订单的评价运行并返回是否取得执行权。
	claim := func(orderID string) bool {
		t.Helper()
		// claimed、claimErr 保存领取结果与数据库错误。
		claimed, claimErr := store.AccountTasks.ClaimRun(ctx, AccountTaskRun{RunKey: "rate:rate-window-account:" + orderID, CookieID: "rate-window-account", TaskType: "auto_rate", TargetID: orderID}, time.Now().UTC().Unix())
		if claimErr != nil {
			t.Fatal(claimErr)
		}
		return claimed
	}
	if !claim("stuck-running") || claim("stuck-running") || claim("active-running") {
		t.Fatal("只有进程中断遗留的执行中记录可以重领，且只能领取一次")
	}
}

// TestDueAutoFlowerOrderIDsOnlyReturnsRecentClaimableOrders 验证自动求小红花候选：只取本地确认收货且在 72 小时窗口内的订单，
// 新订单在前；窗口外、时间无法解析、已求花成功或永久失败的订单都不返回；评价运行记录不影响求花候选。
func TestDueAutoFlowerOrderIDsOnlyReturnsRecentClaimableOrders(t *testing.T) {
	// store、cleanup 保存本地迁移数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试共用的数据库上下文。
	ctx := context.Background()
	if created, err := store.Users.Create(ctx, "flower-user", "flower@example.com", "pw"); err != nil || !created { // created、err 保存测试用户初始化结果。
		t.Fatalf("创建测试用户失败: created=%v err=%v", created, err)
	}
	// user、userErr 保存账号归属用户。
	user, userErr := store.Users.GetByUsername(ctx, "flower-user")
	if userErr != nil || user == nil {
		t.Fatalf("读取测试用户失败: %v", userErr)
	}
	if cookieErr := store.Cookies.Save(ctx, "flower-account", "sid=flower", user.ID); cookieErr != nil { // cookieErr 保存账号写入错误。
		t.Fatal(cookieErr)
	}
	// now 是窗口计算使用的固定当前时间。
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	// seed 写入一个已确认收货的订单，completedAt 是确认收货时间文本。
	seed := func(orderID, completedAt string) {
		t.Helper()
		if err := store.Orders.Upsert(ctx, orderID, OrderUpsertOpts{CookieID: "flower-account", OrderStatus: "completed"}); err != nil { // err 保存订单写入错误。
			t.Fatal(err)
		}
		if _, err := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`, completedAt, orderID); err != nil { // err 保存确认收货时间写入错误。
			t.Fatal(err)
		}
	}
	// finish 为订单写入指定任务类型和终态的运行记录。
	finish := func(taskType, orderID, status, message string) {
		t.Helper()
		// insertErr 保存运行记录写入错误。
		if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO account_task_runs
			(run_key,cookie_id,task_type,target_id,run_date,status,error_message,attempt_count,next_retry_at,started_at,finished_at)
			VALUES (?,?,?,?,'',?,?,1,0,1,1)`, taskType+":flower-account:"+orderID, "flower-account", taskType, orderID, status, message); insertErr != nil {
			t.Fatal(insertErr)
		}
	}
	seed("old", now.Add(-73*time.Hour).Format(time.RFC3339Nano))
	seed("recent-1", now.Add(-2*time.Hour).Format(time.RFC3339Nano))
	seed("recent-2", now.Add(-1*time.Hour).Format(time.RFC3339Nano))
	seed("legacy-format", now.Add(-3*time.Hour).Format("2006-01-02 15:04:05"))
	seed("pg-legacy", now.Add(-4*time.Hour).Format("2006-01-02 15:04:05.999999")+"+00")
	seed("pg-offset", now.Add(-5*time.Hour).In(time.FixedZone("CST", 8*3600)).Format("2006-01-02 15:04:05.999999-07:00"))
	seed("garbled", "not-a-time")
	seed("flowered", now.Add(-30*time.Minute).Format(time.RFC3339Nano))
	finish("auto_flower", "flowered", "success", "")
	seed("rejected", now.Add(-40*time.Minute).Format(time.RFC3339Nano))
	finish("auto_flower", "rejected", "failed", NoRetryErrorPrefix+": 平台拒绝")
	seed("rated", now.Add(-50*time.Minute).Format(time.RFC3339Nano))
	finish("auto_rate", "rated", "success", "")
	seed("refunded", now.Add(-10*time.Minute).Format(time.RFC3339Nano))
	if refundErr := store.Orders.Upsert(ctx, "refunded", OrderUpsertOpts{CookieID: "flower-account", HasRefund: true}); refundErr != nil { // refundErr 是写入退款标记的错误。
		t.Fatal(refundErr)
	}
	// rateIDs、rateErr 验证退款订单只从求花候选中排除，卖家评价不受影响。
	rateIDs, rateErr := store.AccountTasks.DueAutoRateOrderIDs(ctx, "flower-account", 200)
	if rateErr != nil || !slices.Contains(rateIDs, "refunded") {
		t.Fatalf("自动评价候选不应排除退款订单: got=%v err=%v", rateIDs, rateErr)
	}

	// candidates、candidatesErr 保存求花候选及查询错误。
	candidates, candidatesErr := store.AccountTasks.DueAutoFlowerOrderIDs(ctx, "flower-account", 200, now)
	if candidatesErr != nil {
		t.Fatal(candidatesErr)
	}
	// want 是期望的候选集合，按确认收货时间倒序。
	want := []string{"rated", "recent-2", "recent-1", "legacy-format", "pg-legacy", "pg-offset"}
	// top2、top2Err 验证 limit 在窗口过滤与按真实时间排序之后才截断。
	top2, top2Err := store.AccountTasks.DueAutoFlowerOrderIDs(ctx, "flower-account", 2, now)
	if top2Err != nil || !reflect.DeepEqual(top2, want[:2]) {
		t.Fatalf("limit 截断错误: got=%v err=%v", top2, top2Err)
	}
	if !reflect.DeepEqual(candidates, want) {
		t.Fatalf("求花候选错误: got=%v want=%v", candidates, want)
	}
	// limited、limitedErr 验证非法 limit 回退到上限而不是报错或返回空集合。
	limited, limitedErr := store.AccountTasks.DueAutoFlowerOrderIDs(ctx, "flower-account", 0, now)
	if limitedErr != nil || !reflect.DeepEqual(limited, want) {
		t.Fatalf("非法 limit 应回退默认上限: got=%v err=%v", limited, limitedErr)
	}
}

// TestDueAutoFlowerOrderIDsRejectionCapHistoryAndInjectedClock 验证求花候选的三条边界：
// 业务拒绝首次失败冷却到期后仍是候选、第二次拒绝后不再返回；超过 200 条窗口外历史订单不挤占近期订单；
// 重试冷却按调用方传入的 now 判断，而不是系统时钟。
func TestDueAutoFlowerOrderIDsRejectionCapHistoryAndInjectedClock(t *testing.T) {
	// store、cleanup 保存本地迁移数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是本测试共用的数据库上下文。
	ctx := context.Background()
	if created, err := store.Users.Create(ctx, "flower-cap-user", "flower-cap@example.com", "pw"); err != nil || !created { // created、err 保存测试用户初始化结果。
		t.Fatalf("创建测试用户失败: created=%v err=%v", created, err)
	}
	// user、userErr 保存账号归属用户。
	user, userErr := store.Users.GetByUsername(ctx, "flower-cap-user")
	if userErr != nil || user == nil {
		t.Fatalf("读取测试用户失败: %v", userErr)
	}
	if cookieErr := store.Cookies.Save(ctx, "flower-cap", "sid=cap", user.ID); cookieErr != nil { // cookieErr 保存账号写入错误。
		t.Fatal(cookieErr)
	}
	// now 是窗口与冷却判断使用的固定当前时间。
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	// seed 写入一个已确认收货订单及其确认收货时间文本。
	seed := func(orderID, completedAt string) {
		t.Helper()
		if err := store.Orders.Upsert(ctx, orderID, OrderUpsertOpts{CookieID: "flower-cap", OrderStatus: "completed"}); err != nil { // err 保存订单写入错误。
			t.Fatal(err)
		}
		if _, err := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`, completedAt, orderID); err != nil { // err 保存时间写入错误。
			t.Fatal(err)
		}
	}
	// run 写入一条求花运行记录。
	run := func(orderID, message string, attempts int, nextRetryAt int64) {
		t.Helper()
		// insertErr 保存运行记录写入错误。
		if _, insertErr := store.DB.ExecContext(ctx, `INSERT INTO account_task_runs
			(run_key,cookie_id,task_type,target_id,run_date,status,error_message,attempt_count,next_retry_at,started_at,finished_at)
			VALUES (?,?,'auto_flower',?,'','failed',?,?,?,1,1)`, "flower:flower-cap:"+orderID, "flower-cap", orderID, message, attempts, nextRetryAt); insertErr != nil {
			t.Fatal(insertErr)
		}
	}
	// 250 条窗口外的历史已完成订单，确认收货时间文本按 RFC3339 排序会排在近期订单之前或交错。
	for index := 0; index < 250; index++ {
		seed(fmt.Sprintf("history-%03d", index), now.AddDate(0, 0, -30).Add(time.Duration(index)*time.Minute).Format("2006-01-02 15:04:05"))
	}
	seed("recent", now.Add(-time.Hour).Format(time.RFC3339Nano))
	seed("rejected-once", now.Add(-2*time.Hour).Format(time.RFC3339Nano))
	run("rejected-once", FlowerRejectedPrefix+": 订单状态未同步", 1, now.Add(-time.Minute).Unix())
	seed("rejected-twice", now.Add(-3*time.Hour).Format(time.RFC3339Nano))
	run("rejected-twice", FlowerRejectedPrefix+": 已求过", 2, now.Add(-time.Minute).Unix())
	seed("cooling", now.Add(-4*time.Hour).Format(time.RFC3339Nano))
	run("cooling", "网络错误", 1, now.Add(time.Hour).Unix())

	// candidates、candidatesErr 是固定 now 下的求花候选。
	candidates, candidatesErr := store.AccountTasks.DueAutoFlowerOrderIDs(ctx, "flower-cap", 5, now)
	// want 是期望候选：近期订单与首次拒绝已过冷却的订单；第二次拒绝与冷却中的订单、全部历史订单都被排除。
	want := []string{"recent", "rejected-once"}
	if candidatesErr != nil || !reflect.DeepEqual(candidates, want) {
		t.Fatalf("求花候选错误: got=%v want=%v err=%v", candidates, want, candidatesErr)
	}
	// later、laterErr 是把 now 推到冷却结束之后的候选：冷却按传入时间判断，cooling 订单应重新出现。
	later, laterErr := store.AccountTasks.DueAutoFlowerOrderIDs(ctx, "flower-cap", 5, now.Add(2*time.Hour))
	// wantLater 是推后 2 小时后的期望候选（各订单仍在 72 小时窗口内）。
	wantLater := []string{"recent", "rejected-once", "cooling"}
	if laterErr != nil || !reflect.DeepEqual(later, wantLater) {
		t.Fatalf("冷却应按传入时间判断: got=%v want=%v err=%v", later, wantLater, laterErr)
	}
}

// TestAccountTaskStoreNoRetryRunIsNotReclaimed 验证账号任务永久失败记录不会被自动或人工入口再次抢占。
func TestAccountTaskStoreNoRetryRunIsNotReclaimed(t *testing.T) {
	// store、cleanup 保存本地迁移数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是账号任务永久失败状态测试使用的数据库上下文。
	ctx := context.Background()
	// user、userErr 保存测试用户初始化结果。
	user, userErr := store.Users.Create(ctx, "no-retry-user", "no-retry-user@example.com", "pw")
	if userErr != nil || !user {
		t.Fatalf("创建测试用户失败: created=%v err=%v", user, userErr)
	}
	// cookieErr 保存测试账号初始化错误。
	if cookieErr := store.Cookies.Save(ctx, "no-retry-cookie", "sid=test", 1); cookieErr != nil {
		t.Fatal(cookieErr)
	}
	// run 描述一条评价任务运行记录。
	run := AccountTaskRun{RunKey: "rate:no-retry-cookie:old-order", CookieID: "no-retry-cookie", TaskType: "auto_rate", TargetID: "old-order"}
	// claimed、claimErr 保存永久失败运行的首次抢占结果。
	claimed, claimErr := store.AccountTasks.ClaimRun(ctx, run, 100)
	if claimErr != nil || !claimed {
		t.Fatalf("首次抢占失败: claimed=%v err=%v", claimed, claimErr)
	}
	// finishErr 保存永久失败终态及不可重试标记的写入错误。
	if finishErr := store.AccountTasks.FinishRun(ctx, run.RunKey, "failed", 0, 1, NoRetryErrorPrefix+": 超出30天的订单不允许评价", 0); finishErr != nil {
		t.Fatal(finishErr)
	}
	// scheduledClaim、scheduledErr 保存自动扫描再次抢占的结果。
	scheduledClaim, scheduledErr := store.AccountTasks.ClaimRun(ctx, run, 101)
	if scheduledErr != nil || scheduledClaim {
		t.Fatalf("永久失败记录不应自动重试: claimed=%v err=%v", scheduledClaim, scheduledErr)
	}
	// manualClaim、manualErr 保存人工立即入口再次抢占的结果。
	manualClaim, manualErr := store.AccountTasks.ClaimRunImmediately(ctx, run, 101)
	if manualErr != nil || manualClaim {
		t.Fatalf("永久失败记录不应被人工入口重新抢占: claimed=%v err=%v", manualClaim, manualErr)
	}
}
