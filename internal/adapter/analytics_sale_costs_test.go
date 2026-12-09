package adapter

import (
	"context"
	"testing"

	analyticsapp "xianyu-go/internal/application/analytics"
	"xianyu-go/internal/db"
)

// assertSaleCostsScenario 在 store 上写入订单与售出台账，验证 QuerySaleCosts 按订单汇总成本、遵守状态与日期范围、
// 跳过零成本记录，并排除其他用户的同号台账；userID 必须非零。SQLite 与外部方言共用该场景。
func assertSaleCostsScenario(t *testing.T, store *db.Store, userID int64) {
	t.Helper()
	// ctx 限制本场景所有数据库操作的生命周期。
	ctx := context.Background()
	// orders 是销售口径内外的订单：已发货、已取消、待发货、范围外的已完成。
	orders := []struct{ id, status, createdAt string }{
		{"cost-ship", "shipped", "2025-03-02 10:00:00"}, {"cost-cancel", "cancelled", "2025-03-02 11:00:00"},
		{"cost-pending", "pending_ship", "2025-03-02 12:00:00"}, {"cost-old", "completed", "2020-01-01 00:00:00"},
	}
	// order 是当前写入的订单。
	for _, order := range orders {
		// err 是订单写入错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,amount,order_status,cookie_id,created_at) VALUES (?,?,?,?,?,?)`,
			order.id, "item-1", "9.90", order.status, "cid", order.createdAt); err != nil {
			t.Fatal(err)
		}
	}
	// otherUser 是另一用户的标识，用于验证同号台账隔离。
	otherUser := userID + 1000
	// records 是售出台账：同一订单两条成本、一条零成本、其他用户的同号记录与不计入的订单。
	records := []struct {
		// user、order、cost 是台账所属用户、订单号与成本快照（分）。
		user  int64
		order string
		cost  int64
	}{
		{userID, "cost-ship", 120}, {userID, "cost-ship", 30}, {userID, "cost-ship", 0}, {otherUser, "cost-ship", 999},
		{userID, "cost-cancel", 40}, {userID, "cost-pending", 70}, {userID, "cost-old", 80},
	}
	// record 是当前写入的台账。
	for _, record := range records {
		// err 是台账写入错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO card_sale_records (user_id,card_id,content,status,cookie_id,order_id,created_at,cost_cents) VALUES (?,?,?,?,?,?,?,?)`,
			record.user, 1, "k", "sold", "cid", record.order, 1, record.cost); err != nil {
			t.Fatal(err)
		}
	}
	// filter 是 2025-03 的销售口径查询条件。
	filter := analyticsapp.Filter{UserID: userID, StartAt: "2025-03-01 00:00:00", EndBefore: "2025-04-01 00:00:00", Statuses: []string{"shipped", "completed", "cancelled"}}
	// costs、err 是按订单汇总的成本。
	costs, err := NewAnalyticsRepository(store).QuerySaleCosts(ctx, filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(costs) != 2 || costs["cost-ship"] != 150 || costs["cost-cancel"] != 40 {
		t.Fatalf("成本汇总错误: %+v", costs)
	}
}

// TestAnalyticsRepositoryQuerySaleCosts 在 SQLite 上验证成本汇总的口径与用户隔离。
func TestAnalyticsRepositoryQuerySaleCosts(t *testing.T) {
	// store、cleanup 保存临时数据库及关闭责任。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// owner、ownerErr 保存数据所属用户及查询错误。
	owner, ownerErr := store.Users.GetByUsername(context.Background(), "admin")
	if ownerErr != nil {
		t.Fatal(ownerErr)
	}
	assertSaleCostsScenario(t, store, owner.ID)
}
