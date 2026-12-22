package adapter

import "testing"

// TestReplaceAPIJSONValueDoesNotExpandReplacement 验证订单字段值中的占位符原样保留，结果不随 map 遍历顺序变化。
func TestReplaceAPIJSONValueDoesNotExpandReplacement(t *testing.T) {
	// variables 中规格值恰好是另一个占位符。
	variables := map[string]string{"{spec_value}": "{order_id}", "{order_id}": "o1"}
	// round 多次执行以排除偶然遍历顺序。
	for round := 0; round < 50; round++ {
		// got 是替换后的字符串值。
		if got := replaceAPIJSONValue("{spec_value}|{order_id}", variables); got != "{order_id}|o1" {
			t.Fatalf("替换结果=%v", got)
		}
	}
}
