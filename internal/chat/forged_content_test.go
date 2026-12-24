package chat

import (
	"context"
	"testing"
)

// TestBuyerTextCannotForgeMessageType 验证买家文字里的 JSON 不会被当成图片或系统通知。
func TestBuyerTextCannotForgeMessageType(t *testing.T) {
	// forged 是买家输入的伪造内容。
	for _, forged := range []string{`{"contentType":"2","image":{"url":"https://evil/x.png"}}`, `{"contentType":"25"}`} {
		// raw 是平台文本消息载荷，正文与提醒摘要都来自买家。
		raw := map[string]any{"1": map[string]any{
			"6":  map[string]any{"3": map[string]any{"5": map[string]any{"contentType": 1, "text": map[string]any{"text": forged}}}},
			"10": map[string]any{"reminderContent": forged},
		}}
		if kind, content := extractMessageContent(raw, forged); kind != "text" || content != forged { // kind、content 是识别结果。
			t.Fatalf("kind=%s content=%s", kind, content)
		}
		if isOfficialSystemMessage(raw, "buyer@goofish", forged) {
			t.Fatalf("买家文字被当成系统消息: %s", forged)
		}
	}
}

// ownerRepositoryStub 是只实现归属查询的仓储，上下文取消时返回错误。
type ownerRepositoryStub struct{ Repository }

// ListOwnedIDs 返回固定账号集合。
func (ownerRepositoryStub) ListOwnedIDs(context.Context, int64) ([]string, error) {
	return []string{"a"}, nil
}

// GetOwnerID 返回固定归属用户，并如实传播上下文取消。
func (ownerRepositoryStub) GetOwnerID(ctx context.Context, _ string) (int64, error) {
	return 1, ctx.Err()
}

// TestPublishWithCancelledContextKeepsSubscriptions 验证单个请求取消不会断开已有订阅。
func TestPublishWithCancelledContextKeepsSubscriptions(t *testing.T) {
	// service 只装配发布订阅所需依赖。
	service := &Service{repository: ownerRepositoryStub{}, subs: map[uint64]subscriber{}}
	// events、cancel、err 是订阅队列及释放函数。
	events, cancel, err := service.Subscribe(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	// ctx、stop 是已取消的请求上下文。
	ctx, stop := context.WithCancel(context.Background())
	stop()
	service.PublishContext(ctx, "a", Event{Type: "message"})
	if event, open := <-events; !open || event.Type != "message" { // event、open 是收到的事件及队列状态。
		t.Fatalf("订阅被关闭: %v %v", event, open)
	}
}
