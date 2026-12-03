package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// webhookSink 是记录收到的 webhook 报文的接收端替身，允许并发读取。
type webhookSink struct {
	// mu 保护 bodies。
	mu sync.Mutex
	// bodies 按到达顺序保存请求体原文。
	bodies []string
}

// count 返回已收到的报文数。
func (s *webhookSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bodies)
}

// all 返回全部报文拼接后的文本，供包含性断言使用。
func (s *webhookSink) all() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.bodies, "\n")
}

// newWebhookSink 启动接收端并在用例结束时关闭；返回接收端与其监听地址（host:port）。
func newWebhookSink(t *testing.T) (*webhookSink, string) {
	t.Helper()
	// sink 是被返回的接收端。
	sink := &webhookSink{}
	// server 是承载接收端的本地 HTTP 服务。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// buffer 读取请求体。
		buffer := make([]byte, 64*1024)
		// size 是读取到的字节数。
		size, _ := r.Body.Read(buffer)
		sink.mu.Lock()
		sink.bodies = append(sink.bodies, string(buffer[:size]))
		sink.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	return sink, strings.TrimPrefix(server.URL, "http://")
}

// aiHandoffEventArgs 是与生产适配器为“AI 判断需要人工”事件构造的标题和正文一致的参数。
const (
	// aiHandoffTitle 是 AI 触发通知的标题。
	aiHandoffTitle = "AI 判断需要人工客服"
	// aiHandoffBody 是 AI 触发通知的正文示例。
	aiHandoffBody = "AI 在与 小明 的对话中判断需要人工客服，请尽快在会话中接手。\n会话: chat-1\n商品: item-9\n买家消息: 我要退款"
)

// TestAIHandoffNotificationReachesWebhookSynchronously 验证未启动 outbox worker 时，AI 触发的人工客服通知同步送达 webhook，
// 正文含类别标签、标题与定位信息；只订阅了其他类别的渠道收不到。
func TestAIHandoffNotificationReachesWebhookSynchronously(t *testing.T) {
	// store、cleanup 是隔离数据库及其关闭函数。
	store, cleanup := newNotifyStoreBare(t)
	defer cleanup()
	// all、allAddr 是订阅全部类别的渠道接收端；other、otherAddr 是只订阅交付结果的渠道接收端；
	// exact、exactAddr 是只订阅人工客服类别的渠道接收端。
	all, allAddr := newWebhookSink(t)
	// other 是只订阅交付结果类别的渠道接收端；otherAddr 是该接收端的监听地址。
	other, otherAddr := newWebhookSink(t)
	// exact 是只订阅人工客服类别的渠道接收端；exactAddr 是该接收端的监听地址。
	exact, exactAddr := newWebhookSink(t)
	addWebhookChannel(t, store, "cid", "全部", "http://"+allAddr+"/hook")
	// otherID、exactID 是需要设置事件订阅的渠道标识。
	otherID := addWebhookChannel(t, store, "cid", "仅交付", "http://"+otherAddr+"/hook")
	// exactID 是只订阅人工客服类别的渠道标识。
	exactID := addWebhookChannel(t, store, "cid", "仅人工", "http://"+exactAddr+"/hook")
	for /* id、types 是渠道及其订阅的事件类别。 */ id, types := range map[int64]string{otherID: `["delivery_result"]`, exactID: `["chat_manual_requested"]`} {
		if _, err := store.DB.ExecContext(context.Background(), `UPDATE notification_channels SET event_types=? WHERE id=?`, types, id); err != nil {
			t.Fatal(err)
		}
	}
	// notifier 是真实通知器，HTTP 客户端重定向到本地接收端。
	notifier := New("cid", store, nil)
	notifier.NotifyAccountEventRef("cid", EventChatManualRequested, "warn", aiHandoffTitle, aiHandoffBody, map[string]string{"chat_id": "chat-1", "item_id": "item-9", "buyer_id": "b1"})
	for /* sink 是应当收到通知的接收端。 */ _, sink := range []*webhookSink{all, exact} {
		// text 是该接收端收到的全部报文。
		text := sink.all()
		for /* want 是报文必须包含的片段。 */ _, want := range []string{"【人工客服】", aiHandoffTitle, "会话: chat-1", "商品: item-9", "买家消息: 我要退款"} {
			if !strings.Contains(text, want) {
				t.Fatalf("通知缺少 %q: %s", want, text)
			}
		}
	}
	if other.count() != 0 {
		t.Fatalf("未订阅人工客服类别的渠道不应收到通知: %s", other.all())
	}
}

// TestAIHandoffNotificationUsesPersistentOutboxInProduction 验证生产路径（outbox worker 已启动）：
// 入队时不做同步网络请求，排空后恰好送达一次，重复排空不重发，队列清空。
func TestAIHandoffNotificationUsesPersistentOutboxInProduction(t *testing.T) {
	// store、cleanup 是隔离数据库及其关闭函数。
	store, cleanup := newNotifyStoreBare(t)
	defer cleanup()
	// sink、addr 是接收端及其地址。
	sink, addr := newWebhookSink(t)
	addWebhookChannel(t, store, "cid", "生产路径", "http://"+addr+"/hook")
	// notifier 是真实通知器；started 置位模拟 worker 已随应用启动但这里手动排空。
	notifier := New("cid", store, nilLogger())
	notifier.started.Store(true)
	notifier.NotifyAccountEventRef("cid", EventChatManualRequested, "warn", aiHandoffTitle, aiHandoffBody, map[string]string{"chat_id": "chat-1"})
	if sink.count() != 0 {
		t.Fatalf("入队阶段不应有同步网络请求: %d", sink.count())
	}
	// queued 是待发送的 outbox 记录数。
	var queued int
	// err 保存查询待发送记录数的错误。
	if err := store.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox WHERE status='pending'`).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("应有一条待发送记录: queued=%d err=%v", queued, err)
	}
	notifier.drainOutbox(context.Background())
	notifier.drainOutbox(context.Background())
	if sink.count() != 1 || !strings.Contains(sink.all(), aiHandoffTitle) {
		t.Fatalf("应恰好送达一次: count=%d body=%s", sink.count(), sink.all())
	}
	// err 保存查询剩余记录数的错误。
	if err := store.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("送达后队列应清空: queued=%d err=%v", queued, err)
	}
}

// TestAIHandoffNotificationRetriesWhenWebhookFails 验证 webhook 暂时失败时通知留在 outbox 等待重试，不丢失也不 panic。
func TestAIHandoffNotificationRetriesWhenWebhookFails(t *testing.T) {
	// store、cleanup 是隔离数据库及其关闭函数。
	store, cleanup := newNotifyStoreBare(t)
	defer cleanup()
	// server 是总是返回 500 的接收端。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	defer server.Close()
	addWebhookChannel(t, store, "cid", "故障渠道", server.URL)
	// notifier 是真实通知器。
	notifier := New("cid", store, nilLogger())
	notifier.started.Store(true)
	notifier.NotifyAccountEventRef("cid", EventChatManualRequested, "warn", aiHandoffTitle, aiHandoffBody, nil)
	notifier.drainOutbox(context.Background())
	// remaining 是失败后仍保留在 outbox 的记录数。
	var remaining int
	// err 保存查询失败后保留记录数的错误。
	if err := store.DB.QueryRow(`SELECT COUNT(*) FROM notification_outbox`).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("发送失败的通知应保留待重试: remaining=%d err=%v", remaining, err)
	}
}
