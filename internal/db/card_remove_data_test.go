package db

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"
)

// TestMultiDB_RemoveBatchData 验证批量删除未售卡密的逐字匹配、重复行、换行格式、清空库存与归属隔离。
func TestMultiDB_RemoveBatchData(t *testing.T) {
	// tg 是当前方言的隔离测试目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 是测试根上下文。
			ctx := context.Background()
			// uid、cardID 是所有者及待改写库存的卡密组。
			uid, _, cardID := seedSaleCard(t, tg.store)
			// testCase 是一种库存与删除请求组合。
			for _, testCase := range []struct {
				// name 是场景名称。
				name string
				// stock 是删除前的库存正文。
				stock string
				// lines 是请求删除的卡密。
				lines []string
				// removed 是期望删除的行数。
				removed int
				// want 是期望剩余的库存正文。
				want string
			}{
				{name: "跳过不在库存的卡密", stock: "A\nB\nC", lines: []string{"B", "X"}, removed: 1, want: "A\nC"},
				{name: "重复行从末尾删除", stock: "A\nB\nA\nC", lines: []string{"A"}, removed: 1, want: "A\nB\nC"},
				{name: "按提交次数删除重复行", stock: "A\nB\nA", lines: []string{"A", " A "}, removed: 2, want: "B"},
				{name: "区分大小写与重音", stock: "abc\nABC\nábc", lines: []string{"ABC"}, removed: 1, want: "abc\nábc"},
				{name: "兼容回车换行与空行", stock: "A\r\n\r\nB\r\nC", lines: []string{"B"}, removed: 1, want: "A\nC"},
				{name: "清空库存", stock: "A\nB", lines: []string{"A", "B"}, removed: 2, want: ""},
				{name: "全部不在库存时不改动", stock: "A\r\nB", lines: []string{"X"}, removed: 0, want: "A\r\nB"},
			} {
				// setErr 保存写入场景库存的错误。
				if _, setErr := tg.store.DB.ExecContext(ctx, `UPDATE cards SET data_content=? WHERE id=?`, testCase.stock, cardID); setErr != nil {
					t.Fatal(setErr)
				}
				// removed、err 保存删除行数与错误。
				removed, err := tg.store.Cards.RemoveBatchData(ctx, uid, cardID, testCase.lines)
				if err != nil || removed != testCase.removed || stockOf(t, tg.store, cardID) != testCase.want {
					t.Fatalf("%s: removed=%d stock=%q err=%v", testCase.name, removed, stockOf(t, tg.store, cardID), err)
				}
			}
			// err 保存他人删除该卡密组库存的结果，应表现为不存在。
			if _, err := tg.store.Cards.RemoveBatchData(ctx, uid+1000, cardID, []string{"A"}); !errors.Is(err, ErrNotFound) {
				t.Fatalf("越权删除应返回未找到，err=%v", err)
			}
			// err 保存只有空行时的输入错误。
			if _, err := tg.store.Cards.RemoveBatchData(ctx, uid, cardID, []string{" "}); err == nil {
				t.Fatal("空行应被拒绝")
			}
		})
	}
}

// TestMultiDB_RemoveBatchDataConcurrency 验证删除与自动发货取卡并发时，每条卡密只会被发出或被删除一次。
func TestMultiDB_RemoveBatchDataConcurrency(t *testing.T) {
	// tg 是当前方言的隔离测试目标。
	for _, tg := range allTestTargets(t) {
		t.Run(tg.name, func(t *testing.T) {
			defer tg.cleanup()
			// ctx 限制整个并发场景的时长。
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			// uid、cardID 是所有者与待并发操作的卡密组。
			uid, _, cardID := seedSaleCard(t, tg.store)
			// total 是初始库存条数。
			const total = 12
			// stock 是互不相同的初始卡密。
			stock := make([]string, total)
			for /* index 是卡密序号 */ index := range stock {
				stock[index] = "c" + strconv.Itoa(index)
			}
			// setErr 保存写入初始库存的错误。
			if _, setErr := tg.store.DB.ExecContext(ctx, `UPDATE cards SET data_content=? WHERE id=?`, joinLines(stock), cardID); setErr != nil {
				t.Fatal(setErr)
			}
			// wait 等待全部并发操作；mu 保护 removed、reserved 与 failures。
			var wait sync.WaitGroup
			// mu 只保护本测试的汇总变量，不跨数据库调用持有。
			var mu sync.Mutex
			// removed、reserved 是累计删除数与取走数；failures 收集非预期错误。
			removed, reserved := 0, 0
			// failures 在全部 goroutine 结束后检查。
			var failures []error
			for /* index 是本轮操作序号 */ index := range 4 {
				wait.Add(2)
				// 该 goroutine 删除两条卡密，由 wait 等待结束。
				go func() {
					defer wait.Done()
					// count、err 是本次删除结果。
					count, err := tg.store.Cards.RemoveBatchData(ctx, uid, cardID, []string{stock[index], stock[total-1-index]})
					mu.Lock()
					defer mu.Unlock()
					removed += count
					if err != nil {
						failures = append(failures, err)
					}
				}()
				// 该 goroutine 模拟自动发货取一条卡密，由 wait 等待结束。
				go func() {
					defer wait.Done()
					// err 是取卡结果。
					_, _, err := tg.store.Cards.ReserveBatchData(ctx, cardID, CardSaleMeta{OrderID: "o" + strconv.Itoa(index)})
					mu.Lock()
					defer mu.Unlock()
					if err != nil {
						failures = append(failures, err)
						return
					}
					reserved++
				}()
			}
			wait.Wait()
			if len(failures) > 0 {
				t.Fatal(errors.Join(failures...))
			}
			// left 是剩余库存；三者之和必须等于初始条数。
			left := splitLines(stockOf(t, tg.store, cardID))
			if removed+reserved+len(left) != total {
				t.Fatalf("库存数量不守恒 removed=%d reserved=%d left=%q", removed, reserved, left)
			}
			// records、recordsErr 是全部发出记录，已发出的卡密不得仍在库存。
			records, recordsErr := tg.store.Cards.AllSaleRecords(ctx, uid, cardID)
			if recordsErr != nil {
				t.Fatal(recordsErr)
			}
			for /* record 是一条发出记录 */ _, record := range records {
				for /* line 是一条剩余库存 */ _, line := range left {
					if record.Content == line {
						t.Fatalf("已发出的卡密 %s 仍在库存", line)
					}
				}
			}
		})
	}
}
