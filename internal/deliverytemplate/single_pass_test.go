package deliverytemplate

import "testing"

// TestReplaceDoesNotExpandValues 验证昵称或卡密中的变量写法原样输出，不会带出其他卡密。
func TestReplaceDoesNotExpandValues(t *testing.T) {
	// got 是渲染结果。
	got := Replace("{{buyer_nickname}}|{{cards.a}}|{{custom.k}}|{{cards.none}}", VariableValues{
		BuyerNickname: "{{cards.secret}}",
		CardValues:    map[string]string{"a": "{{custom.k}}", "secret": "SECRET"},
		CustomValues:  map[string]string{"k": "{{order_id}}"},
		OrderID:       "1",
	})
	if got != "{{cards.secret}}|{{custom.k}}|{{order_id}}|{{cards.none}}" {
		t.Fatalf("got=%s", got)
	}
}
