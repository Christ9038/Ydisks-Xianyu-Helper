package mtop

import "testing"

// TestPublishPayloadKeepsTitleSeparateFromDescription 验证发布载荷声明标题与描述分离，
// 否则平台会丢弃用户填写的标题、改用描述前若干字展示（issue #143）。
func TestPublishPayloadKeepsTitleSeparateFromDescription(t *testing.T) {
	// separate 保存编辑回填时平台可能给出的标志取值与期望的提交值。
	for name, separate := range map[string]struct {
		// raw 是 editDetail 返回的原始取值。
		raw any
		// want 是提交给 edit 接口的取值。
		want any
	}{
		"字符串真": {raw: "true", want: true},
		"字符串假": {raw: "false", want: false},
		"布尔真":  {raw: true, want: true},
	} {
		// payload 是编辑回填载荷。
		payload := map[string]any{"itemTextDTO": map[string]any{"title": "标题", "desc": "描述", "titleDescSeparate": separate.raw}}
		normalizeItemEditBooleans(payload)
		// got 是标准化后的标志值。
		if got := payload["itemTextDTO"].(map[string]any)["titleDescSeparate"]; got != separate.want {
			t.Fatalf("%s: titleDescSeparate=%#v，期望 %#v", name, got, separate.want)
		}
	}
	// absent 是平台未返回该标志时的载荷，不得凭空补值。
	absent := map[string]any{"itemTextDTO": map[string]any{"title": "标题"}}
	normalizeItemEditBooleans(absent)
	// exists 表示标准化是否新增了标志。
	if _, exists := absent["itemTextDTO"].(map[string]any)["titleDescSeparate"]; exists {
		t.Fatal("平台未返回标志时不应新增")
	}
}
