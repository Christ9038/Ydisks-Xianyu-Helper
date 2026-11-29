package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/agentevent"
	"xianyu-go/internal/db"
)

// TestAgentEventOutboxBodies 验证 Agent 渠道收到不含正文的结构化报文、事件标识稳定，且专属事件不投递给人工渠道。
func TestAgentEventOutboxBodies(t *testing.T) {
	// repository 同时绑定一个人工渠道与一个 Agent 渠道，二者订阅全部类别。
	repository := &queueRepository{scriptedOutboxRepository: &scriptedOutboxRepository{}, channels: []db.NotificationChannel{
		{ID: 1, Type: "webhook"}, {ID: 2, Type: agentevent.ChannelType},
	}}
	// notifier 是被测通知器。
	notifier := NewWithRepository("", repository, nilLogger())
	notifier.NotifyChatMessage(context.Background(), "acc", "名称", "chat", "买家", "peer", "item", "text", "我的手机号是秘密内容", "key-1")
	if len(repository.enqueued) != 2 {
		t.Fatalf("enqueued=%+v", repository.enqueued)
	}
	// event 是 Agent 渠道报文。
	var event agentevent.Event
	// err 是本步骤期望检查的错误。
	if err := json.Unmarshal([]byte(repository.enqueued[1].Body), &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "chat.message_received" || event.AccountID != "acc" || event.Ref["chat_id"] != "chat" || event.Ref["buyer_id"] != "peer" ||
		strings.Contains(repository.enqueued[1].Body, "秘密内容") || !strings.Contains(repository.enqueued[0].Body, "收到买家消息") {
		t.Fatalf("bodies=%+v", repository.enqueued)
	}
	// firstID 是首次生成的事件标识。
	firstID := event.EventID
	notifier.NotifyChatMessage(context.Background(), "acc", "名称", "chat", "买家", "peer", "item", "text", "x", "key-1")
	if !strings.Contains(repository.enqueued[1].Body, firstID) {
		t.Fatal("同一业务事实的事件标识应稳定")
	}
	// emit 依次触发两类 Agent 专属事件。
	for _, emit := range []func(){
		func() { notifier.NotifyChatUnanswered(context.Background(), "acc", "chat", "", "peer") },
		func() { notifier.NotifyPublishBatchFinished(context.Background(), "acc", "batch", "completed") },
	} {
		repository.enqueued = nil
		emit()
		if len(repository.enqueued) != 1 || repository.enqueued[0].ChannelID != 2 {
			t.Fatalf("专属事件只应投递 Agent 渠道: %+v", repository.enqueued)
		}
	}
	repository.enqueued = nil
	// 账号事件没有幂等键，只有 outbox worker 启动后才走持久化队列，这里直接置位模拟生产状态。
	notifier.started.Store(true)
	notifier.NotifyAccountEventRef("acc", EventChatManualRequested, "warn", "标题", "正文秘密", map[string]string{"chat_id": "c"})
	if len(repository.enqueued) != 2 || strings.Contains(repository.enqueued[1].Body, "正文秘密") || !strings.Contains(repository.enqueued[1].Body, `"chat_id":"c"`) {
		t.Fatalf("ref event=%+v", repository.enqueued)
	}
}

// TestSendAgentEventSignsPayload 验证投递请求带可验签的请求头、测试文本被包装为测试事件，以及配置与响应错误。
func TestSendAgentEventSignsPayload(t *testing.T) {
	// secret 是测试签名密钥。
	secret := "0123456789abcdef"
	// received 保存最近一次报文。
	var received []byte
	// status 控制接收端返回码。
	status := http.StatusOK
	// server 是验签的本地接收端。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received, _ = io.ReadAll(r.Body)
		// err 是本步骤期望检查的错误。
		if err := agentevent.Verify(secret, r.Header.Get(agentevent.TimestampHeader), r.Header.Get(agentevent.SignatureHeader), received, time.Now(), agentevent.DefaultTolerance); err != nil {
			t.Errorf("verify: %v", err)
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	// notifier 使用可访问本地接收端的客户端。
	notifier := NewWithRepository("", &scriptedOutboxRepository{}, nilLogger())
	notifier.httpc = server.Client()
	// channel 是 Agent 渠道配置。
	channel := db.NotificationChannel{Type: agentevent.ChannelType, Config: `{"webhook_url":"` + server.URL + `","secret":"` + secret + `"}`}
	// err 是本步骤期望检查的错误。
	if err := notifier.send(channel, `{"version":1,"event_id":"e"}`); err != nil || string(received) != `{"version":1,"event_id":"e"}` {
		t.Fatalf("send: %v %s", err, received)
	}
	// err 是本步骤期望检查的错误。
	if err := notifier.send(channel, "测试消息"); err != nil || !strings.Contains(string(received), `"system.test"`) {
		t.Fatalf("test send: %v %s", err, received)
	}
	status = http.StatusInternalServerError
	// err 是本步骤期望检查的错误。
	if err := notifier.send(channel, "x"); err == nil {
		t.Fatal("非 2xx 应返回错误以触发重试")
	}
	// config 是无效配置。
	for _, config := range []string{`{}`, `{"webhook_url":"http://x","secret":"short"}`, `{"webhook_url":"://bad","secret":"0123456789abcdef"}`, `{"webhook_url":"http://127.0.0.1:1","secret":"0123456789abcdef"}`} {
		// err 是本步骤期望检查的错误。
		if err := notifier.send(db.NotificationChannel{Type: agentevent.ChannelType, Config: config}, "x"); err == nil {
			t.Errorf("config %s 应失败", config)
		}
	}
}
