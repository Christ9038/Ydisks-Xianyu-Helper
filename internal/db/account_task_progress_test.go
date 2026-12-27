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
	run := AccountTaskRun{RunKey: "polish:acct:2026-12-27", CookieID: "acct", TaskType: "auto_polish", RunDate: "2026-12-27"}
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
		if pending, pendingErr := tasks.ResumableRunAccounts(ctx, "auto_polish", run.RunDate); pendingErr != nil || len(pending) != 0 {
			t.Fatalf("执行中仍登记续跑: %v err=%v", pending, pendingErr)
		}
		// err 是保存进度的错误。
		if err := tasks.SaveRunProgress(ctx, run.RunKey, 3, 0, []string{"a", "b"}); err != nil {
			t.Fatal(err)
		}
		// err 是写入中断状态的错误。
		if err := tasks.InterruptRun(ctx, run.RunKey, 2, 0, "中断", true); err != nil {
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
	accounts, err := tasks.ResumableRunAccounts(ctx, "auto_polish", run.RunDate)
	if err != nil || !reflect.DeepEqual(accounts, []string{"acct"}) {
		t.Fatalf("accounts=%v err=%v", accounts, err)
	}
	// accounts、err 验证跨日不续跑。
	if accounts, err := tasks.ResumableRunAccounts(ctx, "auto_polish", "2026-12-28"); err != nil || len(accounts) != 0 {
		t.Fatalf("跨日 accounts=%v err=%v", accounts, err)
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
	// err 是数据库关闭后的查询错误。
	if _, err := tasks.ResumableRunAccounts(ctx, "auto_polish", run.RunDate); err == nil {
		t.Fatal("数据库关闭后应返回错误")
	}
}
