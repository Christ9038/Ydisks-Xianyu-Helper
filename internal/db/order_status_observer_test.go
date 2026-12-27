package db

import (
	"context"
	"errors"
	"testing"
)

// TestOrderEnteredRefundOrCancel 验证仅从已知非退款态首次进入退款中或已取消状态时才会触发通知。
func TestOrderEnteredRefundOrCancel(t *testing.T) {
	// cases 定义状态迁移前后的组合与是否应触发的预期。
	cases := []struct {
		// name 是用例名称。
		name string
		// oldStatus 是迁移前状态。
		oldStatus string
		// newStatus 是迁移后状态。
		newStatus string
		// want 是是否触发通知的预期结果。
		want bool
	}{
		{name: "空旧状态不触发", oldStatus: "", newStatus: "refunding", want: false},
		{name: "未知旧状态首次导入不触发", oldStatus: "unknown", newStatus: "refunding", want: false},
		{name: "未知旧状态取消不触发", oldStatus: "unknown", newStatus: "cancelled", want: false},
		{name: "已发货进入退款中触发", oldStatus: "shipped", newStatus: "refunding", want: true},
		{name: "待发货进入已取消触发", oldStatus: "pending_ship", newStatus: "cancelled", want: true},
		{name: "重复退款中不触发", oldStatus: "refunding", newStatus: "refunding", want: false},
		{name: "退款中变已取消触发", oldStatus: "refunding", newStatus: "cancelled", want: true},
		{name: "已取消变退款中不触发", oldStatus: "cancelled", newStatus: "refunding", want: false},
		{name: "已完成不触发", oldStatus: "shipped", newStatus: "completed", want: false},
	}
	// tc 保存当前状态迁移用例。
	for _, tc := range cases {
		// got 保存实际判定结果。
		if got := orderEnteredRefundOrCancel(tc.oldStatus, tc.newStatus); got != tc.want {
			t.Errorf("%s: orderEnteredRefundOrCancel(%q, %q) = %v, want %v", tc.name, tc.oldStatus, tc.newStatus, got, tc.want)
		}
	}
}

// TestOrderStatusObserverTransactionSafety 验证 Upsert 提交触发通知、UpsertMany 仅提交后触发且事务回滚绝不误发。
func TestOrderStatusObserverTransactionSafety(t *testing.T) {
	// store、cleanup 提供隔离测试库与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制同步数据库操作。
	ctx := context.Background()
	// 预置用户与账号满足 orders.cookie_id 外键约束。
	// err 保存用户预置错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (1, 'tester', 'tester@example.com', 'hash')`); err != nil {
		t.Fatalf("预置测试用户失败: %v", err)
	}
	// err 保存账号预置错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, value, user_id) VALUES ('acc-1', 'c1', 1), ('acc-2', 'c2', 1)`); err != nil {
		t.Fatalf("预置测试账号失败: %v", err)
	}
	// events 收集观察者实际收到的状态变更记录。
	var events []OrderStatusChange
	store.Orders.SetStatusObserver(func(change OrderStatusChange) {
		events = append(events, change)
	})

	// 首见直接写入 refunding（unknown -> refunding）以首次同步标记回调，由接收方决定是否提醒。
	if err := store.Orders.Upsert(ctx, "ord-hist", OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "refunding"}); err != nil {
		t.Fatalf("写入历史订单失败: %v", err)
	}
	if len(events) != 1 || !events[0].Imported {
		t.Fatalf("首见退款订单应标记为首次同步，实际=%+v", events)
	}
	events = nil

	// 已存在订单从 shipped 进入 refunding 应触发一次。
	// err 保存订单初始化写入错误。
	if err := store.Orders.Upsert(ctx, "ord-live", OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "shipped"}); err != nil {
		t.Fatalf("初始化订单失败: %v", err)
	}
	// err 保存退款中状态更新错误。
	if err := store.Orders.Upsert(ctx, "ord-live", OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "refunding", Amount: "18.00"}); err != nil {
		t.Fatalf("更新订单为退款中失败: %v", err)
	}
	if len(events) != 1 || events[0].OrderID != "ord-live" || events[0].NewStatus != "refunding" || events[0].Imported || events[0].Version <= 1 {
		t.Fatalf("预期 ord-live 触发退款中通知，实际=%+v", events)
	}

	// UpsertTx 未提交且显式回滚时，绝不能触发观察者。
	if err := store.Orders.Upsert(ctx, "ord-tx", OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "pending_ship"}); err != nil {
		t.Fatalf("初始化事务测试订单失败: %v", err)
	}
	// tx、err 保存待回滚事务及开启错误。
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("开启事务失败: %v", err)
	}
	// err 保存事务内订单更新错误。
	if err := store.Orders.UpsertTx(ctx, tx, "ord-tx", OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "cancelled"}); err != nil {
		_ = tx.Rollback()
		t.Fatalf("事务内写入失败: %v", err)
	}
	// err 保存事务回滚错误。
	if err := tx.Rollback(); err != nil {
		t.Fatalf("回滚事务失败: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("事务回滚后不应触发观察者，实际收到 %d 条", len(events))
	}

	// UpsertMany 整批中第二条归属冲突导致回滚时，第一条退款迁移也不得触发。
	// err 保存冲突订单预置错误。
	if err := store.Orders.Upsert(ctx, "ord-other", OrderUpsertOpts{CookieID: "acc-2", OrderStatus: "pending_ship"}); err != nil {
		t.Fatalf("初始化冲突订单失败: %v", err)
	}
	// err 保存预期触发回滚的批量写入错误。
	if err := store.Orders.UpsertMany(ctx, []BatchOrderUpsert{
		{OrderID: "ord-tx", Options: OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "cancelled"}},
		{OrderID: "ord-other", Options: OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "cancelled"}},
	}); err == nil {
		t.Fatal("预期跨账号批量写入失败并回滚")
	}
	if len(events) != 1 {
		t.Fatalf("批量事务回滚后不应触发任何观察者，实际收到 %d 条", len(events))
	}

	// UpsertMany 全部合法并提交成功后应触发一次。
	if err := store.Orders.UpsertMany(ctx, []BatchOrderUpsert{
		{OrderID: "ord-tx", Options: OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "cancelled"}},
	}); err != nil {
		t.Fatalf("批量提交订单失败: %v", err)
	}
	if len(events) != 2 || events[1].OrderID != "ord-tx" || events[1].NewStatus != "cancelled" {
		t.Fatalf("批量提交成功后应触发取消通知，实际=%+v", events)
	}
}

// TestOrderStatusObserverFiresAfterUnitOfWorkCommit 验证订单同步所用的事务写入路径在提交后才触发观察者，回滚时不触发。
func TestOrderStatusObserverFiresAfterUnitOfWorkCommit(t *testing.T) {
	// store、cleanup 提供隔离测试库与关闭函数。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制同步数据库操作。
	ctx := context.Background()
	// err 是预置测试用户的错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO users (id, username, email, password_hash) VALUES (1, 'tester', 'tester@example.com', 'hash')`); err != nil {
		t.Fatalf("预置测试用户失败: %v", err)
	}
	// err 是预置测试账号的错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO cookies (id, value, user_id) VALUES ('acc-1', 'c1', 1)`); err != nil {
		t.Fatalf("预置测试账号失败: %v", err)
	}
	// events 收集观察者收到的状态迁移事实。
	var events []OrderStatusChange
	store.Orders.SetStatusObserver(func(change OrderStatusChange) { events = append(events, change) })
	// err 是初始化订单写入的错误。
	if err := store.Orders.Upsert(ctx, "ord-uow", OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "shipped"}); err != nil {
		t.Fatalf("初始化订单失败: %v", err)
	}
	// rollbackErr 是回调主动失败导致整个事务回滚的错误。
	rollbackErr := store.OrderWrites.WithTransaction(ctx, func(transaction *OrderWriteTransaction) error {
		// err 是事务内批量写入的错误。
		if err := transaction.UpsertOrders(ctx, []BatchOrderUpsert{{OrderID: "ord-uow", Options: OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "refunding"}}}); err != nil {
			return err
		}
		return errors.New("模拟回调失败")
	})
	if rollbackErr == nil || len(events) != 0 {
		t.Fatalf("回滚事务不应触发观察者：err=%v events=%d", rollbackErr, len(events))
	}
	// commitErr 是成功提交的事务写入结果。
	commitErr := store.OrderWrites.WithTransaction(ctx, func(transaction *OrderWriteTransaction) error {
		return transaction.UpsertOrders(ctx, []BatchOrderUpsert{{OrderID: "ord-uow", Options: OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "refunding"}}})
	})
	if commitErr != nil || len(events) != 1 || events[0].NewStatus != "refunding" {
		t.Fatalf("提交后应触发一次观察者：err=%v events=%+v", commitErr, events)
	}
	// singleErr 验证单条 UpsertOrder 路径同样在提交后触发。
	singleErr := store.OrderWrites.WithTransaction(ctx, func(transaction *OrderWriteTransaction) error {
		return transaction.UpsertOrder(ctx, "ord-uow", OrderUpsertOpts{CookieID: "acc-1", OrderStatus: "cancelled"})
	})
	if singleErr != nil || len(events) != 2 || events[1].OldStatus != "refunding" || events[1].Version <= events[0].Version {
		t.Fatalf("退款中进入已取消应再触发一次：err=%v events=%d", singleErr, len(events))
	}
}
