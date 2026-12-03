package db

import (
	"context"
	"testing"
)

// TestMultiDB_AIReplyHandoffRoundTrip 验证 AI 转人工通知开关在 Get、ListForUser 与 UpsertSettings 间的读写一致且默认关闭。
func TestMultiDB_AIReplyHandoffRoundTrip(t *testing.T) {
	// target 表示当前执行回归的数据库方言目标。
	for _, target := range allTestTargets(t) {
		// target 是当前子测试独占的数据库目标副本。
		target := target
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx 是当前方言内全部操作共用的测试上下文。
			ctx := context.Background()
			// account、userID 是被测账号及其所属用户。
			account, userID := newOrderContextAccount(t, target, "handoff")
			// settings 是首次保存的设置：开关保持默认（关闭）。
			settings := AIReplySettings{CookieID: account, AIEnabled: true, MaxDiscountPercent: 10, MaxDiscountAmount: 100, MaxBargainRounds: 3, AIMode: "full_service"}
			// upsertErr 保存首次写入设置的错误。
			if upsertErr := target.store.AIReply.UpsertSettings(ctx, account, settings); upsertErr != nil {
				t.Fatalf("upsert: %v", upsertErr)
			}
			// got、err 是读回的设置及错误。
			got, err := target.store.AIReply.Get(ctx, account)
			if err != nil || got.HandoffEnabled {
				t.Fatalf("默认应关闭: %+v err=%v", got, err)
			}
			settings.HandoffEnabled = true
			if err = target.store.AIReply.UpsertSettings(ctx, account, settings); err != nil {
				t.Fatalf("upsert on: %v", err)
			}
			if got, err = target.store.AIReply.Get(ctx, account); err != nil || !got.HandoffEnabled {
				t.Fatalf("开启后应为 true: %+v err=%v", got, err)
			}
			// listed 是用户级列表读取结果。
			listed, err := target.store.AIReply.ListForUser(ctx, userID)
			if err != nil || len(listed) != 1 || !listed[0].HandoffEnabled {
				t.Fatalf("列表应反映开关: %+v err=%v", listed, err)
			}
		})
	}
}
