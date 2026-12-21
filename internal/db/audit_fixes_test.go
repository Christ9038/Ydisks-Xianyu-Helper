package db

import (
	"context"
	"errors"
	"testing"
)

// TestReleaseDeferredTaskReturnsAttempt 验证归还领取恢复次数与状态，且旧领取版本不能再次归还或收口。
func TestReleaseDeferredTaskReturnsAttempt(t *testing.T) {
	// s、cleanup 是隔离数据库。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// cid 是任务所属账号。
	_, cid := seedAccount(t, s)
	// deferErr 是任务入队错误。
	if deferErr := s.Automation.DeferTask(ctx, DeferredAutomationTask{TaskKey: "release", CookieID: cid, TriggerType: "buyer_reviewed", TaskJSON: `{}`}); deferErr != nil {
		t.Fatal(deferErr)
	}
	// round 重复领取与归还超过次数上限，任务必须始终可领取。
	for round := 0; round < 8; round++ {
		// claimed、claimErr 是本轮领取结果。
		claimed, claimErr := s.Automation.ClaimDueDeferredTasks(ctx, 10)
		if claimErr != nil || len(claimed) != 1 || claimed[0].ClaimVersion != 1 {
			t.Fatalf("第 %d 轮领取=%+v err=%v", round, claimed, claimErr)
		}
		// releaseErr 是归还本次领取的错误。
		if releaseErr := s.Automation.ReleaseDeferredTask(ctx, claimed[0].ID, claimed[0].ClaimVersion, 0); releaseErr != nil {
			t.Fatal(releaseErr)
		}
		// staleErr 是重复归还的错误，必须识别为租约已失去。
		if staleErr := s.Automation.ReleaseDeferredTask(ctx, claimed[0].ID, claimed[0].ClaimVersion, 0); !errors.Is(staleErr, ErrDeferredTaskLeaseLost) {
			t.Fatalf("重复归还 err=%v", staleErr)
		}
	}
}

// TestExpireExhaustedDeferredTasks 验证只有次数用尽且租约过期的任务转为死信，并出现在问题列表。
func TestExpireExhaustedDeferredTasks(t *testing.T) {
	// s、cleanup 是隔离数据库。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// uid、cid 是任务所属用户与账号。
	uid, cid := seedAccount(t, s)
	// key 是三种状态的任务键：已卡死、仍在租约内、次数未用尽。
	for _, key := range []string{"stuck", "leased", "young"} {
		// deferErr 是任务入队错误。
		if deferErr := s.Automation.DeferTask(ctx, DeferredAutomationTask{TaskKey: key, CookieID: cid, TriggerType: "buyer_reviewed", TaskJSON: `{}`}); deferErr != nil {
			t.Fatal(deferErr)
		}
	}
	// statement 把任务改写为目标状态。
	for _, statement := range []string{
		`UPDATE automation_pending_tasks SET status='running',attempt_count=5,lease_expires_at=1 WHERE task_key='stuck'`,
		`UPDATE automation_pending_tasks SET status='running',attempt_count=5,lease_expires_at=99999999999 WHERE task_key='leased'`,
		`UPDATE automation_pending_tasks SET status='running',attempt_count=4,lease_expires_at=1 WHERE task_key='young'`,
	} {
		// execErr 是夹具写入错误。
		if _, execErr := s.DB.ExecContext(ctx, statement); execErr != nil {
			t.Fatal(execErr)
		}
	}
	// expired、expireErr 是首次清扫结果。
	expired, expireErr := s.Automation.ExpireExhaustedDeferredTasks(ctx, 10)
	if expireErr != nil || len(expired) != 1 || expired[0].TaskKey != "stuck" {
		t.Fatalf("清扫=%+v err=%v", expired, expireErr)
	}
	// again、againErr 证明重复清扫不会再次返回同一任务。
	if again, againErr := s.Automation.ExpireExhaustedDeferredTasks(ctx, 10); againErr != nil || len(again) != 0 {
		t.Fatalf("重复清扫=%+v err=%v", again, againErr)
	}
	// issues、issueErr 是用户可见的问题列表。
	_, issues, issueErr := s.Automation.ListIssues(ctx, uid)
	if issueErr != nil || len(issues) != 1 || issues[0].ErrorMessage != DeferredTaskExhaustedReason {
		t.Fatalf("问题列表=%+v err=%v", issues, issueErr)
	}
	// closed、cancel 是已取消的上下文，覆盖读取失败分支。
	closed, cancel := context.WithCancel(ctx)
	cancel()
	// canceledErr 是取消后的清扫错误。
	if _, canceledErr := s.Automation.ExpireExhaustedDeferredTasks(closed, 10); canceledErr == nil {
		t.Fatal("取消的清扫应返回错误")
	}
}

// TestReleaseBatchDataRejectsSoldRecord 验证台账已售出时库存不得恢复，避免同一卡密再次发出。
func TestReleaseBatchDataRejectsSoldRecord(t *testing.T) {
	// s、cleanup 是隔离数据库。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// uid 是卡密组所有者。
	uid, _ := seedAccount(t, s)
	// inserted、insertErr 是两条库存的卡密组夹具。
	inserted, insertErr := s.DB.ExecContext(ctx, `INSERT INTO cards(name,type,data_content,user_id) VALUES('c','data','A
B',?)`, uid)
	if insertErr != nil {
		t.Fatal(insertErr)
	}
	// cardID 是卡密组主键。
	cardID, _ := inserted.LastInsertId()
	// content、recordID、reserveErr 是预留结果。
	content, recordID, reserveErr := s.Cards.ReserveBatchData(ctx, cardID, CardSaleMeta{})
	if reserveErr != nil || content != "A" {
		t.Fatalf("预留=%q err=%v", content, reserveErr)
	}
	// soldErr 是把台账确认为已售的错误。
	if soldErr := s.Cards.MarkSaleRecordsSold(ctx, recordID); soldErr != nil {
		t.Fatal(soldErr)
	}
	// releaseErr 必须拒绝回补。
	if releaseErr := s.Cards.ReleaseBatchData(ctx, cardID, recordID, content); !errors.Is(releaseErr, ErrSaleRecordNotReserved) {
		t.Fatalf("回补已售卡密 err=%v", releaseErr)
	}
	// stock 是回滚后的库存。
	var stock string
	// scanErr 是库存读取错误。
	if scanErr := s.DB.QueryRowContext(ctx, `SELECT data_content FROM cards WHERE id=?`, cardID).Scan(&stock); scanErr != nil || stock != "B" {
		t.Fatalf("库存=%q err=%v", stock, scanErr)
	}
}

// TestCardsExactTextByDialect 验证只有 MySQL 使用区分大小写的二进制排序规则。
func TestCardsExactTextByDialect(t *testing.T) {
	// got 是 MySQL 条件。
	if got := (&Cards{Dialect: DialectMySQL}).exactText("data_content"); got != "CONVERT(data_content USING utf8mb4) COLLATE utf8mb4_bin=?" {
		t.Fatalf("MySQL 条件=%s", got)
	}
	// dialect 是默认即按原文比较的方言。
	for _, dialect := range []Dialect{DialectSQLite, DialectPostgres} {
		// got 是该方言的条件。
		if got := (&Cards{Dialect: dialect}).exactText("data_content"); got != "data_content=?" {
			t.Fatalf("%v 条件=%s", dialect, got)
		}
	}
}

// TestMultiDB_CardSnapshotIsCaseSensitive 在每个可用方言上验证仅大小写不同的库存快照不会命中更新，相同快照与预留、回补正常。
func TestMultiDB_CardSnapshotIsCaseSensitive(t *testing.T) {
	// target 是当前方言目标。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独占的数据库目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前方言内共用的上下文。
			ctx := context.Background()
			// userID 是卡密组所有者。
			_, userID := newOrderContextAccount(t, target, "snapshot")
			// cards 是被测卡密仓储。
			cards := target.store.Cards
			// cardID、createErr 是卡密组夹具。
			cardID, createErr := cards.Create(ctx, &CardFull{Name: "case", Type: "data", DataContent: "Code-A", UserID: userID, Enabled: true})
			if createErr != nil {
				t.Fatal(createErr)
			}
			// card、getErr 是待更新的完整卡密组。
			card, getErr := cards.Get(ctx, cardID)
			if getErr != nil {
				t.Fatal(getErr)
			}
			card.DataContent = "密钥-B"
			// updated、staleErr 是大小写不同快照的更新结果。
			if updated, staleErr := cards.UpdateIfDataUnchanged(ctx, card, "code-a"); staleErr != nil || updated {
				t.Fatalf("大小写不同的快照不应命中: updated=%v err=%v", updated, staleErr)
			}
			// updated、matchErr 是相同快照的更新结果。
			if updated, matchErr := cards.UpdateIfDataUnchanged(ctx, card, "Code-A"); matchErr != nil || !updated {
				t.Fatalf("相同快照应命中: updated=%v err=%v", updated, matchErr)
			}
			// content、recordID、reserveErr 是含中文库存的预留结果。
			content, recordID, reserveErr := cards.ReserveBatchData(ctx, cardID, CardSaleMeta{})
			if reserveErr != nil || content != "密钥-B" {
				t.Fatalf("预留=%q err=%v", content, reserveErr)
			}
			// releaseErr 是正常回补的错误。
			if releaseErr := cards.ReleaseBatchData(ctx, cardID, recordID, content); releaseErr != nil {
				t.Fatal(releaseErr)
			}
		})
	}
}

// TestMatchToleratesNullItemTitle 验证商品标题为 NULL 时名称规则只是不命中，通用规则仍正常返回。
func TestMatchToleratesNullItemTitle(t *testing.T) {
	// s、cleanup 是隔离数据库。
	s, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 是测试共用上下文。
	ctx := context.Background()
	// uid、cid 是规则所属用户与账号。
	uid, cid := seedAccount(t, s)
	// itemErr 是写入无标题商品的错误；空标题会以 NULL 落库。
	if itemErr := s.Items.UpsertBasic(ctx, &ItemInfoRow{CookieID: cid, ItemID: "untitled"}); itemErr != nil {
		t.Fatal(itemErr)
	}
	// name、config 分别是通用规则与名称规则。
	for name, config := range map[string]string{"generic": `{}`, "named": `{"product_match_mode":"name","product_name":"VIP","product_spec":"single"}`} {
		// createErr 是规则写入错误。
		if _, createErr := s.Automation.Create(ctx, AutomationRuleInput{UserID: uid, CookieID: cid, Name: name, TriggerType: "buyer_reviewed", Enabled: true, ConfigJSON: config,
			Actions: []AutomationActionInput{{ActionType: "send_text", MessageTemplate: "x", Enabled: true}}}); createErr != nil {
			t.Fatal(createErr)
		}
	}
	// matched、matchErr 是匹配结果。
	matched, matchErr := s.Automation.Match(ctx, cid, "untitled", "buyer_reviewed")
	if matchErr != nil || len(matched) != 1 || matched[0].Name != "generic" {
		t.Fatalf("匹配=%+v err=%v", matched, matchErr)
	}
}
