package notify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"xianyu-go/internal/agentevent"
	"xianyu-go/internal/db"
)

const (
	// EventChatUnanswered 表示买家消息未命中任何自动回复；只投递给 Agent 事件渠道。
	EventChatUnanswered = "chat_unanswered"
	// EventPublishBatchFinished 表示批量发布批次进入终态；只投递给 Agent 事件渠道。
	EventPublishBatchFinished = "publish_batch_finished"
)

// agentOnlyEvent 判断事件是否只面向 Agent；人工通知渠道即使订阅全部类别也不接收，避免刷屏。
func agentOnlyEvent(eventType string) bool {
	return eventType == EventChatUnanswered || eventType == EventPublishBatchFinished
}

// NotifyChatUnanswered 上报一条没有任何自动回复的买家消息；只携带标识，不含消息正文。
func (n *Notifier) NotifyChatUnanswered(ctx context.Context, accountID, chatID, itemID, buyerID string) {
	_ = n.notifyEvent(ctx, NotificationEvent{
		AccountID: accountID, Type: EventChatUnanswered, Level: "info", Title: "买家消息未自动回复",
		Body: "有买家消息没有命中任何自动回复。",
		Ref:  map[string]string{"chat_id": chatID, "item_id": itemID, "buyer_id": buyerID},
	}, "chat-unanswered:"+uuid.NewString()) // 非空键强制走 outbox，回复链路不做同步外部请求。
}

// NotifyPublishBatchFinished 上报批次终态；同一账号、批次和状态使用稳定幂等键。
func (n *Notifier) NotifyPublishBatchFinished(ctx context.Context, accountID, batchID, status string) {
	_ = n.notifyEvent(ctx, NotificationEvent{
		AccountID: accountID, Type: EventPublishBatchFinished, Level: "info", Title: "批量发布已结束",
		Body: "批量发布批次已结束。",
		Ref:  map[string]string{"batch_id": batchID, "status": status},
	}, "publish-batch:"+batchID+":"+accountID+":"+status)
}

// NotifyAccountEventRef 发送带业务标识的账号事件；ref 只进入 Agent 事件报文，不改变人工通知正文。
func (n *Notifier) NotifyAccountEventRef(accountID, eventType, level, title, body string, ref map[string]string) {
	// notificationCtx、notificationCancel 限制 outbox 入队预算。
	notificationCtx, notificationCancel := context.WithTimeout(context.Background(), legacyNotifierOperationTimeout)
	defer notificationCancel()
	n.NotifyEvent(notificationCtx, NotificationEvent{AccountID: accountID, Type: eventType, Level: level, Title: title, Body: body, Ref: ref})
}

// agentEventBody 将通知事件编码为 Agent 报文。idempotencyKey 非空时事件标识稳定，便于接收端去重。
// 报文刻意不包含 ev.Body 与 ev.Fields，避免买家消息、卡密等内容离开本机。
func agentEventBody(ev NotificationEvent, idempotencyKey string) string {
	// eventID 是本事件对外标识。
	eventID := uuid.NewString()
	if idempotencyKey != "" {
		// digest 由事件类别与业务幂等键派生。
		digest := sha256.Sum256([]byte(ev.Type + "|" + idempotencyKey))
		eventID = hex.EncodeToString(digest[:16])
	}
	// occurredAt 是事件时间；未设置时取当前时间。
	occurredAt := ev.Time
	if occurredAt.IsZero() {
		occurredAt = time.Now()
	}
	// ref 只保留非空标识。
	ref := map[string]string{}
	// key、value 是当前业务标识。
	for key, value := range ev.Ref {
		if strings.TrimSpace(value) != "" {
			ref[key] = value
		}
	}
	// body 是编码后的报文；结构只含字符串与整数，编码不会失败。
	body, _ := json.Marshal(agentevent.Event{
		Version: agentevent.Version, EventID: eventID, Type: agentevent.TypeFor(ev.Type),
		OccurredAt: occurredAt.UTC().Format(time.RFC3339), AccountID: ev.AccountID, Level: ev.Level, Summary: ev.Title, Ref: ref,
	})
	return string(body)
}

// channelBody 按渠道类型选择投递正文：Agent 渠道用结构化报文，其余用格式化文本。
func channelBody(ch db.NotificationChannel, ev NotificationEvent, full, idempotencyKey string) string {
	if ch.Type == agentevent.ChannelType {
		return agentEventBody(ev, idempotencyKey)
	}
	return full
}

// sendAgentEvent 对报文签名后投递到渠道配置的地址。非事件报文（例如“测试发送”文本）包装成 system.test 事件。
func (n *Notifier) sendAgentEvent(cfg map[string]any, message string) error {
	// webhook、secret 是接收地址与签名密钥；密钥为敏感明文，不得写入日志。
	webhook, secret := strOr(cfg, "webhook_url", ""), strOr(cfg, "secret", "")
	if webhook == "" || len(secret) < agentevent.MinSecretLength {
		return fmt.Errorf("agent 事件渠道缺少 webhook_url 或签名密钥过短")
	}
	// event 用于判断正文是否已经是事件报文。
	var event agentevent.Event
	if json.Unmarshal([]byte(message), &event) != nil || event.Version == 0 {
		message = agentTestBody()
	}
	// timestamp 是本次投递的签名时间；每次重试重新签名。
	timestamp := time.Now().Unix()
	// request、err 是构造中的投递请求。
	request, err := http.NewRequest(http.MethodPost, webhook, strings.NewReader(message))
	if err != nil {
		return notificationRequestError(err)
	}
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	request.Header.Set(agentevent.TimestampHeader, strconv.FormatInt(timestamp, 10))
	request.Header.Set(agentevent.SignatureHeader, agentevent.Sign(secret, timestamp, []byte(message)))
	// response、err 是接收端响应。
	response, err := n.httpc.Do(request)
	if err != nil {
		return notificationRequestError(err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("agent 事件接收端状态码 %d", response.StatusCode)
	}
	return nil
}

// agentTestBody 生成渠道“测试发送”使用的事件报文。
func agentTestBody() string {
	// body 是固定结构的测试事件。
	body, _ := json.Marshal(agentevent.Event{Version: agentevent.Version, EventID: uuid.NewString(), Type: "system.test", OccurredAt: time.Now().UTC().Format(time.RFC3339), Summary: "测试事件"})
	return string(body)
}
