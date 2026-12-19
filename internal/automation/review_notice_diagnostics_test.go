package automation

import (
	"strings"
	"testing"
)

// TestDetectUnrecognizedReviewNotice 覆盖疑似评价卡片诊断的各分支：已识别、被方向门禁丢弃、缺少业务键、普通聊天、买家副本和无关消息。
func TestDetectUnrecognizedReviewNotice(t *testing.T) {
	// cases 列出原始报文、期望是否命中及期望原因与业务键形状。
	cases := []struct {
		// name 是用例名称。
		name string
		// raw 是解密后的 WebSocket 报文。
		raw string
		// want 表示是否应输出诊断。
		want bool
		// reason、shape 是期望的原因和业务键形状。
		reason, shape string
	}{
		{
			name: "已识别的评价卡片不输出诊断",
			raw:  `{"1":{"2":"62904549781@goofish","10":{"redReminder":"有新交易评价","reminderContent":"[我完成了评价]","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:BUYER_RATE_SELLER:26\",\"contentType\":\"26\"}"}}}`,
		},
		{
			name:   "带评价业务键但被标为普通聊天方向",
			raw:    `{"1":{"2":"62904549781@goofish","7":2,"10":{"redReminder":"有新交易评价","reminderContent":"[我完成了评价]","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:BUYER_RATE_SELLER:26\",\"contentType\":\"26\"}"}}}`,
			want:   true,
			reason: "not_system_message",
			shape:  "{chat}:{order}:10:BUYER_RATE_SELLER:26",
		},
		{
			name:   "像评价卡片但业务键不同",
			raw:    `{"1":{"2":"62904549781@goofish","10":{"redReminder":"有新交易评价","reminderContent":"[对方完成了评价]","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:RATE_NEW_KEY:26\",\"contentType\":\"26\"}"}}}`,
			want:   true,
			reason: "other_rate_key",
			shape:  "{chat}:{order}:10:RATE_NEW_KEY:26",
		},
		{
			name:   "只有内容类型 26 且没有业务键",
			raw:    `{"1":{"2":"62904549781@goofish","6":{"3":{"4":"26"}},"10":{"reminderContent":"评价通知"}}}`,
			want:   true,
			reason: "missing_review_key",
		},
		{
			name: "买家在普通聊天里提到评价不输出诊断",
			raw:  `{"1":{"2":"62904549781@goofish","7":2,"10":{"reminderContent":"我稍后给你交易评价","reminderTitle":"买家昵称"}}}`,
		},
		{
			name:   "明确买家副本单独标记",
			raw:    `{"1":{"2":"62904549781@goofish","10":{"redReminder":"有新交易评价","reminderContent":"[我完成了评价]","bizTag":"{\"taskName\":\"交易评价_买家\"}","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:OTHER:26\",\"contentType\":\"26\"}"}}}`,
			want:   true,
			reason: "buyer_role_copy",
			shape:  "{chat}:{order}:10:OTHER:26",
		},
		{
			name:   "卖家评价类业务键",
			raw:    `{"1":{"2":"62904549781@goofish","10":{"reminderContent":"系统通知","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:SELLER_RATE_BUYER:6\",\"contentType\":\"6\"}"}}}`,
			want:   true,
			reason: "other_rate_key",
			shape:  "{chat}:{order}:10:SELLER_RATE_BUYER:6",
		},
		{
			name:   "双方互评提示词",
			raw:    `{"1":{"2":"62904549781@goofish","10":{"redReminder":"双方已完成互评","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:DONE:6\",\"contentType\":\"6\"}"}}}`,
			want:   true,
			reason: "missing_review_key",
			shape:  "{chat}:{order}:10:DONE:6",
		},
		{
			name: "OPERATE 类业务键不误判为评价",
			raw:  `{"1":{"2":"62904549781@goofish","10":{"reminderContent":"系统通知","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:OPERATE_DONE:6\",\"contentType\":\"6\"}"}}}`,
		},
		{
			name: "服务评价邀请等无关卡片不输出诊断",
			raw:  `{"1":{"2":"62904549781@goofish","10":{"reminderContent":"邀请你为本次服务打分","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:SERVICE_INVITE:6\",\"contentType\":\"6\"}"}}}`,
		},
	}
	// tc 是当前用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// notice、ok 是诊断结果。
			notice, ok := DetectUnrecognizedReviewNotice(mustMap(t, tc.raw))
			if ok != tc.want {
				t.Fatalf("ok=%v want %v notice=%+v", ok, tc.want, notice)
			}
			if !tc.want {
				return
			}
			if notice.Reason != tc.reason || notice.KeyShape != tc.shape || notice.ChatID != "62904549781" {
				t.Fatalf("notice=%+v want reason=%q shape=%q", notice, tc.reason, tc.shape)
			}
		})
	}
	if // ok 表示 nil 报文是否被误判为疑似评价卡片。
	_, ok := DetectUnrecognizedReviewNotice(nil); ok {
		t.Fatal("nil 报文不应输出诊断")
	}
}

// TestReviewNoticeKeyShapeHidesIdentifiers 验证业务键形状只保留短数字与大写类型段，长数字、混合文本被替换且超长键被截断。
func TestReviewNoticeKeyShapeHidesIdentifiers(t *testing.T) {
	// shape 是包含会话、订单、长数字、小写文本和超长段数的业务键形状。
	shape := reviewNoticeKeyShape("c1:o1:1234567890:nick name:10:RATE:26:A:B:C", "c1", "o1")
	if shape != "{chat}:{order}:{id}:{text}:10:RATE:26:A" {
		t.Fatalf("shape=%q", shape)
	}
	if strings.Contains(shape, "nick") || strings.Contains(shape, "1234567890") {
		t.Fatalf("形状不得包含标识或文本，got %q", shape)
	}
	if reviewNoticeKeyShape("  ", "", "") != "" || reviewNoticeKeySegment("") != "" {
		t.Fatal("空业务键应返回空形状")
	}
	if reviewNoticeKeySegment(strings.Repeat("A", 41)) != "{text}" {
		t.Fatal("超长大写段应替换为占位符")
	}
}
