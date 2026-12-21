package automation

import (
	"context"
	"strings"
	"testing"
)

// capturingTriggerNotifier 记录最近一次成功通知正文，供摘要格式测试断言。
type capturingTriggerNotifier struct {
	// message 保存最后一次收到的通知正文。
	message string
}

// NotifyAutomationRun 实现基础通知接口，记录兼容路径下的通知正文。
func (n *capturingTriggerNotifier) NotifyAutomationRun(_ context.Context, _ int64, _, _, _, _, message, _ string) {
	n.message = message
}

// NotifyAutomationRunForTrigger 实现按触发类型发送的可选接口，记录通知正文。
func (n *capturingTriggerNotifier) NotifyAutomationRunForTrigger(_ context.Context, _ string, _ int64, _, _, _, _, message, _ string) {
	n.message = message
}

// TestDisplayOrderAmount 验证订单成交金额在纯数字、货币符号、千分位与异常输入下的展示规则。
func TestDisplayOrderAmount(t *testing.T) {
	// cases 定义输入金额与期望展示文本的测试矩阵。
	cases := []struct {
		// in 是待格式化的原始金额文本。
		in string
		// want 是期望返回的规范化展示文本。
		want string
	}{
		{in: "30.00", want: "¥30.00"},
		{in: "¥30.00", want: "¥30.00"},
		{in: "￥30", want: "￥30"},
		{in: "1,980.00", want: "¥1,980.00"},
		{in: "", want: ""},
		{in: "   ", want: ""},
		{in: "abc", want: ""},
	}
	// tc 保存当前金额用例。
	for _, tc := range cases {
		// got 保存实际格式化结果。
		if got := displayOrderAmount(tc.in); got != tc.want {
			t.Errorf("displayOrderAmount(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestFormatDeliveryOrderSummary 验证标题、规格与实际成交金额在不同缺失组合下的摘要拼接结果。
func TestFormatDeliveryOrderSummary(t *testing.T) {
	// cases 定义标题、规格、金额组合与期望摘要。
	cases := []struct {
		// name 是子用例名称。
		name string
		// title 是商品标题。
		title string
		// spec 是订单规格。
		spec string
		// amount 是订单实际成交金额。
		amount string
		// want 是期望生成的摘要文本。
		want string
	}{
		{name: "完整信息", title: "示例数字商品", spec: "标准档", amount: "29.90", want: "示例数字商品 · 标准档 · ¥29.90"},
		{name: "仅标题与金额", title: "示例数字商品", spec: " ", amount: "15.00", want: "示例数字商品 · ¥15.00"},
		{name: "仅标题与规格", title: "示例数字商品", spec: "进阶档", amount: "", want: "示例数字商品 · 进阶档"},
		{name: "仅标题", title: " 示例数字商品 ", spec: "", amount: "invalid", want: "示例数字商品"},
		{name: "标题缺失回退空串", title: " ", spec: "标准档", amount: "29.90", want: ""},
	}
	// tc 保存当前摘要测试矩阵项。
	for _, tc := range cases {
		// got 保存实际拼接摘要。
		if got := formatDeliveryOrderSummary(tc.title, tc.spec, tc.amount); got != tc.want {
			t.Errorf("%s: formatDeliveryOrderSummary(%q, %q, %q) = %q, want %q", tc.name, tc.title, tc.spec, tc.amount, got, tc.want)
		}
	}
}

// TestDeliveryNotifierSuccessSummary 验证成功通知在摘要可用时包含商品信息并保留触发器名、订单号与发送条数，不可用时回退原格式。
func TestDeliveryNotifierSuccessSummary(t *testing.T) {
	// probe 记录断言所需的通知正文。
	probe := &capturingTriggerNotifier{}
	// task 描述付款发货任务快照。
	task := Task{
		AccountID:   "acc-1",
		ItemID:      "item-1",
		OrderID:     "order-1001",
		TriggerType: TriggerOrderPaid,
		SpecValue:   "进阶档",
		Amount:      "30.00",
	}

	// withSummary 覆盖正常返回商品标题的场景。
	withSummary := deliveryNotifier{
		current: func() Notifier { return probe },
		itemTitle: func(_ context.Context, _, _ string) string {
			return "示例数字商品"
		},
	}
	withSummary.notifyResult(context.Background(), task, 10, "success", 2, "")
	// wantWithSummary 是包含摘要且保留完整元信息的期望正文。
	wantWithSummary := "✅ 付款发货成功：示例数字商品 · 进阶档 · ¥30.00（订单 order-1001，已发送 2 条）"
	if probe.message != wantWithSummary {
		t.Fatalf("摘要通知正文不匹配：got %q, want %q", probe.message, wantWithSummary)
	}

	// fallbackNotifier 覆盖未注入回调或查不到商品标题的降级场景。
	fallbackNotifier := deliveryNotifier{
		current: func() Notifier { return probe },
		itemTitle: func(_ context.Context, _, _ string) string {
			return ""
		},
	}
	fallbackNotifier.notifyResult(context.Background(), task, 11, "success", 1, "")
	// wantFallback 是摘要为空时的默认正文。
	wantFallback := "✅ 付款发货成功（订单 order-1001，已发送 1 条）"
	if probe.message != wantFallback {
		t.Fatalf("回退通知正文不匹配：got %q, want %q", probe.message, wantFallback)
	}

	// nilCallbackNotifier 覆盖未注入 itemTitle 回调的兼容场景。
	nilCallbackNotifier := deliveryNotifier{
		current: func() Notifier { return probe },
	}
	nilCallbackNotifier.notifyResult(context.Background(), task, 12, "success", 1, "")
	if !strings.Contains(probe.message, "订单 order-1001") || strings.Contains(probe.message, "进阶档") {
		t.Fatalf("未注入标题回调时应回退默认格式：got %q", probe.message)
	}
}
