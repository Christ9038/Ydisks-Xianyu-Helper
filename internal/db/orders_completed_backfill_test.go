package db

import (
	"testing"
	"time"
)

// TestShouldBackfillCompletedAt 验证订单列表只能补记跟踪中订单的近期确认收货时间。
func TestShouldBackfillCompletedAt(t *testing.T) {
	// now 是固定判定时间。
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	// recent、stale 分别是窗口内与窗口外的确认收货时间。
	recent, stale := now.Add(-time.Hour).Format(time.RFC3339), now.Add(-73*time.Hour).Format(time.RFC3339)
	// cases 列出原状态、已有时间、新状态、候选时间与预期。
	cases := []struct {
		// name 是用例名；existing、stored 是本地原状态与确认收货时间。
		name, existing, stored string
		// status、at 是本次同步给出的状态与时间。
		status, at string
		// want 表示是否允许写入。
		want bool
	}{
		{"已发货转成功", "shipped", "", "completed", recent, true},
		{"历史数字码待发货", "2", "", "completed", recent, true},
		{"新发现订单", "unknown", "", "completed", recent, false},
		{"原本已完成", "completed", "", "completed", recent, false},
		{"超出窗口", "shipped", "", "completed", stale, false},
		{"已有时间", "shipped", recent, "completed", recent, false},
		{"未成功", "shipped", "", "cancelled", recent, false},
		{"时间格式错误", "shipped", "", "completed", "bad", false},
	}
	// tc 是当前用例。
	for _, tc := range cases {
		// got 是判定结果。
		got := shouldBackfillCompletedAt(tc.existing, tc.stored, OrderUpsertOpts{OrderStatus: tc.status, CompletedAt: tc.at}, now)
		if got != tc.want {
			t.Errorf("%s: got=%v want=%v", tc.name, got, tc.want)
		}
	}
}
