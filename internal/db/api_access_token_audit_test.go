package db

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// TestMultiDB_APIAccessTokenAudit 在各方言上验证审计登记、预算计数（不计 429）、状态回填、
// 归属隔离与过期清理。
func TestMultiDB_APIAccessTokenAudit(t *testing.T) {
	// target 是当前执行回归的数据库方言目标。
	for _, target := range allTestTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是本方言用例的上下文。
			ctx := context.Background()
			// repository 是令牌仓储。
			repository := target.store.APIAccessTokens
			// tokenID 保证外部数据库重复执行时互不干扰。
			tokenID := fmt.Sprintf("audit-%d-%d", time.Now().UnixNano(), atomic.AddUint64(&multidbCounter, 1))
			// now 是基准 Unix 秒数。
			now := time.Now().Unix()
			// begin 在指定时刻登记一条写请求审计。
			begin := func(at int64) (int64, int) {
				// id、used、err 是登记结果。
				id, used, err := repository.BeginWriteAudit(ctx, APIAccessTokenAudit{TokenID: tokenID, UserID: 7, TokenPrefix: "ydk_live_x", Method: "POST", Path: "/api/v1/x", CreatedAt: at}, now-3600)
				if err != nil {
					t.Fatal(err)
				}
				return id, used
			}
			begin(now - apiAccessTokenAuditRetentionSeconds - 10)
			// limited、used 是第一条窗口内记录。
			limited, used := begin(now)
			if used != 1 {
				t.Fatalf("used=%d，窗口外记录不应计数", used)
			}
			// err 是回填限流状态的错误。
			if err := repository.FinishWriteAudit(ctx, limited, 429); err != nil {
				t.Fatal(err)
			}
			if _, used = begin(now); used != 1 {
				t.Fatalf("used=%d，429 记录不应占预算", used)
			}
			// records、err 是所有者读到的审计。
			records, err := repository.ListWriteAudit(ctx, 7, tokenID, 10)
			if err != nil || len(records) != 2 || records[1].Status != 429 || records[0].Status != 0 {
				t.Fatalf("records=%+v err=%v", records, err)
			}
			// others、err 是其他用户的查询结果。
			others, err := repository.ListWriteAudit(ctx, 8, tokenID, 10)
			if err != nil || len(others) != 0 {
				t.Fatalf("others=%+v err=%v", others, err)
			}
			// canceled、cancel 用于覆盖数据库调用失败分支。
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			// err 是取消后的登记错误。
			if _, _, err := repository.BeginWriteAudit(canceled, APIAccessTokenAudit{TokenID: tokenID}, 0); err == nil {
				t.Fatal("取消的上下文应返回错误")
			}
			// err 是取消后的读取错误。
			if _, err := repository.ListWriteAudit(canceled, 7, tokenID, 1); err == nil {
				t.Fatal("取消的上下文应返回错误")
			}
		})
	}
}
