package adapter

import (
	"context"
	"testing"
	"time"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

// agentNotifierStub 记录带标识的账号事件、未回复与批次结束上报。
type agentNotifierStub struct {
	// ref 是人工请求事件携带的标识。
	ref map[string]string
	// unanswered 是上报的会话标识。
	unanswered []string
	// batches 是上报的“账号:批次:状态”。
	batches []string
}

// NotifyAccountAlert 满足基础通知接口。
func (s *agentNotifierStub) NotifyAccountAlert(string, string, string, string) {}

// NotifyAccountEventRef 记录标识。
func (s *agentNotifierStub) NotifyAccountEventRef(_, _, _, _, _ string, ref map[string]string) {
	s.ref = ref
}

// NotifyChatUnanswered 记录会话。
func (s *agentNotifierStub) NotifyChatUnanswered(_ context.Context, _, chatID, _, _ string) {
	s.unanswered = append(s.unanswered, chatID)
}

// NotifyPublishBatchFinished 记录批次终态。
func (s *agentNotifierStub) NotifyPublishBatchFinished(_ context.Context, accountID, batchID, status string) {
	s.batches = append(s.batches, accountID+":"+batchID+":"+status)
}

// TestAdapterForwardsAgentEvents 验证适配器把人工请求标识与未回复事件交给具备能力的通知器。
func TestAdapterForwardsAgentEvents(t *testing.T) {
	// stub 是通知器替身。
	stub := &agentNotifierStub{}
	// adapter 只装配通知器。
	adapter := &Adapter{notifier: stub}
	// request 是会话标识。
	request := engine.ChatManualRequest{AccountID: "a", ChatID: "c", ItemID: "i", BuyerID: "b"}
	// err 是本步骤期望检查的错误。
	if err := adapter.RequestManualReply(context.Background(), request); err != nil || stub.ref["chat_id"] != "c" || stub.ref["buyer_id"] != "b" {
		t.Fatalf("ref=%v err=%v", stub.ref, err)
	}
	// err 是本步骤期望检查的错误。
	if err := adapter.ReportUnanswered(context.Background(), request); err != nil || len(stub.unanswered) != 1 {
		t.Fatalf("unanswered=%v err=%v", stub.unanswered, err)
	}
	// err 是本步骤期望检查的错误。
	if err := (&Adapter{}).ReportUnanswered(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}

// TestNotifyingBatchRepositoryReportsFinished 验证批次收口成功后按账号去重上报，收口失败不上报。
func TestNotifyingBatchRepositoryReportsFinished(t *testing.T) {
	// store、cleanup 是隔离数据库与清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// stub 记录上报。
	stub := &agentNotifierStub{}
	// repository 是带上报的批次仓储。
	repository := NewNotifyingItemBatchRepository(NewItemBatchRepository(store), stub, nil)
	// batch 是两行同账号的测试批次。
	batch := itemapp.BatchPreviewPersistenceBatch{ID: "agent-batch", UserID: 1, DefaultCookieID: "cid", Filename: "a.csv", UploadDir: t.TempDir(), Status: "pending"}
	// rows 是批次明细。
	rows := []itemapp.BatchPreviewRow{{RowNo: 1, CookieID: "cid", Title: "a", Price: "1", Quantity: 1}, {RowNo: 2, CookieID: "cid", Title: "b", Price: "1", Quantity: 1}}
	// err 是本步骤期望检查的错误。
	if err := repository.CreateBatch(ctx, batch, rows); err != nil {
		t.Fatal(err)
	}
	// claimed 表示本次领取是否成功；err 是本步骤期望检查的错误。
	if claimed, err := repository.ClaimBatch(ctx, batch.ID, "w", time.Now().Add(time.Minute).Unix()); err != nil || !claimed {
		t.Fatalf("claim=%v err=%v", claimed, err)
	}
	// finished 表示批次是否已收口。
	if _, finished, _ := repository.FinalizeBatch(ctx, batch.ID, "w"); finished || len(stub.batches) != 0 {
		t.Fatal("未完成批次不应收口或上报")
	}
	// listed、err 是批次明细。
	listed, err := repository.ListBatchRows(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	// row 是当前明细，逐行标记失败以进入终态。
	for _, row := range listed {
		// claimErr 是领取行时的错误；claimed 表示本次领取是否成功。
		if claimed, claimErr := repository.ClaimRow(ctx, row.ID, "w"); claimErr != nil || !claimed {
			t.Fatalf("row claim=%v err=%v", claimed, claimErr)
		}
		// markErr 是写入失败状态时的错误；marked 表示失败状态是否写入。
		if marked, markErr := repository.MarkClaimedRowFailed(ctx, row.ID, "w", "x", "publish"); markErr != nil || !marked {
			t.Fatalf("row mark=%v err=%v", marked, markErr)
		}
	}
	// status、finished、finishErr 是收口结果。
	status, finished, finishErr := repository.FinalizeBatch(ctx, batch.ID, "w")
	if finishErr != nil || !finished || len(stub.batches) != 1 || stub.batches[0] != "cid:agent-batch:"+status {
		t.Fatalf("status=%s finished=%v err=%v batches=%v", status, finished, finishErr, stub.batches)
	}
}

// TestAPIAccessTokenRepositoryListAudit 验证审计投影与数据库错误传播。
func TestAPIAccessTokenRepositoryListAudit(t *testing.T) {
	// store、cleanup 是隔离的测试仓储。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是本用例上下文。
	ctx := context.Background()
	// err 是登记审计的错误。
	if _, _, err := store.APIAccessTokens.BeginWriteAudit(ctx, db.APIAccessTokenAudit{TokenID: "k", UserID: 3, Method: "PUT", Path: "/api/v1/x", CreatedAt: 100}, 0); err != nil {
		t.Fatal(err)
	}
	// repository 是被测适配器。
	repository := NewAPIAccessTokenRepository(store.APIAccessTokens)
	// entries、err 是投影后的应用层条目。
	entries, err := repository.ListAudit(ctx, 3, "k", 5)
	if err != nil || len(entries) != 1 || entries[0].Method != "PUT" || entries[0].CreatedAt != 100 {
		t.Fatalf("entries=%+v err=%v", entries, err)
	}
	// canceled、cancel 用于触发数据库错误。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	// err 是取消后的读取错误。
	if _, err := repository.ListAudit(canceled, 3, "k", 5); err == nil {
		t.Fatal("取消的上下文应返回错误")
	}
}
