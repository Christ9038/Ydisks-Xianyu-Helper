package db

import (
	"context"
	"testing"
	"time"
)

// TestCards_AppendBatchDataSkipsDuplicates 验证追加卡密时跳过提交内重复、库存中已有和售出台账中已有的卡密。
func TestCards_AppendBatchDataSkipsDuplicates(t *testing.T) {
	// s、cleanup 提供 SQLite 夹具及测试退出清理职责。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本测试的同步数据库操作。
	ctx := context.Background()
	// uid 是卡密组所属用户。
	uid, _ := seedAccount(t, s)
	// id、createErr 保存已有一条库存的 data 卡密组。
	id, createErr := s.Cards.Create(ctx, &CardFull{Name: "data", Type: "data", UserID: uid, Enabled: true, DataContent: "STOCK-1"})
	if createErr != nil {
		t.Fatal(createErr)
	}
	// insertErr 保存已售台账夹具写入错误；SOLD-1 已经卖出，再次导入不能重新进入库存。
	if _, insertErr := insertSaleRecord(ctx, s.DB, s.Cards.Dialect, CardSaleRecord{UserID: uid, CardID: id, CardName: "data", CardType: "data",
		Content: "SOLD-1", Status: SaleStatusSold, CreatedAt: time.Now().UTC().Unix()}); insertErr != nil {
		t.Fatal(insertErr)
	}
	// n、err 保存追加结果：NEW-1 重复两次只算一次，STOCK-1 与 SOLD-1 被跳过。
	n, err := s.Cards.AppendBatchData(ctx, id, "NEW-1\n NEW-1 \nSTOCK-1\nSOLD-1\nNEW-2")
	if err != nil || n != 2 {
		t.Fatalf("追加结果异常: n=%d err=%v", n, err)
	}
	// got 保存追加后的卡密组。
	got, _ := s.Cards.Get(ctx, id)
	if got.DataContent != "STOCK-1\nNEW-1\nNEW-2" {
		t.Fatalf("data_content=%q", got.DataContent)
	}
	// again、againErr 模拟网络失败后的重复提交：全部已存在时返回 0 且不报错，库存不变。
	again, againErr := s.Cards.AppendBatchData(ctx, id, "NEW-1\nNEW-2")
	if againErr != nil || again != 0 {
		t.Fatalf("重复提交应追加 0 条: n=%d err=%v", again, againErr)
	}
	got, _ = s.Cards.Get(ctx, id)
	if got.DataContent != "STOCK-1\nNEW-1\nNEW-2" {
		t.Fatalf("重复提交后库存不应变化: %q", got.DataContent)
	}
}
