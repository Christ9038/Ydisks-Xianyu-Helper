package db

import (
	"context"
	"testing"
)

// TestMultiDB_AutomationBuyerDailyClaims 验证三方言下名额首占、同单重入、异单拒绝、跨日与跨触发类型放行和过期清理。
func TestMultiDB_AutomationBuyerDailyClaims(t *testing.T) {
	// target 是当前可用的独立方言数据库。
	for _, target := range allTestTargets(t) {
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// ctx、rules 是本方言用例的上下文和规则仓储。
			ctx, rules := context.Background(), target.store.Automation
			// first 是首个订单占用的名额。
			first := BuyerDailyClaim{CookieID: "daily-cookie", BuyerID: "daily-buyer", TriggerType: "buyer_reviewed", Day: "2026-12-18", OrderID: "order-a"}
			// other 是同一买家当天的另一订单。
			other := first
			other.OrderID = "order-b"
			// assertClaim 断言一次占位结果。
			assertClaim := func(claim BuyerDailyClaim, want bool) {
				t.Helper()
				// got、err 是占位结果及错误。
				got, err := rules.ClaimBuyerDaily(ctx, claim)
				if err != nil || got != want {
					t.Fatalf("claim=%+v got=%v want=%v err=%v", claim, got, want, err)
				}
			}
			// taken、err 是空名额的只读查询结果。
			if taken, err := rules.HasBuyerDailyClaimByOther(ctx, other); err != nil || taken {
				t.Fatalf("空名额 taken=%v err=%v", taken, err)
			}
			assertClaim(first, true)
			assertClaim(first, true)
			assertClaim(other, false)
			// taken、err 是他单占用后的只读查询结果。
			if taken, err := rules.HasBuyerDailyClaimByOther(ctx, other); err != nil || !taken {
				t.Fatalf("他单应看到占用 taken=%v err=%v", taken, err)
			}
			// nextDay、otherTrigger 分别是次日和另一触发类型的名额。
			nextDay, otherTrigger := other, other
			nextDay.Day = "2026-12-19"
			otherTrigger.TriggerType = "review_missing_timeout"
			assertClaim(nextDay, true)
			assertClaim(otherTrigger, true)
			// removed、err 是清理结果。
			removed, err := rules.PruneBuyerDailyClaims(ctx, "2026-12-19")
			if err != nil || removed != 2 {
				t.Fatalf("removed=%d err=%v", removed, err)
			}
			// count、err 是账号启用规则数。
			if count, err := rules.CountEnabledRulesByTrigger(ctx, "daily-cookie", "buyer_reviewed"); err != nil || count != 0 {
				t.Fatalf("count=%d err=%v", count, err)
			}
		})
	}
}
