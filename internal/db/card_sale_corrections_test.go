package db

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

// saleTestStatuses 是测试使用的计入销售额状态。
var saleTestStatuses = []string{"shipped", "3", "completed", "4", "11"}

// seedSaleOrder 写入一笔指定账号与状态的订单。
func seedSaleOrder(t *testing.T, s *Store, orderID, cookieID, status string) {
	t.Helper()
	// err 保存订单写入错误。
	if _, err := s.DB.Exec(`INSERT INTO orders (order_id,item_id,buyer_id,amount,order_status,cookie_id) VALUES (?,?,?,?,?,?)`,
		orderID, "item-"+orderID, "buyer-"+orderID, "9.90", status, cookieID); err != nil {
		t.Fatal(err)
	}
}

// costChangeCount 返回成本修改留痕条数。
func costChangeCount(t *testing.T, s *Store) int {
	t.Helper()
	// count 是留痕总数。
	var count int
	// err 保存计数错误。
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM card_sale_cost_changes`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// TestMultiDB_RecordManualSale 验证补录扣库存、订单校验、重复与不在库存的处理，失败时库存和台账都不变。
func TestMultiDB_RecordManualSale(t *testing.T) {
	// tg 是当前方言的隔离测试目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是测试根上下文。
			ctx := context.Background()
			// uid、cid、cardID 是所有者、账号与库存为 k1/k2/k3 的卡密组。
			uid, cid, cardID := seedSaleCard(t, tg.store)
			seedSaleOrder(t, tg.store, "done", cid, "shipped")
			seedSaleOrder(t, tg.store, "wait", cid, "pending_ship")
			seedSaleOrder(t, tg.store, "gone", cid, "completed")
			// err 保存准备订单删除状态与卡密组成本的错误。
			if _, err := tg.store.DB.Exec(`UPDATE orders SET deleted_at=CURRENT_TIMESTAMP WHERE order_id='gone'`); err != nil {
				t.Fatal(err)
			}
			// err 保存设置卡密组成本单价的错误。
			if _, err := tg.store.DB.Exec(`UPDATE cards SET unit_cost_cents=250 WHERE id=?`, cardID); err != nil {
				t.Fatal(err)
			}
			// sale 构造一次补录请求，content 与 orderID 随用例变化。
			sale := func(content, orderID string) ManualSale {
				return ManualSale{UserID: uid, CardID: cardID, Content: content, OrderID: orderID, OrderStatuses: saleTestStatuses, SoldAt: 1700000000}
			}
			for /* tc 是必须被拒绝且不留下任何改动的请求 */ _, tc := range []struct {
				sale ManualSale
				want error
			}{
				{sale("k1", "wait"), ErrSaleOrderStatus},
				{sale("k1", "gone"), ErrSaleOrderNotFound},
				{sale("k1", "missing"), ErrSaleOrderNotFound},
				{sale("K1", ""), ErrSaleNotInStock},
				{ManualSale{UserID: uid + 99, CardID: cardID, Content: "k1", SoldAt: 1}, ErrNotFound},
			} {
				// err 是当前非法请求返回的错误，必须与期望类别一致。
				if _, _, err := tg.store.Cards.RecordManualSale(ctx, tc.sale); !errors.Is(err, tc.want) {
					t.Fatalf("%+v err=%v want=%v", tc.sale, err, tc.want)
				}
			}
			// page 是失败请求之后的台账，应为空。
			if page, _ := tg.store.Cards.ListSaleRecords(ctx, CardSaleQuery{UserID: uid}); page.Total != 0 || stockOf(t, tg.store, cardID) != "k1\nk2\nk3" {
				t.Fatalf("失败请求留下了改动: total=%d stock=%q", page.Total, stockOf(t, tg.store, cardID))
			}

			// id、removed、err 是从库存中间取出一条并关联订单的结果。
			id, removed, err := tg.store.Cards.RecordManualSale(ctx, sale("k2", "done"))
			if err != nil || !removed || id == 0 || stockOf(t, tg.store, cardID) != "k1\nk3" {
				t.Fatalf("补录失败: id=%d removed=%v err=%v stock=%q", id, removed, err, stockOf(t, tg.store, cardID))
			}
			// records 是订单维度的台账。
			records, _ := tg.store.Cards.ListSaleRecordsByOrder(ctx, uid, "done")
			if len(records) != 1 || records[0].Status != SaleStatusSold || records[0].Source != SaleSourceManual || records[0].SoldAt != 1700000000 ||
				records[0].CostCents != 250 || records[0].CookieID != cid || records[0].ItemID != "item-done" || records[0].BuyerID != "buyer-done" || records[0].CardName != "组A" {
				t.Fatalf("台账错误: %+v", records)
			}
			// 已有记录的卡密不能再次补录，允许缺库存也不行。
			again := sale("k2", "")
			again.AllowMissingStock = true
			// err 是重复补录同一卡密的错误。
			if _, _, err := tg.store.Cards.RecordManualSale(ctx, again); !errors.Is(err, ErrSaleAlreadyRecorded) {
				t.Fatalf("重复补录: %v", err)
			}
			// cost、off 是带自定义成本、已不在库存的补录。
			cost := int64(7)
			// off 是已不在库存、指定了成本的补录请求。
			off := sale("old", "")
			off.AllowMissingStock, off.CostCents = true, &cost
			// removed、err 表示是否动过库存以及补录错误，此处两者都应为零值。
			if _, removed, err := tg.store.Cards.RecordManualSale(ctx, off); err != nil || removed || stockOf(t, tg.store, cardID) != "k1\nk3" {
				t.Fatalf("仅补录台账: removed=%v err=%v", removed, err)
			}
			// content、auto 是补录后自动取卡的结果，来源必须是 auto。
			content, _, reserveErr := tg.store.Cards.ReserveBatchData(ctx, cardID, CardSaleMeta{OrderID: "auto"})
			// auto 是自动取卡写入的台账。
			auto, _ := tg.store.Cards.ListSaleRecordsByOrder(ctx, uid, "auto")
			if reserveErr != nil || content != "k1" || len(auto) != 1 || auto[0].Source != SaleSourceAuto {
				t.Fatalf("自动取卡: %q %+v %v", content, auto, reserveErr)
			}
			// 待核对的卡密同样不能补录。
			if _, _, err := tg.store.Cards.RecordManualSale(ctx, sale("k1", "")); !errors.Is(err, ErrSaleAlreadyRecorded) {
				t.Fatalf("待核对重复补录: %v", err)
			}
		})
	}
}

// TestMultiDB_ManualSaleMatching 验证重复库存行逐条补录、BOM 与单独回车的库存匹配，以及台账保存订单号原值。
func TestMultiDB_ManualSaleMatching(t *testing.T) {
	// tg 是当前方言的隔离测试目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是测试根上下文。
			ctx := context.Background()
			// uid、cid、cardID 是所有者、账号与卡密组。
			uid, cid, cardID := seedSaleCard(t, tg.store)
			// setStock 直接写入库存正文，模拟创建或编辑时未规范化的内容。
			setStock := func(stock string) {
				// err 保存库存写入错误。
				if _, err := tg.store.DB.Exec(`UPDATE cards SET data_content=? WHERE id=?`, stock, cardID); err != nil {
					t.Fatal(err)
				}
			}
			// record 补录一条卡密并返回是否移出库存及错误。
			record := func(content, orderID string) (bool, error) {
				// removed、err 是补录结果。
				_, removed, err := tg.store.Cards.RecordManualSale(ctx, ManualSale{UserID: uid, CardID: cardID, Content: content, OrderID: orderID, OrderStatuses: saleTestStatuses, SoldAt: 1})
				return removed, err
			}
			setStock("LINK\nLINK")
			for /* want 是每次补录后应剩余的库存 */ _, want := range []string{"LINK", ""} {
				// removed、err 是补录一份重复库存的结果，旧台账不得阻止它。
				if removed, err := record("LINK", ""); err != nil || !removed || stockOf(t, tg.store, cardID) != want {
					t.Fatalf("重复库存补录: removed=%v err=%v stock=%q", removed, err, stockOf(t, tg.store, cardID))
				}
			}
			// err 是库存用尽后再次补录的错误。
			if _, err := record("LINK", ""); !errors.Is(err, ErrSaleAlreadyRecorded) {
				t.Fatalf("库存用尽后仍可补录: %v", err)
			}
			setStock("\uFEFFB1\rB2")
			// removed、err 是补录带 BOM 库存行的结果。
			if removed, err := record("B1", ""); err != nil || !removed || stockOf(t, tg.store, cardID) != "B2" {
				t.Fatalf("BOM 库存补录: removed=%v err=%v stock=%q", removed, err, stockOf(t, tg.store, cardID))
			}
			// added、err 是追加带 BOM 的已知卡密与新卡密的结果，只应写入去掉 BOM 的新卡密。
			if added, err := tg.store.Cards.AppendBatchData(ctx, cardID, "\uFEFFB1\n\uFEFFB2\n\uFEFFB3"); err != nil || added != 1 || stockOf(t, tg.store, cardID) != "B2\nB3" {
				t.Fatalf("BOM 追加: added=%d err=%v stock=%q", added, err, stockOf(t, tg.store, cardID))
			}
			seedSaleOrder(t, tg.store, "1234", cid, "shipped")
			// matchErr 是用全角数字关联订单的结果：能否命中取决于方言排序规则，命中时必须存原值。
			_, matchErr := record("B2", "１２３４")
			// records 是按订单号原值查到的台账。
			records, _ := tg.store.Cards.ListSaleRecordsByOrder(ctx, uid, "1234")
			if matchErr == nil && (len(records) != 1 || records[0].OrderID != "1234") {
				t.Fatalf("台账未保存订单号原值: %+v", records)
			}
			if matchErr != nil && !errors.Is(matchErr, ErrSaleOrderNotFound) {
				t.Fatal(matchErr)
			}
			t.Logf("全角订单号命中=%v", matchErr == nil)
		})
	}
}

// TestMultiDB_ManualSaleConcurrency 验证并发补录与自动取卡不会让同一条卡密产生两条台账。
func TestMultiDB_ManualSaleConcurrency(t *testing.T) {
	// tg 是当前方言的隔离测试目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 限制整个并发场景的时长。
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			// uid、cardID 是所有者与库存为 k1/k2/k3 的卡密组。
			uid, _, cardID := seedSaleCard(t, tg.store)
			// wait 等待全部并发操作结束；failures 收集不属于预期冲突的错误。
			var wait sync.WaitGroup
			// failures 由各 goroutine 写入，全部结束后关闭并检查。
			failures := make(chan error, 32)
			for /* index 决定本次操作的卡密 */ index := 0; index < 8; index++ {
				wait.Add(3)
				// 该 goroutine 反复追加库存外卡密；一旦已补录为已售就不得再进入库存。
				go func() {
					defer wait.Done()
					// err 保存追加错误，全部重复时追加数为零但不报错。
					if _, err := tg.store.Cards.AppendBatchData(ctx, cardID, "off"+strconv.Itoa(index)); err != nil {
						failures <- err
					}
				}()
				// 该 goroutine 补录库存内或库存外的卡密，由 wait 等待结束。
				go func() {
					defer wait.Done()
					// content 在库存首行与库存外卡密之间交替。
					content := []string{"k1", "off" + strconv.Itoa(index)}[index%2]
					// err 是并发补录的结果，只允许出现重复记录冲突。
					_, _, err := tg.store.Cards.RecordManualSale(ctx, ManualSale{UserID: uid, CardID: cardID, Content: content, SoldAt: 1, AllowMissingStock: true})
					if err != nil && !errors.Is(err, ErrSaleAlreadyRecorded) {
						failures <- err
					}
				}()
				// 该 goroutine 模拟自动发货取卡，库存取空属于预期。
				go func() {
					defer wait.Done()
					if index < 3 {
						_, _, _ = tg.store.Cards.ReserveBatchData(ctx, cardID, CardSaleMeta{OrderID: "o" + strconv.Itoa(index)})
					}
				}()
			}
			wait.Wait()
			close(failures)
			for /* err 是非预期错误 */ err := range failures {
				t.Fatal(err)
			}
			// records 是全部台账，每条卡密只能出现一次。
			records, err := tg.store.Cards.AllSaleRecords(ctx, uid, cardID)
			if err != nil {
				t.Fatal(err)
			}
			// seen 记录已出现的卡密。
			seen := map[string]bool{}
			for /* record 是一条台账 */ _, record := range records {
				if seen[record.Content] {
					t.Fatalf("卡密重复记账: %+v", records)
				}
				seen[record.Content] = true
			}
			if !seen["k1"] || !seen["off1"] {
				t.Fatalf("缺少应有台账: %+v", records)
			}
			for /* line 是剩余库存中的一条卡密 */ _, line := range splitLines(stockOf(t, tg.store, cardID)) {
				if seen[line] {
					t.Fatalf("已售卡密 %s 又回到库存", line)
				}
			}
		})
	}
}

// TestMultiDB_SaleCostCorrections 验证单条与批量成本修正的范围、留痕、归属隔离和预览过期。
func TestMultiDB_SaleCostCorrections(t *testing.T) {
	// tg 是当前方言的隔离测试目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是测试根上下文。
			ctx := context.Background()
			// uid、cid、cardID 是所有者、账号与卡密组。
			uid, cid, cardID := seedSaleCard(t, tg.store)
			// ids 保存各订单对应的台账标识。
			ids := map[string]int64{}
			for /* seed 是一笔订单及其台账 */ _, seed := range []struct {
				order, status string
				soldAt, cost  int64
			}{
				{"a", "shipped", 100, 0}, {"b", "4", 200, 0}, {"c", "completed", 300, 50}, {"d", "pending_ship", 200, 0}, {"e", "cancelled", 200, 0},
			} {
				seedSaleOrder(t, tg.store, seed.order, cid, seed.status)
				// id、err 是台账写入结果。
				id, err := insertSaleRecord(ctx, tg.store.DB, tg.store.Cards.Dialect, CardSaleRecord{UserID: uid, CardID: cardID, CardType: "data",
					Content: seed.order, Status: SaleStatusSold, OrderID: seed.order, CreatedAt: seed.soldAt, CostCents: seed.cost})
				if err != nil {
					t.Fatal(err)
				}
				ids[seed.order] = id
			}
			// filter 是默认的零成本范围。
			filter := SaleCostFilter{UserID: uid, CardID: cardID, OnlyZero: true, OrderStatuses: saleTestStatuses}
			// preview 应只含已发货与已完成的零成本记录。
			preview, err := tg.store.Cards.PreviewSaleCosts(ctx, filter)
			if err != nil || preview.Records != 2 || preview.Orders != 2 || preview.OldCostCents != 0 {
				t.Fatalf("预览: %+v %v", preview, err)
			}
			// ranged 限定左闭右开时间范围并包含已有成本。
			ranged := SaleCostFilter{UserID: uid, CardID: cardID, SoldFrom: 200, SoldBefore: 300, OrderStatuses: saleTestStatuses}
			// got 是半开区间内的汇总，终点时刻的记录不应计入。
			if got, _ := tg.store.Cards.PreviewSaleCosts(ctx, ranged); got.Records != 1 {
				t.Fatalf("时间范围: %+v", got)
			}
			ranged.SoldBefore = 301
			// got 是包含已有成本记录的汇总。
			if got, _ := tg.store.Cards.PreviewSaleCosts(ctx, ranged); got.Records != 2 || got.Orders != 2 || got.OldCostCents != 50 {
				t.Fatalf("包含已有成本: %+v", got)
			}
			// 其他用户看不到这些记录；没有允许状态时范围为空。
			if got, _ := tg.store.Cards.PreviewSaleCosts(ctx, SaleCostFilter{UserID: uid + 9, CardID: cardID, OrderStatuses: saleTestStatuses}); got.Records != 0 {
				t.Fatalf("跨用户: %+v", got)
			}
			// got 是未提供允许状态时的汇总，应为空。
			if got, _ := tg.store.Cards.PreviewSaleCosts(ctx, SaleCostFilter{UserID: uid, CardID: cardID}); got.Records != 0 {
				t.Fatalf("空状态: %+v", got)
			}

			// 用一条零成本记录换掉另一条：条数、订单数与合计都不变，旧指纹仍必须失效。
			for /* swap 依次让 a 退出范围、d 进入范围 */ _, swap := range [][2]string{{"cancelled", "a"}, {"shipped", "d"}} {
				// err 保存订单状态修改错误。
				if _, err := tg.store.DB.Exec(`UPDATE orders SET order_status=? WHERE order_id=?`, swap[0], swap[1]); err != nil {
					t.Fatal(err)
				}
			}
			// swapped 与预览汇总相同但命中记录不同。
			swapped, _ := tg.store.Cards.PreviewSaleCosts(ctx, filter)
			if swapped.Records != 2 || swapped.Orders != 2 || swapped.Fingerprint == preview.Fingerprint {
				t.Fatalf("替换后指纹: %+v", swapped)
			}
			// err 是用旧指纹提交的错误，必须要求重新预览。
			if _, err := tg.store.Cards.ApplySaleCosts(ctx, filter, 120, preview.Fingerprint); !errors.Is(err, ErrSaleCostChanged) || costChangeCount(t, tg.store) != 0 {
				t.Fatalf("记录替换后仍可提交: %v", err)
			}
			for /* swap 恢复两笔订单的原状态 */ _, swap := range [][2]string{{"shipped", "a"}, {"pending_ship", "d"}} {
				// err 保存订单状态恢复错误。
				if _, err := tg.store.DB.Exec(`UPDATE orders SET order_status=? WHERE order_id=?`, swap[0], swap[1]); err != nil {
					t.Fatal(err)
				}
			}

			// 单条修改留痕一次；相同成本不重复留痕；缺失与越权返回未找到。
			if err := tg.store.Cards.UpdateSaleCost(ctx, uid, cardID, ids["a"], 30); err != nil {
				t.Fatal(err)
			}
			// err 是重复提交相同成本的错误，应为空且不增加留痕。
			if err := tg.store.Cards.UpdateSaleCost(ctx, uid, cardID, ids["a"], 30); err != nil || costChangeCount(t, tg.store) != 1 {
				t.Fatalf("留痕: %d %v", costChangeCount(t, tg.store), err)
			}
			// err 是修改不存在记录的错误。
			if err := tg.store.Cards.UpdateSaleCost(ctx, uid, cardID, 999999, 1); !errors.Is(err, ErrNotFound) {
				t.Fatalf("缺失记录: %v", err)
			}
			// err 是其他用户修改成本的错误。
			if err := tg.store.Cards.UpdateSaleCost(ctx, uid+9, cardID, ids["a"], 1); !errors.Is(err, ErrNotFound) {
				t.Fatalf("越权: %v", err)
			}

			// 预览之后已有记录变化，旧预览必须被拒绝且不修改。
			if _, err := tg.store.Cards.ApplySaleCosts(ctx, filter, 120, preview.Fingerprint); !errors.Is(err, ErrSaleCostChanged) || costChangeCount(t, tg.store) != 1 {
				t.Fatalf("过期预览: %v", err)
			}
			// all 覆盖全部可计入记录；成本已等于目标值的记录不留痕。
			all := SaleCostFilter{UserID: uid, CardID: cardID, OrderStatuses: saleTestStatuses}
			// current 是提交前重新取得的预览汇总。
			current, _ := tg.store.Cards.PreviewSaleCosts(ctx, all)
			// err 是按最新预览提交的错误，应为空。
			if _, err := tg.store.Cards.ApplySaleCosts(ctx, all, 50, current.Fingerprint); err != nil {
				t.Fatal(err)
			}
			// after 是批量修正后的汇总。
			if after, _ := tg.store.Cards.PreviewSaleCosts(ctx, all); after.Records != 3 || after.Orders != 3 || after.OldCostCents != 150 || costChangeCount(t, tg.store) != 3 {
				t.Fatalf("批量结果: %+v 留痕=%d", after, costChangeCount(t, tg.store))
			}
			// oldCost、newCost 是 a 最近一次留痕的旧值与新值。
			var oldCost, newCost int64
			// err 保存读取最近一次留痕的错误。
			if err := tg.store.DB.QueryRow(`SELECT old_cost_cents,new_cost_cents FROM card_sale_cost_changes WHERE record_id=? ORDER BY id DESC LIMIT 1`, ids["a"]).Scan(&oldCost, &newCost); err != nil || oldCost != 30 || newCost != 50 {
				t.Fatalf("留痕值: %d->%d %v", oldCost, newCost, err)
			}
			// 待发货与已取消订单的成本保持不变。
			for /* order 是不计入销售额的订单 */ _, order := range []string{"d", "e"} {
				if records, _ := tg.store.Cards.ListSaleRecordsByOrder(ctx, uid, order); records[0].CostCents != 0 {
					t.Fatalf("%s 不应被修正: %+v", order, records)
				}
			}
			// err 是其他用户批量修正的归属错误。
			if _, err := tg.store.Cards.ApplySaleCosts(ctx, SaleCostFilter{UserID: uid + 9, CardID: cardID}, 1, ""); !errors.Is(err, ErrNotFound) {
				t.Fatalf("批量越权: %v", err)
			}
		})
	}
}

// TestCards_SaleCorrectionEdges 验证非库存型卡密组、跨分块批量修正以及数据库故障。
func TestCards_SaleCorrectionEdges(t *testing.T) {
	// s、cleanup 是隔离数据库及清理函数。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试根上下文。
	ctx := context.Background()
	// uid、cid、cardID 是所有者、账号与卡密组。
	uid, cid, cardID := seedSaleCard(t, s)
	// textID 是文本卡密组，不支持补录。
	textID, _ := s.Cards.Create(ctx, &CardFull{Name: "文本", Type: "text", TextContent: "x", UserID: uid, Enabled: true})
	// err 保存批量台账的写入错误。
	if _, _, err := s.Cards.RecordManualSale(ctx, ManualSale{UserID: uid, CardID: textID, Content: "x", SoldAt: 1}); !errors.Is(err, ErrSaleCardNotData) {
		t.Fatalf("文本卡: %v", err)
	}
	seedSaleOrder(t, s, "bulk", cid, "shipped")
	for /* index 是批量台账序号，总数超过一个分块 */ index := 0; index < saleCorrectionChunk+3; index++ {
		if _, err := insertSaleRecord(ctx, s.DB, s.Cards.Dialect, CardSaleRecord{UserID: uid, CardID: cardID, Content: strconv.Itoa(index), Status: SaleStatusSold, OrderID: "bulk", CreatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// filter 覆盖全部批量台账；summary 是提交前的预览。
	filter := SaleCostFilter{UserID: uid, CardID: cardID, OrderStatuses: saleTestStatuses}
	// summary 是提交前的预览汇总。
	summary, _ := s.Cards.PreviewSaleCosts(ctx, filter)
	// err 是跨分块提交的错误，应为空。
	if _, err := s.Cards.ApplySaleCosts(ctx, filter, 2, summary.Fingerprint); err != nil {
		t.Fatal(err)
	}
	// after 是跨分块修正后的汇总。
	if after, _ := s.Cards.PreviewSaleCosts(ctx, filter); after.Orders != 1 || after.OldCostCents != int64(2*(saleCorrectionChunk+3)) {
		t.Fatalf("分块结果: %+v", after)
	}
	// 留痕写入失败时成本修改必须一并回滚。
	if _, err := s.DB.Exec(`DROP TABLE card_sale_cost_changes`); err != nil {
		t.Fatal(err)
	}
	summary, _ = s.Cards.PreviewSaleCosts(ctx, filter)
	// err 是留痕表缺失时的提交错误，必须非空。
	if _, err := s.Cards.ApplySaleCosts(ctx, filter, 9, summary.Fingerprint); err == nil {
		t.Fatal("留痕失败应返回错误")
	}
	// after 是提交失败后的汇总，应与提交前相同。
	if after, _ := s.Cards.PreviewSaleCosts(ctx, filter); after != summary {
		t.Fatalf("留痕失败未回滚: %+v", after)
	}
	// 台账写入失败时库存扣减必须回滚。
	if _, err := s.DB.Exec(`CREATE TRIGGER reject_sale BEFORE INSERT ON card_sale_records BEGIN SELECT RAISE(ABORT,'x'); END`); err != nil {
		t.Fatal(err)
	}
	// err 是台账被触发器拒绝时的补录错误，必须非空。
	if _, _, err := s.Cards.RecordManualSale(ctx, ManualSale{UserID: uid, CardID: cardID, Content: "k1", SoldAt: 1}); err == nil || stockOf(t, s, cardID) != "k1\nk2\nk3" {
		t.Fatalf("记账失败未回滚库存: %v %q", err, stockOf(t, s, cardID))
	}
	_ = s.DB.Close()
	// 连接关闭后各入口都返回错误。
	if _, _, err := s.Cards.RecordManualSale(ctx, ManualSale{}); err == nil {
		t.Fatal("补录应失败")
	}
	if s.Cards.UpdateSaleCost(ctx, 1, 1, 1, 1) == nil {
		t.Fatal("单条修正应失败")
	}
	// err 是连接关闭后的批量提交错误，必须非空。
	if _, err := s.Cards.ApplySaleCosts(ctx, filter, 1, summary.Fingerprint); err == nil {
		t.Fatal("批量修正应失败")
	}
	// err 是连接关闭后的预览错误，必须非空。
	if _, err := s.Cards.PreviewSaleCosts(ctx, filter); err == nil {
		t.Fatal("预览应失败")
	}
}
