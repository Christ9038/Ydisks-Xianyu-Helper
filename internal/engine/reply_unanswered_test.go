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
