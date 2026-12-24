package db

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

// TestMarkBargainReadyOverridesUnfinishedStages 验证最终待发货事实能覆盖未成功的免拼阶段，且不会再次领取免拼。
func TestMarkBargainReadyOverridesUnfinishedStages(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	// stage 读取指定订单的阶段状态。
	stage := func(orderID string) string {
		t.Helper()
		// status 是当前阶段状态。
		var status string
		if err := store.DB.QueryRowContext(ctx, `SELECT status FROM bargain_free_shipping_stages WHERE order_id=?`, orderID).Scan(&status); err != nil { // err 保存读取错误。
			t.Fatal(err)
		}
		return status
	}
	// finish 是免拼请求的收口状态，空串表示仍在执行。
	for _, finish := range []string{"", "failed", "needs_review"} {
		// orderID 是按收口状态区分的订单。
		orderID := "bargain-" + finish
		if claimed, err := store.Automation.ClaimBargainFreeShipping(ctx, orderID, "acc"); err != nil || !claimed { // claimed、err 是领取结果。
			t.Fatalf("领取免拼失败: %v %v", claimed, err)
		}
		if finish != "" {
			if err := store.Automation.FinishBargainFreeShipping(ctx, orderID, "acc", finish); err != nil { // err 保存收口错误。
				t.Fatal(err)
			}
		}
		if err := store.Automation.MarkBargainReady(ctx, orderID, "acc"); err != nil || stage(orderID) != "ready" { // err 保存标记错误。
			t.Fatalf("%q 应推进为 ready: %v %s", finish, err, stage(orderID))
		}
		if claimed, err := store.Automation.ClaimBargainFreeShipping(ctx, orderID, "acc"); err != nil || claimed { // claimed、err 是重复领取结果。
			t.Fatalf("ready 后不得再次免拼: %v %v", claimed, err)
		}
	}
	// 免拼请求晚于最终卡片返回时，更新的事实已经存在，收口视为完成且不覆盖。
	if err := store.Automation.FinishBargainFreeShipping(ctx, "bargain-", "acc", "failed"); err != nil || stage("bargain-") != "ready" { // err 应为空。
		t.Fatalf("不得覆盖最终待发货: %v", err)
	}
	if claimed, err := store.Automation.ClaimBargainFreeShipping(ctx, "done", "acc"); err != nil || !claimed { // claimed、err 是领取结果。
		t.Fatal(err)
	}
	if err := store.Automation.FinishBargainFreeShipping(ctx, "done", "acc", "succeeded"); err != nil { // err 保存收口错误。
		t.Fatal(err)
	}
	if err := store.Automation.MarkBargainReady(ctx, "done", "acc"); err != nil || stage("done") != "succeeded" { // err 保存标记错误。
		t.Fatalf("成功阶段应保持不变: %v", err)
	}
	if err := store.Automation.FinishBargainFreeShipping(ctx, "done", "acc", "failed"); !errors.Is(err, sql.ErrNoRows) { // err 应提示没有收口权。
		t.Fatalf("历史终态不得被覆盖: %v", err)
	}
}

// TestUpdateRunSnapshotRequiresCurrentAttempt 验证只有当前代次且动作未开始的运行可以更新快照。
func TestUpdateRunSnapshotRequiresCurrentAttempt(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	if err := store.Automation.UpdateRunSnapshot(ctx, 404, 1, "{}"); !errors.Is(err, ErrAutomationRunLeaseLost) { // err 应提示归属失效。
		t.Fatalf("不存在的运行应报归属失效: %v", err)
	}
}

// newReviewAccounts 创建两个用户各自拥有的账号 mine 与 other，返回两个用户标识。
func newReviewAccounts(t *testing.T, store *Store) (int64, int64) {
	t.Helper()
	// ctx 是数据库上下文。
	ctx := context.Background()
	// ids 按 mine、other 顺序保存用户标识。
	ids := make([]int64, 0, 2)
	// name 同时作为用户名与账号标识。
	for _, name := range []string{"mine", "other"} {
		if created, err := store.Users.Create(ctx, name, name+"@example.com", "pw"); err != nil || !created { // created、err 是用户创建结果。
			t.Fatalf("创建用户失败: %v %v", created, err)
		}
		// user、err 是刚创建的用户。
		user, err := store.Users.GetByUsername(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Cookies.Save(ctx, name, "sid="+name, user.ID); err != nil { // err 保存账号写入错误。
			t.Fatal(err)
		}
		ids = append(ids, user.ID)
	}
	return ids[0], ids[1]
}

// TestMarkReadRequiresOwnership 验证其他用户不能把不属于自己的会话消息标为已读。
func TestMarkReadRequiresOwnership(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	// owner、stranger 是账号所有者与无关用户。
	owner, stranger := newReviewAccounts(t, store)
	if _, _, err := store.Chats.SaveMessage(ctx, ChatSession{CookieID: "mine", ChatID: "c"}, ChatMessage{CookieID: "mine", ChatID: "c", MessageKey: "m", Direction: "incoming", MessageType: "text", Content: "你好"}, true); err != nil { // err 保存消息写入错误。
		t.Fatal(err)
	}
	// want 按调用者给出标记后的期望未读数。
	for _, step := range []struct {
		userID int64
		want   int
	}{{stranger, 1}, {owner, 0}} {
		if err := store.Chats.MarkRead(ctx, step.userID, "mine", "c"); err != nil { // err 保存标记错误。
			t.Fatal(err)
		}
		if count, err := store.Chats.CountUnreadUserMessages(ctx, "mine", "c"); err != nil || count != step.want { // count、err 是未读数与读取错误。
			t.Fatalf("user=%d count=%d want=%d err=%v", step.userID, count, step.want, err)
		}
	}
}

// TestSoftDeleteMissingIgnoresOrdersCreatedDuringSync 验证同步开始后到达的订单不会被当成平台已删除。
func TestSoftDeleteMissingIgnoresOrdersCreatedDuringSync(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	newReviewAccounts(t, store)
	// startedAt 是模拟的同步开始时间。
	startedAt := time.Now().UTC().Add(-time.Minute)
	// orderID、createdAt 是订单及其下单时间。
	for orderID, createdAt := range map[string]time.Time{"before": startedAt.Add(-time.Hour), "during": startedAt.Add(10 * time.Second)} {
		if err := store.Orders.Upsert(ctx, orderID, OrderUpsertOpts{CookieID: "mine", OrderStatus: "pending_ship"}); err != nil { // err 保存订单写入错误。
			t.Fatal(err)
		}
		if _, err := store.DB.ExecContext(ctx, `UPDATE orders SET created_at=? WHERE order_id=?`, createdAt.Format(time.DateTime), orderID); err != nil { // err 保存时间改写错误。
			t.Fatal(err)
		}
	}
	// deleted、err 是清理数量与错误。
	deleted, err := store.Orders.SoftDeleteMissingForCookie(ctx, "mine", nil, startedAt.Add(-24*time.Hour), startedAt)
	if err != nil || deleted != 1 {
		t.Fatalf("deleted=%d err=%v", deleted, err)
	}
	// deletedDuring 是同步期间新到订单的删除标记。
	var deletedDuring sql.NullString
	if err := store.DB.QueryRowContext(ctx, `SELECT deleted_at FROM orders WHERE order_id='during'`).Scan(&deletedDuring); err != nil || deletedDuring.String != "" { // err 保存读取错误。
		t.Fatalf("新到订单被误删: %v %v", deletedDuring, err)
	}
}

// TestUndecryptableRowDoesNotBlockOthers 验证单个账号密文损坏时其余账号仍可加载，全部损坏时报错。
func TestUndecryptableRowDoesNotBlockOthers(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	newReviewAccounts(t, store)
	// corrupt 把指定账号的密文改写为无法解密的内容。
	corrupt := func(id string) {
		t.Helper()
		if _, err := store.DB.ExecContext(ctx, `UPDATE cookies SET value='enc:v1:broken' WHERE id=?`, id); err != nil { // err 保存改写错误。
			t.Fatal(err)
		}
	}
	corrupt("other")
	// credentials、err 是运行时凭证列表。
	credentials, err := store.Cookies.ListEnabledRuntimeCredentials(ctx)
	if err != nil || len(credentials) != 1 || credentials[0].ID != "mine" {
		t.Fatalf("应跳过损坏账号: count=%d err=%v", len(credentials), err)
	}
	// accounts、renewErr 是续期账号列表。
	accounts, renewErr := store.Cookies.ActiveRenewalRuntimeAccounts(ctx)
	if renewErr != nil || len(accounts) != 1 {
		t.Fatalf("续期应跳过损坏账号: count=%d err=%v", len(accounts), renewErr)
	}
	corrupt("mine")
	if _, err := store.Cookies.ListEnabledRuntimeCredentials(ctx); err == nil { // err 应提示密钥不可用。
		t.Fatal("全部无法解密时应报错")
	}
	if _, err := store.Cookies.ActiveRenewalRuntimeAccounts(ctx); err == nil { // err 应提示密钥不可用。
		t.Fatal("全部无法解密时续期应报错")
	}
}

// TestRefreshJobQueuedIsRecoverable 验证创建后始终没有启动的排队任务到期后可以被恢复扫描接管。
func TestRefreshJobQueuedIsRecoverable(t *testing.T) {
	// store、cleanup 是测试数据库及其释放函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是数据库上下文。
	ctx := context.Background()
	// owner 是任务所属用户。
	owner, _ := newReviewAccounts(t, store)
	// now 是恢复扫描时间。
	now := time.Now().UTC().Unix()
	if err := store.OrderRefreshJobs.Create(ctx, &OrderRefreshJob{ID: "job", UserID: owner, LeaseExpiresAt: now - 1}); err != nil { // err 保存创建错误。
		t.Fatal(err)
	}
	// jobs、err 是可恢复任务。
	jobs, err := store.OrderRefreshJobs.Recoverable(ctx, now, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("排队任务应可恢复: %v %v", jobs, err)
	}
	if requeued, err := store.OrderRefreshJobs.RequeueExpired(ctx, "job", now); err != nil || !requeued { // requeued、err 是重新入队结果。
		t.Fatalf("重新入队失败: %v %v", requeued, err)
	}
	// 重新入队后若领取失败，下一轮仍能扫描到。
	if again, err := store.OrderRefreshJobs.Recoverable(ctx, now+1, 10); err != nil || len(again) != 1 { // again、err 是下一轮候选。
		t.Fatalf("重新入队后不得丢失: %v %v", again, err)
	}
}
