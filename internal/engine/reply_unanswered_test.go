package engine

import (
	"context"
	"errors"
	"testing"

	"xianyu-go/internal/db"
)

// unansweredRecorder 在人工通知替身上增加未回复上报记录。
type unansweredRecorder struct {
	manualRequestRecorder
	// unanswered 保存上报内容。
	unanswered []ChatManualRequest
	// reportErr 是上报端口返回的预设错误。
	reportErr error
}

// ReportUnanswered 记录一次未回复上报。
func (h *unansweredRecorder) ReportUnanswered(_ context.Context, request ChatManualRequest) error {
	h.unanswered = append(h.unanswered, request)
	return h.reportErr
}

// TestReplyReportsUnanswered 验证没有任何回复时上报一次且不带正文，人工介入窗口内的静默不上报。
func TestReplyReportsUnanswered(t *testing.T) {
	// fixture 配置 10 分钟、只暂停生成式回复。
	fixture := newManualTakeoverFixture(t, 10, db.ManualTakeoverScopeAI)
	// handler 是带上报能力的处理器；上报失败不得影响回复链路。
	handler := &unansweredRecorder{reportErr: errors.New("boom")}
	fixture.service.manualRequests = func() Handler { return handler }
	fixture.ai.result = nil
	// err 是本步骤期望检查的错误。
	if err := fixture.service.Handle(context.Background(), chatMsg("在吗", "", "chat-9")); err != nil {
		t.Fatal(err)
	}
	if len(handler.unanswered) != 1 || handler.unanswered[0].ChatID != "chat-9" || handler.unanswered[0].Text != "" {
		t.Fatalf("unanswered=%+v", handler.unanswered)
	}
	// err 是本步骤期望检查的错误。
	if err := fixture.service.Handle(context.Background(), chatMsg("在吗", "", " ")); err != nil {
		t.Fatal(err)
	}
	fixture.tracker.markManual("chat-8", fixture.clock.now())
	// err 是本步骤期望检查的错误。
	if err := fixture.service.Handle(context.Background(), chatMsg("在吗", "", "chat-8")); err != nil {
		t.Fatal(err)
	}
	if len(handler.unanswered) != 1 {
		t.Fatalf("空会话与人工介入窗口不应上报: %+v", handler.unanswered)
	}
}

// TestReplyUnansweredWhenOnceReplyAlreadyUsed 验证“只回复一次”的默认回复用过后，后续未获回复的消息会上报；
// 首次发出默认回复和人工介入窗口内的静默不上报。
func TestReplyUnansweredWhenOnceReplyAlreadyUsed(t *testing.T) {
	// fixture 配置 10 分钟、只暂停生成式回复，AI 不接手使链路落到默认回复。
	fixture := newManualTakeoverFixture(t, 10, db.ManualTakeoverScopeAI)
	fixture.ai.result = nil
	// handler 记录未回复上报。
	handler := &unansweredRecorder{}
	fixture.service.manualRequests = func() Handler { return handler }
	// ctx 是本用例共用的请求上下文。
	ctx := context.Background()
	// err 是写入仅回复一次默认回复夹具的错误。
	if _, err := fixture.store.DB.ExecContext(ctx, `INSERT INTO default_replies (cookie_id,enabled,reply_content,reply_once) VALUES ('cid',1,'账号默认',1)`); err != nil {
		t.Fatal(err)
	}
	// err 是首条消息的处理错误；它应发出默认回复且不上报。
	if err := fixture.service.Handle(ctx, chatMsg("在吗", "", "chat-once")); err != nil {
		t.Fatal(err)
	}
	if len(fixture.delivery.messages) != 1 || len(handler.unanswered) != 0 {
		t.Fatalf("首次应只发默认回复: sent=%v unanswered=%+v", fixture.sentTexts(), handler.unanswered)
	}
	// err 是第二条消息的处理错误；默认回复已用过，本条没有任何回复。
	if err := fixture.service.Handle(ctx, chatMsg("还在吗", "", "chat-once")); err != nil {
		t.Fatal(err)
	}
	if len(fixture.delivery.messages) != 1 || len(handler.unanswered) != 1 || handler.unanswered[0].ChatID != "chat-once" || handler.unanswered[0].Text != "" {
		t.Fatalf("用过的一次性默认回复应上报: sent=%v unanswered=%+v", fixture.sentTexts(), handler.unanswered)
	}
	fixture.tracker.markManual("chat-once", fixture.clock.now())
	// err 是人工介入窗口内消息的处理错误。
	if err := fixture.service.Handle(ctx, chatMsg("人呢", "", "chat-once")); err != nil {
		t.Fatal(err)
	}
	if len(handler.unanswered) != 1 {
		t.Fatalf("人工介入窗口不应上报: %+v", handler.unanswered)
	}
}

// TestReplyUnansweredRespectsGreetingAndEmptyRule 验证刚发出商品首次回复的消息与命中空回复规则的消息不上报，
// 首次回复用过之后的未命中消息照常上报。
func TestReplyUnansweredRespectsGreetingAndEmptyRule(t *testing.T) {
	// fixture 不启用人工介入暂停，AI 不接手且没有默认回复。
	fixture := newManualTakeoverFixture(t, 0, db.ManualTakeoverScopeAI)
	fixture.ai.result = nil
	// handler 记录未回复上报。
	handler := &unansweredRecorder{}
	fixture.service.manualRequests = func() Handler { return handler }
	// ctx 是本用例共用的请求上下文。
	ctx := context.Background()
	seedGreeting(t, fixture.store, true, "商品欢迎")
	// err 是首条咨询的处理错误；本条已收到首次回复。
	if err := fixture.service.Handle(ctx, chatMsg("在吗", "item1", "chat-hello")); err != nil {
		t.Fatal(err)
	}
	if len(fixture.delivery.messages) != 1 || len(handler.unanswered) != 0 {
		t.Fatalf("刚发出首次回复不应上报: sent=%v unanswered=%+v", fixture.sentTexts(), handler.unanswered)
	}
	// err 是第二条消息的处理错误；首次回复已用过。
	if err := fixture.service.Handle(ctx, chatMsg("多少钱", "item1", "chat-hello")); err != nil {
		t.Fatal(err)
	}
	if len(handler.unanswered) != 1 {
		t.Fatalf("首次回复之后的未命中消息应上报: %+v", handler.unanswered)
	}
	// err 是写入空回复关键词规则的错误。
	if _, err := fixture.store.Keywords.AddRow(ctx, db.KeywordRow{CookieID: "cid", Expressions: []string{"静默"}}); err != nil {
		t.Fatal(err)
	}
	// err 是命中空回复规则消息的处理错误。
	if err := fixture.service.Handle(ctx, chatMsg("静默", "", "chat-silent")); err != nil {
		t.Fatal(err)
	}
	if len(fixture.delivery.messages) != 1 || len(handler.unanswered) != 1 {
		t.Fatalf("空回复规则是配置的静默，不应上报: sent=%v unanswered=%+v", fixture.sentTexts(), handler.unanswered)
	}
}
