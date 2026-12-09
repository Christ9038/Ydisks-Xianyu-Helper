package engine

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

// TestDispatcherLogsUnrecognizedReviewNotice 验证带评价业务键但被标为普通聊天方向的卡片会输出不含正文的 INFO 诊断，而已识别的评价卡片不会。
func TestDispatcherLogsUnrecognizedReviewNotice(t *testing.T) {
	// cases 是报文与期望是否输出诊断。
	cases := map[string]struct {
		// raw 是解密后的 WebSocket 报文。
		raw string
		// want 表示是否应输出诊断日志。
		want bool
	}{
		"方向门禁丢弃": {raw: `{"1":{"2":"62904549781@goofish","7":2,"10":{"redReminder":"有新交易评价","reminderContent":"[我完成了评价]正文秘密","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:BUYER_RATE_SELLER:26\",\"contentType\":\"26\"}"}}}`, want: true},
		"已识别":    {raw: `{"1":{"2":"62904549781@goofish","10":{"redReminder":"有新交易评价","reminderContent":"[我完成了评价]","extJson":"{\"updateKey\":\"62904549781:3310145690545023994:10:BUYER_RATE_SELLER:26\",\"contentType\":\"26\"}"}}}`},
	}
	// name、tc 是当前用例名称与报文。
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// output 收集分发器日志。
			var output bytes.Buffer
			// dispatcher 使用同步分发入口；未注入处理器时系统事件只被丢弃，不访问网络或数据库。
			dispatcher := newMessageDispatcher(messageDispatcherConfig{
				CookieID: "cid",
				Logger:   slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelInfo})),
			})
			// raw 是解码后的报文。
			var raw map[string]any
			// decodeErr 是夹具解码错误。
			if decodeErr := json.Unmarshal([]byte(tc.raw), &raw); decodeErr != nil {
				t.Fatal(decodeErr)
			}
			dispatcher.handleMessage(raw)
			// logged 表示是否输出了诊断。
			logged := strings.Contains(output.String(), "收到疑似评价卡片但未识别为买家评价")
			if logged != tc.want {
				t.Fatalf("logged=%v want %v output=%s", logged, tc.want, output.String())
			}
			if tc.want && (!strings.Contains(output.String(), "reason=not_system_message") || !strings.Contains(output.String(), "BUYER_RATE_SELLER") || strings.Contains(output.String(), "正文秘密")) {
				t.Fatalf("诊断应含原因与业务键形状且不含正文，output=%s", output.String())
			}
		})
	}
}
