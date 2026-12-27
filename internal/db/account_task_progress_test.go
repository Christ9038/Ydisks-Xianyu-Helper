package db

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"
)

// TestAccountTaskProgressLifecycle 验证进度保存、中断退回执行次数、续跑登记与重领后保留已完成目标。
func TestAccountTaskProgressLifecycle(t *testing.T) {
	// store、cleanup 是本地迁移数据库及释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是仓储测试上下文。
	ctx := context.Background()
	// err 是夹具写入错误。
	if _, err := store.Users.Create(ctx, "progress", "progress@example.com", "pw"); err != nil {
		t.Fatal(err)
	}
	// user、userErr 是账号归属用户及读取错误。
	user, userErr := store.Users.GetByUsername(ctx, "progress")
	if userErr != nil {
		t.Fatal(userErr)
	}
	// err 是账号写入错误。
	if err := store.Cookies.Save(ctx, "acct", "sid=test", user.ID); err != nil {
		t.Fatal(err)
	}
	// tasks 是被测仓储。
	tasks := store.AccountTasks
	// run 是当日擦亮运行。
	run := AccountTaskRun{RunKey: "polish:acct:2026-12-27", CookieID: "acct", TaskType: "auto_polish", RunDate: "2026-12-27", AutoResume: true}
	// err 是不存在的运行应返回的错误。
	if _, err := tasks.RunProgress(ctx, run.RunKey); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("缺失运行 err=%v", err)
	}
	// round 重复中断，次数超过重试上限仍必须可以继续领取。
	for round := 0; round < accountTaskMaxAttempts+2; round++ {
		// claimed、err 是领取结果。
		claimed, err := tasks.ClaimRun(ctx, run, 100)
		if err != nil || !claimed {
			t.Fatalf("round=%d claimed=%v err=%v", round, claimed, err)
		}
		// pending、pendingErr 是执行期间的续跑登记，领取时必须已清除。
		if pending, pendingErr := tasks.ResumableRunAccounts(ctx, "auto_polish", run.RunDate, 100); pendingErr != nil || len(pending) != 0 {
			t.Fatalf("执行中仍登记续跑: %v err=%v", pending, pendingErr)
		}
		// err 是保存进度的错误。
		if err := tasks.SaveRunProgress(ctx, run.RunKey, 3, 0, []string{"a", "b"}); err != nil {
			t.Fatal(err)
		}
		// err 是写入中断状态的错误。
		if err := tasks.InterruptRun(ctx, run.RunKey, 2, 0, "中断"); err != nil {
			t.Fatal(err)
		}
	}
	// err 是终态记录上迟到进度的写入错误；该写入不得生效。
	if err := tasks.SaveRunProgress(ctx, run.RunKey, 9, 9, nil); err != nil {
		t.Fatal(err)
	}
	// progress、err 是中断后的进度。
	progress, err := tasks.RunProgress(ctx, run.RunKey)
	if err != nil || progress.Status != "failed" || !reflect.DeepEqual(progress.CompletedTargets, []string{"a", "b"}) {
		t.Fatalf("progress=%+v err=%v", progress, err)
	}
	// runs、err 是历史记录。
	runs, err := tasks.RecentRuns(ctx, "acct", 1)
	if err != nil || len(runs) != 1 || runs[0].TotalCount != 3 || runs[0].SuccessCount != 2 || runs[0].AttemptCount != 0 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	// accounts、err 是当日待续跑账号。
	accounts, err := tasks.ResumableRunAccounts(ctx, "auto_polish", run.RunDate, 100)
	if err != nil || !reflect.DeepEqual(accounts, []string{"acct"}) {
		t.Fatalf("accounts=%v err=%v", accounts, err)
	}
	// accounts、err 验证跨日不续跑。
	if accounts, err := tasks.ResumableRunAccounts(ctx, "auto_polish", "2026-12-28", 100); err != nil || len(accounts) != 0 {
		t.Fatalf("跨日 accounts=%v err=%v", accounts, err)
	}
	// AutoResume 为 false 的后续领取不得清除已登记的续跑。
	run.AutoResume = false
	// claimed、err 是普通领取结果。
	if claimed, err := tasks.ClaimRun(ctx, run, 100); err != nil || !claimed {
		t.Fatalf("claimed=%v err=%v", claimed, err)
	}
	// recovered、err 是异常退出遗留运行的恢复结果，只影响指定任务类型。
	if recovered, err := tasks.RecoverOrphanedRuns(ctx, "auto_rate", "x", 101); err != nil || recovered != 0 {
		t.Fatalf("recovered=%d err=%v", recovered, err)
	}
	// recovered、err 是本进程已领取运行的处理结果，不得被当作遗留。
	if recovered, err := tasks.RecoverOrphanedRuns(ctx, "auto_polish", "x", 100); err != nil || recovered != 0 {
		t.Fatalf("recovered=%d err=%v", recovered, err)
	}
	// recovered、err 是擦亮运行的恢复结果。
	if recovered, err := tasks.RecoverOrphanedRuns(ctx, "auto_polish", "异常退出", 101); err != nil || recovered != 1 {
		t.Fatalf("recovered=%d err=%v", recovered, err)
	}
	// pending 返回时间 now 可续跑的账号数。
	pending := func(now int64) int {
		// accounts、err 是查询结果。
		accounts, err := tasks.ResumableRunAccounts(ctx, "auto_polish", run.RunDate, now)
		if err != nil {
			t.Fatal(err)
		}
		return len(accounts)
	}
	if pending(100) != 1 {
		t.Fatal("异常退出的运行应可续跑")
	}
	// attempt 持续普通失败直到达到次数上限；每次都必须等到重试时间。
	for attempt := 2; attempt <= accountTaskMaxAttempts; attempt++ {
		// claimed、err 是到期后的领取结果。
		if claimed, err := tasks.ClaimRun(ctx, run, int64(attempt*1000)); err != nil || !claimed {
			t.Fatalf("attempt=%d claimed=%v err=%v", attempt, claimed, err)
		}
		// err 是写入失败终态的错误。
		if err := tasks.FinishRun(ctx, run.RunKey, "failed", 2, 1, "失败", int64(attempt*1000+500)); err != nil {
			t.Fatal(err)
		}
		if pending(int64(attempt*1000)) != 0 && attempt < accountTaskMaxAttempts {
			t.Fatal("未到重试时间不应续跑")
		}
		// want 是到期后的可续跑数，次数用尽后为 0。
		want := 1
		if attempt == accountTaskMaxAttempts {
			want = 0
		}
		if got := pending(int64(attempt*1000 + 500)); got != want { // got 是到期后的可续跑数。
			t.Fatalf("attempt=%d pending=%d want=%d", attempt, got, want)
		}
	}
	// err 是成功终态的写入错误；成功必须清除续跑登记。
	if err := tasks.FinishRun(ctx, run.RunKey, "success", 3, 0, "", 0); err != nil {
		t.Fatal(err)
	}
	// flag 是持久化的续跑标记。
	var flag int
	// err 是读取标记的错误。
	if err := tasks.DB.QueryRowContext(ctx, `SELECT resume_pending FROM account_task_runs`).Scan(&flag); err != nil || flag != 0 {
		t.Fatalf("flag=%d err=%v", flag, err)
	}
	// err 是写入损坏进度的错误。
	if _, err := tasks.DB.ExecContext(ctx, `UPDATE account_task_runs SET completed_targets='{'`); err != nil {
		t.Fatal(err)
	}
	// err 是解析损坏进度的错误。
	if _, err := tasks.RunProgress(ctx, run.RunKey); err == nil {
		t.Fatal("损坏的进度应返回错误")
	}
	store.DB.Close()
	// err 是数据库关闭后的恢复错误。
	if _, err := tasks.RecoverOrphanedRuns(ctx, "auto_polish", "x", 101); err == nil {
		t.Fatal("数据库关闭后恢复应返回错误")
	}
	// err 是数据库关闭后的查询错误。
	if _, err := tasks.ResumableRunAccounts(ctx, "auto_polish", run.RunDate, 100); err == nil {
		t.Fatal("数据库关闭后应返回错误")
	}
}
