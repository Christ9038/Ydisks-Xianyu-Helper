package db

import (
	"context"
	"testing"
)

// TestMultiDB_CardUnitCostSnapshot 验证卡密组单位成本的读写，以及售出台账在写入时快照成本：
// 之后修改成本不影响已有记录，元数据更新与整体更新都能写入成本，升级前的记录成本为 0。
func TestMultiDB_CardUnitCostSnapshot(t *testing.T) {
	// tg 是当前方言的隔离测试目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是测试使用的根上下文。
			ctx := context.Background()
			// uid、cid 是测试账号所属用户和账号标识。
			uid, cid := seedAccount(t, tg.store)
			// cardID、createErr 是带 1.50 元成本的 data 卡密组及创建错误。
			cardID, createErr := tg.store.Cards.Create(ctx, &CardFull{Name: "成本组", Type: "data", UserID: uid, Enabled: true, DataContent: "k1\nk2", UnitCostCents: 150})
			if createErr != nil {
				t.Fatal(createErr)
			}
			// card、getErr 是读取的卡密组。
			if card, getErr := tg.store.Cards.Get(ctx, cardID); getErr != nil || card.UnitCostCents != 150 {
				t.Fatalf("创建后成本应为 150 分: %+v err=%v", card, getErr)
			}
			// all、allErr 是用户全部卡密组。
			if all, allErr := tg.store.Cards.AllForUser(ctx, uid); allErr != nil || len(all) != 1 || all[0].UnitCostCents != 150 {
				t.Fatalf("列表应带成本: %+v err=%v", all, allErr)
			}
			// _, firstID, reserveErr 是第一次扣减的台账标识及错误。
			_, firstID, reserveErr := tg.store.Cards.ReserveBatchData(ctx, cardID, CardSaleMeta{CookieID: cid, OrderID: "cost-o1"})
			if reserveErr != nil || firstID == 0 {
				t.Fatalf("扣减失败: %v", reserveErr)
			}
			// 只改元数据（不动库存）时写入新成本。
			if metaErr := tg.store.Cards.UpdateDataMetadata(ctx, &CardFull{ID: cardID, Name: "成本组", Type: "data", Enabled: true, UnitCostCents: 275}); metaErr != nil {
				t.Fatal(metaErr)
			}
			// apiID、apiErr 是改成本后写入的 API 台账。
			apiID, apiErr := tg.store.Cards.RecordAPISale(ctx, cardID, CardSaleMeta{CookieID: cid, OrderID: "cost-o2"}, "api-content", SaleStatusSold)
			if apiErr != nil || apiID == 0 {
				t.Fatalf("API 台账失败: %v", apiErr)
			}
			// first、second 是两笔订单的台账，成本分别是写入时的快照。
			first, firstErr := tg.store.Cards.ListSaleRecordsByOrder(ctx, uid, "cost-o1")
			// second、secondErr 是改成本后写入的台账。
			second, secondErr := tg.store.Cards.ListSaleRecordsByOrder(ctx, uid, "cost-o2")
			if firstErr != nil || secondErr != nil || len(first) != 1 || len(second) != 1 || first[0].CostCents != 150 || second[0].CostCents != 275 {
				t.Fatalf("成本快照错误: first=%+v second=%+v", first, second)
			}
			// card 是整体更新前读取的卡密组。
			card, _ := tg.store.Cards.Get(ctx, cardID)
			card.UnitCostCents = 0
			if // updateErr 是整体更新卡密组的错误。
			updateErr := tg.store.Cards.Update(ctx, card); updateErr != nil {
				t.Fatal(updateErr)
			}
			// cleared、clearedErr 是清零后的卡密组。
			if cleared, clearedErr := tg.store.Cards.Get(ctx, cardID); clearedErr != nil || cleared.UnitCostCents != 0 {
				t.Fatalf("整体更新应清零成本: %+v err=%v", cleared, clearedErr)
			}
			// legacy 是绕过新列直接写入的历史台账，成本列取默认值 0。
			if _, legacyErr := tg.store.DB.ExecContext(ctx, `INSERT INTO card_sale_records (user_id,card_id,content,status,cookie_id,order_id,created_at) VALUES (?,?,?,?,?,?,?)`,
				uid, cardID, "old", SaleStatusSold, cid, "cost-legacy", 1); legacyErr != nil {
				t.Fatal(legacyErr)
			}
			// legacy、legacyReadErr 是历史台账读取结果。
			if legacy, legacyReadErr := tg.store.Cards.ListSaleRecordsByOrder(ctx, uid, "cost-legacy"); legacyReadErr != nil || len(legacy) != 1 || legacy[0].CostCents != 0 {
				t.Fatalf("历史台账成本应为 0: %+v err=%v", legacy, legacyReadErr)
			}
		})
	}
}
