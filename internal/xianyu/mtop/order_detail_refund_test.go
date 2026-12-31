package mtop

import (
	"encoding/json"
	"testing"
)

// refundDetailFixture 是按 issue #256 脱敏响应裁剪的订单详情数据，不含真实订单、商品或买家标识。
const refundDetailFixture = `{"components":[{"render":"orderStatusVO","data":{"orderStatusInfo":{"descRichText":[{"text":"￥35.50","textColor":"0xFFF58300"},{"text":"退款已退回买家"}],"title":"交易成功，有退款"}}}],"utArgs":{"orderStatusName":"买家已确认收货，交易成功","orderMainTitle":"交易成功，有退款","orderStatus":"4"}}`

// TestParseOrderDetailRefund 验证退款标记只来自根节点状态与主标题，已退金额只在说明明确且唯一时给出。
func TestParseOrderDetailRefund(t *testing.T) {
	// title 是带退款的主标题片段，用于拼接各变体。
	const title = `"utArgs":{"orderStatus":"4","orderMainTitle":"交易成功，有退款"}`
	// cases 覆盖真实样例、非退款状态、无关位置的退款文字与金额无法确认的变体。
	cases := []struct {
		// name 是场景名；raw 是详情数据；amount 是期望金额；want 是期望退款标记。
		name, raw, amount string
		want              bool
	}{
		{name: "真实样例", raw: refundDetailFixture, amount: "35.50", want: true},
		{name: "普通成功", raw: `{"utArgs":{"orderStatus":"4","orderMainTitle":"交易成功"}}`},
		{name: "无退款", raw: `{"utArgs":{"orderStatus":"4","orderMainTitle":"交易成功，无退款"}}`},
		{name: "状态不是成功", raw: `{"utArgs":{"orderStatus":"3","orderMainTitle":"交易成功，有退款"}}`},
		{name: "退款文字在组件里", raw: `{"utArgs":{"orderStatus":"4"},"components":[{"orderMainTitle":"交易成功，有退款"}]}`},
		{name: "缺少状态参数", raw: `{}`},
		{name: "没有组件", raw: `{` + title + `}`, want: true},
		{name: "金额在无关组件", raw: `{` + title + `,"components":["x",{"render":"other","data":{"orderStatusInfo":{"descRichText":[{"text":"￥1"},{"text":"退款已退回买家"}]}}}]}`, want: true},
		{name: "没有到账文案", raw: `{` + title + `,"components":[{"render":"orderStatusVO","data":{"orderStatusInfo":{"descRichText":[{"text":"￥1"}]}}}]}`, want: true},
		{name: "两段金额", raw: `{` + title + `,"components":[{"render":"orderStatusVO","data":{"orderStatusInfo":{"descRichText":[{"text":"￥1"},{"text":"￥2"},{"text":"退款已退回买家"}]}}}]}`, want: true},
	}
	// testCase 是当前验证的详情变体。
	for _, testCase := range cases {
		// data 是解码后的详情数据。
		var data map[string]any
		// err 是测试夹具的 JSON 格式错误。
		if err := json.Unmarshal([]byte(testCase.raw), &data); err != nil {
			t.Fatal(err)
		}
		// result 是详情解析结果。
		result := parseOrderDetailData(data)
		if result.HasRefund != testCase.want || result.RefundAmount != testCase.amount {
			t.Errorf("%s: refund=%v amount=%q", testCase.name, result.HasRefund, result.RefundAmount)
		}
	}
}

// TestSoldOrderCompletedWithRefund 验证两种订单列表把“交易成功，有退款”识别为已完成并带退款标记，退款中的订单不受影响。
func TestSoldOrderCompletedWithRefund(t *testing.T) {
	// standard、ok 是通用列表的解析结果；残留的 fastRefund 标记不能让已结束的退款回到退款中。
	standard, ok := parseStandardSoldOrder(json.RawMessage(`{"bizOrderId":"1","orderStatus":"4","orderStatusMsg":"交易成功，有退款","fastRefund":true}`))
	if !ok || standard.OrderStatus != "completed" || !standard.HasRefund {
		t.Fatalf("通用列表: %+v", standard)
	}
	// refunding 是仍在退款中的通用列表订单。
	refunding, _ := parseStandardSoldOrder(json.RawMessage(`{"bizOrderId":"1","orderStatus":"4","orderStatusMsg":"交易成功","fastRefund":true}`))
	if refunding.OrderStatus != "refunding" || refunding.HasRefund {
		t.Fatalf("退款中订单: %+v", refunding)
	}
	// inRefund 是卖家工作台列表的退款中标记，true 时仍按退款中处理。
	for _, inRefund := range []bool{false, true} {
		// merchant、parsed 是卖家工作台列表的解析结果。
		merchant, parsed := parseSoldOrder(map[string]any{"commonData": map[string]any{"orderId": "1", "orderStatus": "交易成功，有退款", "inRefund": inRefund}})
		if !parsed || merchant.HasRefund == inRefund || (merchant.OrderStatus == "completed") == inRefund {
			t.Fatalf("inRefund=%v 解析结果: %+v", inRefund, merchant)
		}
	}
}
