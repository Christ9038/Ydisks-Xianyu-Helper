package automation

import "testing"

// TestHasPlatformCardEvidence 验证只有协议字段能证明平台卡片，文案本身不能。
func TestHasPlatformCardEvidence(t *testing.T) {
	// frame 构造带指定方向和扩展字段的常规帧；文案固定为买家也可能手写的内容。
	frame := func(direction, extJSON string) map[string]any {
		return map[string]any{"1": map[string]any{"7": direction, "10": map[string]any{"reminderContent": "我已拍下，麻烦发货", "extJson": extJSON}}}
	}
	// name、raw 是具备平台证据的场景与报文。
	for name, raw := range map[string]map[string]any{
		"系统方向": frame("1", `{}`), "交易卡片": frame("", `{"contentType":"26"}`), "评价提醒": frame("", `{"contentType":"25"}`),
		"平台提示": frame("", `{"contentType":"14"}`), "业务键": frame("", `{"contentType":"1","updateKey":"1:2:10:BUYER_RATE_SELLER:26"}`),
	} {
		if !HasPlatformCardEvidence(raw) {
			t.Fatalf("%s 应视为平台卡片", name)
		}
	}
	if HasPlatformCardEvidence(frame("", `{"contentType":"1"}`)) || HasPlatformCardEvidence(nil) {
		t.Fatal("仅凭文案不能视为平台卡片")
	}
}
