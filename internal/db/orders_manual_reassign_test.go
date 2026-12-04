package db

import (
	"context"
	"errors"
	"testing"
)

// TestManualReassignOwnershipMovesRunsAndGuardsWhenDelivered 验证已发卡订单改挂会迁移运行并写入守卫。
func TestManualReassignOwnershipMovesRunsAndGuardsWhenDelivered(t *testing.T) {
	// store、cleanup 是独立 SQLite。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本用例数据库操作生命周期。
	ctx := context.Background()
	// userID、buyerCookie 是同管理员下的买家侧错绑账号。
	userID, buyerCookie := seedAccount(t, store)
	// err 是卖家账号创建错误。
	if err := store.Cookies.CreateOwned(ctx, "seller-acc", "fixture", userID); err != nil {
		t.Fatal(err)
	}
	// err 是卖家商品写入错误。
	if err := store.Items.UpsertBasic(ctx, &ItemInfoRow{CookieID: "seller-acc", ItemID: "item-1", ItemTitle: "卖家商品"}); err != nil {
		t.Fatal(err)
	}
	// err 是错绑订单写入错误。
	if err := store.Orders.Upsert(ctx, "order-reassign", OrderUpsertOpts{
		CookieID: buyerCookie, ItemID: "item-1", BuyerID: "external-buyer", OrderStatus: "pending_ship", Amount: "9.90", Quantity: "1", ChatID: "buyer-chat",
	}); err != nil {
		t.Fatal(err)
	}
	// order、getErr 保存改挂前版本。
	order, getErr := store.Orders.Get(ctx, "order-reassign")
	if getErr != nil {
		t.Fatal(getErr)
	}
	// err 是自动化规则夹具写入错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO automation_rules(user_id,cookie_id,name,trigger_type) VALUES(?,?,'fixture','paid')`, userID, buyerCookie); err != nil {
		t.Fatal(err)
	}
	// err 是已成功发卡运行夹具写入错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO automation_runs(rule_id,cookie_id,order_id,trigger_type,trigger_key,status,sent_count)
		SELECT id,?,?, 'order_paid','k','success',1 FROM automation_rules WHERE cookie_id=?`, buyerCookie, "order-reassign", buyerCookie); err != nil {
		t.Fatal(err)
	}

	// result、err 是改挂结果。
	result, err := store.Orders.ManualReassignOwnership(ctx, userID, "order-reassign", "seller-acc", order.Version)
	if err != nil || result.NewCookieID != "seller-acc" || !result.CardsAlreadyDelivered {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	// moved、movedErr 保存改挂后订单。
	moved, movedErr := store.Orders.Get(ctx, "order-reassign")
	if movedErr != nil || moved.CookieID != "seller-acc" || moved.ChatID != "" || moved.Version != order.Version+1 {
		t.Fatalf("moved=%+v err=%v", moved, movedErr)
	}
	// runCookie 保存迁移后的运行账号。
	var runCookie string
	// scanErr 是运行账号扫描错误。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT cookie_id FROM automation_runs WHERE order_id=?`, "order-reassign").Scan(&runCookie); scanErr != nil || runCookie != "seller-acc" {
		t.Fatalf("runCookie=%q err=%v", runCookie, scanErr)
	}
	// guardCount 保存守卫数量（新旧账号各一条）。
	var guardCount int
	// scanErr 是守卫计数扫描错误。
	if scanErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM order_automation_guards WHERE order_id=?`, "order-reassign").Scan(&guardCount); scanErr != nil || guardCount != 2 {
		t.Fatalf("guardCount=%d err=%v", guardCount, scanErr)
	}
	// hasTrace、traceErr 验证改挂后仍能按订单号看到履约痕迹。
	hasTrace, traceErr := store.Orders.HasOrderDeliveryTrace(ctx, "order-reassign")
	if traceErr != nil || !hasTrace {
		t.Fatalf("hasTrace=%v err=%v", hasTrace, traceErr)
	}
}

// TestManualReassignOwnershipRejectsSameTarget 验证目标与当前账号相同时冲突。
func TestManualReassignOwnershipRejectsSameTarget(t *testing.T) {
	// store、cleanup 是独立 SQLite。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本用例数据库操作生命周期。
	ctx := context.Background()
	// userID、cookieID 是唯一归属账号。
	userID, cookieID := seedAccount(t, store)
	// err 是同账号订单写入错误。
	if err := store.Orders.Upsert(ctx, "order-same", OrderUpsertOpts{CookieID: cookieID, ItemID: "i", BuyerID: "b", OrderStatus: "pending_ship"}); err != nil {
		t.Fatal(err)
	}
	// order 保存当前版本供 CAS。
	order, _ := store.Orders.Get(ctx, "order-same")
	// err 是改挂到同一账号时应返回的冲突。
	_, err := store.Orders.ManualReassignOwnership(ctx, userID, "order-same", cookieID, order.Version)
	if !errors.Is(err, ErrOrderConflict) {
		t.Fatalf("err=%v", err)
	}
}
