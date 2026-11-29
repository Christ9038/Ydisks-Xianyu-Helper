package automation

import (
	"context"
	"testing"
)

// TestRecoveryQuarantinesRunOfDeletedRule 经 t 验证已随商品删除规则上的可恢复运行转为人工核对，不执行动作。
func TestRecoveryQuarantinesRunOfDeletedRule(t *testing.T) {
	// ctx 是本地恢复调用上下文。
	ctx := context.Background()
	// store、cleanup 提供隔离数据库。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// task 与运行身份一致的虚构快照。
	task := Task{AccountID: "cid", TriggerType: TriggerBuyerReviewed, OrderID: "recovery-deleted", ChatID: "chat", BuyerID: "buyer"}
	// runID 是待恢复运行。
	runID := seedRecoverableSchedulerRun(t, store, ctx, "deleted", task)
	execGapSQL(t, store, `UPDATE automation_rules SET deleted_at=CURRENT_TIMESTAMP, enabled=0`)
	// err 保存恢复扫描错误。
	if err := (&Scheduler{center: New(store, nil, nil)}).runRecoveryTasks(ctx); err != nil {
		t.Fatal(err)
	}
	// run、err 是隔离后的运行。
	run, err := store.Automation.GetRun(ctx, runID)
	if err != nil || run.Status != "needs_review" || run.SentCount != 0 {
		t.Fatalf("run=%+v err=%v", run, err)
	}
}
