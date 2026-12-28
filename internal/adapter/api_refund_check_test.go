package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cardsapp "xianyu-go/internal/application/cards"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
)

// fakeRefundReplies 记录退款文案的发送请求，并可模拟发送失败。
type fakeRefundReplies struct {
	// sent 收集发送过的回复。
	sent []engine.ReplyMessage
	// err 是每次发送返回的错误。
	err error
	// delay 模拟等待平台确认的发送耗时。
	delay time.Duration
}

// SendReply 记录一次回复并返回预设错误。
func (f *fakeRefundReplies) SendReply(_ context.Context, message engine.ReplyMessage) (engine.ReplySendResult, error) {
	f.sent = append(f.sent, message)
	if f.delay > 0 {
		time.Sleep(f.delay)
	}
	if f.err != nil {
		return engine.ReplySendResult{}, f.err
	}
	return engine.ReplySendResult{TextSent: true}, nil
}

// refundFixture 准备一个带 API 卡售出记录的订单，返回 store、清理函数和卡密组标识。
func refundFixture(t *testing.T, refundJSON string) (*db.Store, func(), int64) {
	t.Helper()
	// s、cleanup 是带默认用户与 cid 账号的测试库。
	s, cleanup := newAdapterTestStore(t)
	// ctx 是夹具写入使用的上下文。
	ctx := context.Background()
	// admin 是账号所有者。
	admin, _ := s.Users.GetByUsername(ctx, "admin")
	// config 是带退款配置的 API 卡配置。
	config := `{"url":"https://example.com/card","method":"GET","timeout_seconds":5` + refundJSON + `}`
	// cardID、err 是新建的 API 卡密组。
	cardID, err := s.Cards.Create(ctx, &db.CardFull{Name: "API 卡", Type: "api", APIConfig: config, Enabled: true, UserID: admin.ID})
	if err != nil {
		t.Fatalf("create card: %v", err)
	}
	if err = s.Orders.Upsert(ctx, "order-r1", db.OrderUpsertOpts{CookieID: "cid", BuyerID: "buyer-1", ItemID: "item-1", ChatID: "chat-1", Amount: "4.40", Quantity: "5"}); err != nil {
		t.Fatalf("upsert order: %v", err)
	}
	// meta 是售出台账的订单上下文。
	meta := db.CardSaleMeta{CookieID: "cid", OrderID: "order-r1", ItemID: "item-1", BuyerID: "buyer-1"}
	// content 是当前写入的已发卡密。
	for _, content := range []string{"KEY-1", "KEY-2"} {
		if _, err = s.Cards.RecordAPISale(ctx, cardID, meta, content, db.SaleStatusSold); err != nil {
			t.Fatalf("record sale: %v", err)
		}
	}
	return s, cleanup, cardID
}

// refundTask 构造一条退款申请事件。
func refundTask() automation.Task {
	return automation.Task{Source: "ws", AccountID: "cid", TriggerType: automation.TriggerRefundRequested, OrderID: "order-r1", ChatID: "chat-1", BuyerID: "buyer-1"}
}

// TestAPIRefundCheckerCallsRefundAPIOnceAndRepliesBuyer 验证退款回调携带订单号与已发卡密、保存结论、回复买家，且重复事件不再回调或重复发送。
func TestAPIRefundCheckerCallsRefundAPIOnceAndRepliesBuyer(t *testing.T) {
	// calls 统计退款接口收到的请求数。
	var calls int32
	// gotBody 保存最后一次请求的正文。
	var gotBody map[string]any
	// server 是返回可退款结论的用户退款接口。
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		atomic.AddInt32(&calls, 1)
		// raw 是请求正文。
		raw, _ := io.ReadAll(request.Body)
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = writer.Write([]byte(`{"refundable":true,"message":"已核实卡密未使用，同意退款"}`))
	}))
	defer server.Close()
	// s、cleanup、cardID 是带售出记录的测试夹具。
	s, cleanup, cardID := refundFixture(t, fmt.Sprintf(`,"refund":{"enabled":true,"url":%q}`, server.URL))
	defer cleanup()
	// replies 记录回复买家的消息。
	replies := &fakeRefundReplies{}
	// checker 是使用本地测试服务器客户端的退款处理器。
	checker := newAPIRefundChecker(s, replies, nil)
	checker.client = server.Client()
	checker.Handle(context.Background(), refundTask())
	checker.Handle(context.Background(), refundTask())

	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("同一退款只应回调一次，实际 %d 次", calls)
	}
	if gotBody["order_id"] != "order-r1" || gotBody["event"] != automation.TriggerRefundRequested || fmt.Sprint(gotBody["delivered_content"]) != "[KEY-1 KEY-2]" || gotBody["card_id"] != fmt.Sprint(cardID) {
		t.Fatalf("默认正文应携带订单号与已发卡密: %+v", gotBody)
	}
	if len(replies.sent) != 1 || replies.sent[0].Text != "已核实卡密未使用，同意退款" || replies.sent[0].ChatID != "chat-1" || replies.sent[0].ToUserID != "buyer-1" || replies.sent[0].AccountID != "cid" {
		t.Fatalf("应回复买家一次: %+v", replies.sent)
	}
	// admin 是读取记录所需的用户。
	admin, _ := s.Users.GetByUsername(context.Background(), "admin")
	// checks 是保存的回调记录。
	checks, err := s.RefundChecks.ListByOrders(context.Background(), admin.ID, []string{"order-r1"})
	if err != nil || len(checks) != 1 || checks[0].Status != db.RefundCheckRefundable || checks[0].MessageStatus != db.RefundMessageSent || checks[0].HTTPStatus != 200 {
		t.Fatalf("回调结论保存错误: %+v err=%v", checks, err)
	}
}

// TestAPIRefundCheckerFailureIsUnknownAndRetriedOnNextEvent 验证非 2xx 记为无法判断、不回复买家，下一次退款事件重新回调；发送失败记为 failed 且不重发。
func TestAPIRefundCheckerFailureIsUnknownAndRetriedOnNextEvent(t *testing.T) {
	// calls 统计请求数，第一次返回 502，第二次返回不可退款。
	var calls int32
	// server 是先失败后成功的用户退款接口。
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			writer.WriteHeader(http.StatusBadGateway)
			return
		}
		if request.URL.Query().Get("order") != "order-r1" || request.Header.Get("X-Key") != "secret" {
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = writer.Write([]byte(`{"data":{"refundable":false},"message":"卡密已使用，无法退款"}`))
	}))
	defer server.Close()
	// s、cleanup 是夹具；退款使用 GET 与自定义参数、请求头。
	s, cleanup, _ := refundFixture(t, fmt.Sprintf(`,"refund":{"enabled":true,"url":%q,"method":"GET","params":{"order":"{order_id}"},"headers":{"X-Key":"secret"}}`, server.URL))
	defer cleanup()
	// replies 模拟发送失败。
	replies := &fakeRefundReplies{err: errors.New("offline")}
	// checker 是被测处理器。
	checker := newAPIRefundChecker(s, replies, nil)
	checker.client = server.Client()
	// admin 是读取记录所需的用户。
	admin, _ := s.Users.GetByUsername(context.Background(), "admin")

	checker.Handle(context.Background(), refundTask())
	// first 是第一次失败后的记录。
	first, _ := s.RefundChecks.ListByOrders(context.Background(), admin.ID, []string{"order-r1"})
	if len(first) != 1 || first[0].Status != db.RefundCheckFailed || first[0].ErrorReason != refundReasonHTTPStatus || first[0].HTTPStatus != http.StatusBadGateway || len(replies.sent) != 0 {
		t.Fatalf("非 2xx 应记为无法判断且不回复: %+v sent=%d", first, len(replies.sent))
	}
	checker.Handle(context.Background(), refundTask())
	// second 是重试后的记录。
	second, _ := s.RefundChecks.ListByOrders(context.Background(), admin.ID, []string{"order-r1"})
	if len(second) != 1 || second[0].Status != db.RefundCheckNotRefundable || second[0].Message != "卡密已使用，无法退款" || second[0].MessageStatus != db.RefundMessageFailed || second[0].Attempts != 2 {
		t.Fatalf("失败后新事件应重新回调: %+v", second)
	}
	checker.Handle(context.Background(), refundTask())
	if atomic.LoadInt32(&calls) != 2 || len(replies.sent) != 1 {
		t.Fatalf("明确结论后不得再回调或重发: calls=%d sent=%d", calls, len(replies.sent))
	}
}

// TestAPIRefundCheckerSkipsUnconfiguredOrForeignOrders 验证未配置退款、退款关闭、订单属于其他账号或订单不存在时都不回调。
func TestAPIRefundCheckerSkipsUnconfiguredOrForeignOrders(t *testing.T) {
	// calls 统计请求数，应始终为 0。
	var calls int32
	// server 是不应被访问的退款接口。
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = writer.Write([]byte(`true`))
	}))
	defer server.Close()
	// cases 是三种不应回调的配置。
	cases := map[string]string{
		"未配置":  "",
		"已关闭":  fmt.Sprintf(`,"refund":{"enabled":false,"url":%q}`, server.URL),
		"其他账号": fmt.Sprintf(`,"refund":{"enabled":true,"url":%q}`, server.URL),
	}
	// name、refund 分别是用例名与退款配置片段。
	for name, refund := range cases {
		t.Run(name, func(t *testing.T) {
			// s、cleanup 是当前用例夹具。
			s, cleanup, _ := refundFixture(t, refund)
			defer cleanup()
			// checker 是被测处理器。
			checker := newAPIRefundChecker(s, &fakeRefundReplies{}, nil)
			checker.client = server.Client()
			// task 是退款事件；“其他账号”用例改为其他账号接收。
			task := refundTask()
			if name == "其他账号" {
				task.AccountID = "other"
			}
			checker.Handle(context.Background(), task)
			// missing 是不存在的订单事件。
			missing := refundTask()
			missing.OrderID = "order-missing"
			checker.Handle(context.Background(), missing)
		})
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("不满足条件时不得回调，实际 %d 次", calls)
	}
	// nilChecker 验证空处理器不会 panic。
	var nilChecker *apiRefundChecker
	nilChecker.Handle(context.Background(), refundTask())
}

// TestAPIRefundCheckerTimeoutAndNetworkReasons 验证超时与网络失败分别归类，且都不视为可退款。
func TestAPIRefundCheckerTimeoutAndNetworkReasons(t *testing.T) {
	// release 在测试结束时放行阻塞的处理器。
	release := make(chan struct{})
	// slow 是超过 1 秒才响应的退款接口。
	slow := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		select {
		case <-release:
		case <-time.After(3 * time.Second):
		}
		_, _ = writer.Write([]byte(`true`))
	}))
	defer slow.Close()
	defer close(release)
	// checker 是只用于调用 call 的处理器。
	checker := &apiRefundChecker{client: slow.Client()}
	// result 是超时结论。
	result := checker.call(context.Background(), refundConfig(slow.URL, 1), map[string]string{"{order_id}": "o"})
	if result.status != db.RefundCheckFailed || result.reason != refundReasonTimeout {
		t.Fatalf("超时应记为 timeout: %+v", result)
	}
	// closed 是已关闭端口，连接必定失败。
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	// closedURL 是关闭前记下的地址。
	closedURL := closed.URL
	closed.Close()
	result = checker.call(context.Background(), refundConfig(closedURL, 2), map[string]string{"{order_id}": "o"})
	if result.status != db.RefundCheckFailed || result.reason != refundReasonNetwork {
		t.Fatalf("连接失败应记为 network: %+v", result)
	}
	// invalid 是返回非约定格式的接口。
	invalid := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"ok":1}`))
	}))
	defer invalid.Close()
	checker.client = invalid.Client()
	result = checker.call(context.Background(), refundConfig(invalid.URL, 2), map[string]string{"{order_id}": "o"})
	if result.status != db.RefundCheckFailed || result.reason != refundReasonInvalidResponse || result.httpStatus != 200 {
		t.Fatalf("格式不符应记为 invalid_response: %+v", result)
	}
	result = checker.call(context.Background(), refundConfig("://bad", 2), map[string]string{})
	if result.reason != refundReasonConfigInvalid {
		t.Fatalf("无效地址应记为 config_invalid: %+v", result)
	}
}

// TestParseRefundResponseFormats 覆盖退款响应的全部合法与非法形态及文案截断。
func TestParseRefundResponseFormats(t *testing.T) {
	// cases 列出响应、期望结论、文案和格式合法性。
	cases := []struct {
		// raw 是响应正文。
		raw string
		// refundable 是期望结论。
		refundable bool
		// message 是期望文案。
		message string
		// ok 表示格式是否合法。
		ok bool
	}{
		{`true`, true, "", true},
		{` false `, false, "", true},
		{`{"refundable":true}`, true, "", true},
		{`{"refundable":false,"message":"  已使用  "}`, false, "已使用", true},
		{`{"data":{"refundable":true,"message":"内层"},"message":"外层"}`, true, "内层", true},
		{`{"data":{"refundable":true},"message":"外层"}`, true, "外层", true},
		{`{"refundable":"true"}`, false, "", false},
		{`{"data":"x"}`, false, "", false},
		{`1`, false, "", false},
		{`not json`, false, "", false},
	}
	// tc 是当前用例。
	for _, tc := range cases {
		// refundable、message、ok 是解析结果。
		refundable, message, ok := parseRefundResponse([]byte(tc.raw))
		if refundable != tc.refundable || message != tc.message || ok != tc.ok {
			t.Fatalf("%s 解析错误: %v %q %v", tc.raw, refundable, message, ok)
		}
	}
	// long 是超长文案，应按字符截断。
	long := strings.Repeat("退", apiRefundMessageLimit+10)
	if // message 是超长文案的截断结果。
	_, message, _ := parseRefundResponse([]byte(`{"refundable":true,"message":"` + long + `"}`)); len([]rune(message)) != apiRefundMessageLimit {
		t.Fatalf("超长文案应截断到 %d 字符，实际 %d", apiRefundMessageLimit, len([]rune(message)))
	}
}

// refundConfig 构造指定地址与超时的 POST 退款配置。
func refundConfig(rawURL string, timeout int) cardsappRefund {
	return cardsappRefund{Enabled: true, URL: rawURL, Method: http.MethodPost, Timeout: timeout, ContentType: "application/json",
		Headers: map[string]any{}, Params: map[string]any{}, Body: map[string]any{}}
}

// cardsappRefund 是测试中引用退款配置类型的别名，避免在多个用例里重复包名。
type cardsappRefund = cardsapp.APIRefundConfig

// TestHandleSystemEventRoutesRefundToChecker 验证退款申请事件只交给退款处理器，不进入自动化中心。
func TestHandleSystemEventRoutesRefundToChecker(t *testing.T) {
	// calls 统计退款接口请求数。
	var calls int32
	// server 是返回不可退款的退款接口。
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		atomic.AddInt32(&calls, 1)
		_, _ = writer.Write([]byte(`false`))
	}))
	defer server.Close()
	// s、cleanup 是带退款配置的夹具。
	s, cleanup, _ := refundFixture(t, fmt.Sprintf(`,"refund":{"enabled":true,"url":%q}`, server.URL))
	defer cleanup()
	// adapter 是只装配退款处理器、未装配自动化中心的适配器。
	adapter := New(s, nil, nil)
	adapter.SetChatService(chat.New(s))
	adapter.refundChecker = newAPIRefundChecker(s, &fakeRefundReplies{}, nil)
	adapter.refundChecker.client = server.Client()
	// task 是带平台消息 ID 与交易卡片类型的退款事件。
	task := refundTask()
	task.Raw = map[string]any{"1": map[string]any{"3": "pnm-refund-1", "10": map[string]any{"reminderContent": "[我发起了退款申请]", "extJson": `{"contentType":"26"}`}}}
	if // err 是退款事件处理错误。
	err := adapter.HandleSystemEvent(context.Background(), task); err != nil {
		t.Fatalf("退款事件处理不应返回错误: %v", err)
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("退款事件应回调一次，实际 %d", calls)
	}
	// stored、err 是按平台消息 ID 读取的聊天记录。
	stored, err := s.Chats.GetMessageByKey(context.Background(), "cid", "pnm-refund-1")
	if err != nil || stored == nil || stored.MessageType != "system" || stored.Content != "[我发起了退款申请]" {
		t.Fatalf("退款卡片应以系统消息实时写入聊天记录: %+v err=%v", stored, err)
	}
}

// TestAPIRefundCheckerNewRefundCardCallsAgain 验证买家再次发起退款（新的卡片消息 ID）会重新回调并回复，同一卡片重复推送不会。
func TestAPIRefundCheckerNewRefundCardCallsAgain(t *testing.T) {
	// calls 统计退款接口收到的请求数。
	var calls int32
	// server 是第一次返回可退款、之后返回不可退款的用户退款接口。
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = writer.Write([]byte(`{"refundable":true,"message":"同意退款"}`))
			return
		}
		_, _ = writer.Write([]byte(`{"refundable":false,"message":"卡密已使用"}`))
	}))
	defer server.Close()
	// s、cleanup 是带售出记录的测试夹具。
	s, cleanup, _ := refundFixture(t, fmt.Sprintf(`,"refund":{"enabled":true,"url":%q}`, server.URL))
	defer cleanup()
	// replies 记录回复买家的消息。
	replies := &fakeRefundReplies{}
	// checker 是使用本地测试服务器客户端的退款处理器。
	checker := newAPIRefundChecker(s, replies, nil)
	checker.client = server.Client()
	// first、second 是两张不同消息 ID 的退款卡片。
	first, second := refundTask(), refundTask()
	first.Raw = map[string]any{"1": map[string]any{"3": "msg-1"}}
	second.Raw = map[string]any{"1": map[string]any{"3": "msg-2"}}
	// clock 是可推进的当前时间，用于跨过重新回调的最小间隔。
	clock := time.Unix(1_800_000_000, 0)
	checker.now = func() time.Time { return clock }
	checker.Handle(context.Background(), first)
	checker.Handle(context.Background(), first)
	// 间隔内另一条消息 ID 的通知视为同一次申请，不重新回调。
	checker.Handle(context.Background(), second)
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("间隔内的不同消息 ID 不应重新回调，实际 %d 次", calls)
	}
	clock = clock.Add(time.Duration(db.RefundCheckRenewGapSeconds+1) * time.Second)
	// third 是买家重新申请产生的新卡片；已合并的 second 重推不算新的申请。
	third := refundTask()
	third.Raw = map[string]any{"1": map[string]any{"3": "msg-3"}}
	checker.Handle(context.Background(), third)

	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("两次退款申请应各回调一次，实际 %d 次", calls)
	}
	if len(replies.sent) != 2 || replies.sent[1].Text != "卡密已使用" {
		t.Fatalf("第二次退款申请应按新结论回复买家: %+v", replies.sent)
	}
	// admin 是读取记录所需的用户。
	admin, _ := s.Users.GetByUsername(context.Background(), "admin")
	// checks 是保存的回调记录。
	checks, err := s.RefundChecks.ListByOrders(context.Background(), admin.ID, []string{"order-r1"})
	if err != nil || len(checks) != 1 || checks[0].Status != db.RefundCheckNotRefundable || checks[0].EventKey != "msg-3" || checks[0].Attempts != 1 {
		t.Fatalf("记录应反映最新一次退款申请: %+v err=%v", checks, err)
	}
}

// TestAPIRefundCheckerReapplyAfterNotRefundable 验证被判定不可退的买家很快重新申请会按新结论处理，旧卡片重推不会再回调或覆盖结论。
func TestAPIRefundCheckerReapplyAfterNotRefundable(t *testing.T) {
	// calls 统计退款接口收到的请求数。
	var calls int32
	// server 依次返回不可退款、接口故障、可以退款。
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch atomic.AddInt32(&calls, 1) {
		case 1:
			_, _ = writer.Write([]byte(`{"refundable":false,"message":"请先解绑"}`))
		case 2:
			writer.WriteHeader(http.StatusInternalServerError)
		default:
			_, _ = writer.Write([]byte(`{"refundable":true,"message":"已解绑，可以退款"}`))
		}
	}))
	defer server.Close()
	// s、cleanup 是带售出记录的测试夹具。
	s, cleanup, _ := refundFixture(t, fmt.Sprintf(`,"refund":{"enabled":true,"url":%q}`, server.URL))
	defer cleanup()
	// replies 记录回复买家的消息。
	replies := &fakeRefundReplies{}
	// checker 是使用本地测试服务器客户端的退款处理器。
	checker := newAPIRefundChecker(s, replies, nil)
	checker.client = server.Client()
	// clock 是可推进的当前时间。
	clock := time.Unix(1_800_000_000, 0)
	checker.now = func() time.Time { return clock }
	// handle 投递一张退款卡片并断言累计回调次数。
	handle := func(step, messageID string, want int32) {
		t.Helper()
		// task 是带指定消息 ID 的退款卡片。
		task := refundTask()
		task.Raw = map[string]any{"1": map[string]any{"3": messageID}}
		checker.Handle(context.Background(), task)
		if // got 是累计回调次数。
		got := atomic.LoadInt32(&calls); got != want {
			t.Fatalf("%s：回调次数=%d want %d", step, got, want)
		}
	}
	handle("首次申请", "msg-1", 1)
	clock = clock.Add(5 * time.Second)
	handle("几乎同时到达的重复卡片", "msg-1b", 1)
	clock = clock.Add(31 * time.Second)
	handle("窗口过后重推已合并的卡片", "msg-1b", 1)
	handle("重新申请但接口故障", "msg-2", 2)
	handle("故障后同一卡片重试", "msg-2", 3)
	clock = clock.Add(time.Minute)
	handle("重推第一张卡片", "msg-1", 3)
	handle("重推已合并的卡片", "msg-1b", 3)
	handle("重推最新卡片", "msg-2", 3)
	if len(replies.sent) != 2 || replies.sent[1].Text != "已解绑，可以退款" {
		t.Fatalf("重新申请应按新结论回复买家一次: %+v", replies.sent)
	}
	// admin 是读取记录所需的用户。
	admin, _ := s.Users.GetByUsername(context.Background(), "admin")
	// checks 是保存的回调记录。
	checks, err := s.RefundChecks.ListByOrders(context.Background(), admin.ID, []string{"order-r1"})
	if err != nil || len(checks) != 1 || checks[0].Status != db.RefundCheckRefundable || checks[0].EventKey != "msg-2" {
		t.Fatalf("记录应保持最新申请的结论: %+v err=%v", checks, err)
	}
}

// TestRefundEventKeyAndHTTPClient 验证消息 ID 的提取与截断，以及退款客户端的响应头上限不小于最大超时。
func TestRefundEventKeyAndHTTPClient(t *testing.T) {
	if // got 是提取出的消息 ID。
	got := refundEventKey(map[string]any{"1": map[string]any{"3": " 3612345.PNM "}}); got != "3612345.PNM" {
		t.Fatalf("应提取并去空白: %q", got)
	}
	if // got 是提取出的消息 ID。
	got := refundEventKey(map[string]any{"1": map[string]any{"3": float64(42)}}); got != "42" {
		t.Fatalf("数字 ID 应转为文本: %q", got)
	}
	if // got 是提取出的消息 ID。
	got := refundEventKey(map[string]any{"1": map[string]any{"3": strings.Repeat("a", 300)}}); len(got) != refundEventKeyMaxLen {
		t.Fatalf("超长 ID 应截断: %d", len(got))
	}
	if // got 是新版卡片帧的消息 ID。
	got := refundEventKey(map[string]any{"1": "card-msg-9", "4": map[string]any{}}); got != "card-msg-9" {
		t.Fatalf("新版卡片帧应以字段 1 作为消息 ID: %q", got)
	}
	if refundEventKey(nil) != "" || refundEventKey(map[string]any{"1": "x"}) != "" {
		t.Fatal("缺少消息主体时应返回空")
	}
	// base 是出站策略包装层内部的 *http.Transport；通过反射只读其响应头上限，不改动 netguard 的封装。
	base := reflect.ValueOf(newAPIRefundHTTPClient().Transport).FieldByName("base").Elem().Elem()
	if time.Duration(base.FieldByName("ResponseHeaderTimeout").Int()) < apiRefundMaxTimeout {
		t.Fatal("退款客户端的响应头上限应不小于最大超时，避免 10 秒以上的配置被提前截断")
	}
	if !isRefundTimeoutError(context.DeadlineExceeded) || isRefundTimeoutError(io.EOF) {
		t.Fatal("超时错误识别不正确")
	}
}

// TestOrderRefundAPIStatusCountsCardGroups 验证订单退款状态按卡密组计数：一组配置、一组未配置时界面能识别为部分覆盖。
func TestOrderRefundAPIStatusCountsCardGroups(t *testing.T) {
	// s、cleanup 是带一组已配置退款 API 的售出记录夹具。
	s, cleanup, _ := refundFixture(t, `,"refund":{"enabled":true,"url":"https://example.com/refund"}`)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// admin 是卡密组所有者。
	admin, _ := s.Users.GetByUsername(ctx, "admin")
	// plainID、err 是未配置退款 API 的第二组 API 卡。
	plainID, err := s.Cards.Create(ctx, &db.CardFull{Name: "API 卡 2", Type: "api", APIConfig: `{"url":"https://example.com/card2","method":"GET","timeout_seconds":5}`, Enabled: true, UserID: admin.ID})
	if err != nil {
		t.Fatalf("create card: %v", err)
	}
	if _, err = s.Cards.RecordAPISale(ctx, plainID, db.CardSaleMeta{CookieID: "cid", OrderID: "order-r1", ItemID: "item-1", BuyerID: "buyer-1"}, "KEY-3", db.SaleStatusSold); err != nil {
		t.Fatalf("record sale: %v", err)
	}
	// status、statusErr 是订单的退款 API 覆盖情况。
	status, statusErr := NewOrderRepository(s).OrderRefundAPIStatus(ctx, admin.ID, "cid", "order-r1")
	if statusErr != nil || !status.APIDelivered || !status.RefundConfigured || status.APIGroups != 2 || status.RefundConfiguredGroups != 1 {
		t.Fatalf("应识别两组 API 卡中只有一组配置退款: %+v err=%v", status, statusErr)
	}
}

// TestAPIRefundCheckerDedupesMessagesAndKeepsStatusAfterSlowSend 验证两组卡密返回相同文案只回复一次，且发送耗时超过 5 秒也能记下发送结果。
func TestAPIRefundCheckerDedupesMessagesAndKeepsStatusAfterSlowSend(t *testing.T) {
	if testing.Short() {
		t.Skip("包含 5 秒以上的慢发送模拟")
	}
	// server 是两组卡密共用、返回相同文案的退款接口。
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write([]byte(`{"refundable":true,"message":"同意退款"}`))
	}))
	defer server.Close()
	// refundJSON 是两组卡密共用的退款配置。
	refundJSON := fmt.Sprintf(`,"refund":{"enabled":true,"url":%q}`, server.URL)
	// s、cleanup 是带第一组售出记录的夹具。
	s, cleanup, _ := refundFixture(t, refundJSON)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// admin 是卡密组所有者。
	admin, _ := s.Users.GetByUsername(ctx, "admin")
	// secondID、err 是同样配置了退款 API 的第二组卡。
	secondID, err := s.Cards.Create(ctx, &db.CardFull{Name: "API 卡 2", Type: "api", APIConfig: `{"url":"https://example.com/card2","method":"GET","timeout_seconds":5` + refundJSON + `}`, Enabled: true, UserID: admin.ID})
	if err != nil {
		t.Fatalf("create card: %v", err)
	}
	if _, err = s.Cards.RecordAPISale(ctx, secondID, db.CardSaleMeta{CookieID: "cid", OrderID: "order-r1", ItemID: "item-1", BuyerID: "buyer-1"}, "KEY-3", db.SaleStatusSold); err != nil {
		t.Fatalf("record sale: %v", err)
	}
	// replies 是发送耗时 5.2 秒的回复替身。
	replies := &fakeRefundReplies{delay: 5200 * time.Millisecond}
	// checker 是使用本地测试服务器客户端的退款处理器。
	checker := newAPIRefundChecker(s, replies, nil)
	checker.client = server.Client()
	checker.Handle(ctx, refundTask())
	if len(replies.sent) != 1 {
		t.Fatalf("相同文案只应回复买家一次: %+v", replies.sent)
	}
	// checks 是两组卡密的回调记录。
	checks, err := s.RefundChecks.ListByOrders(ctx, admin.ID, []string{"order-r1"})
	if err != nil || len(checks) != 2 {
		t.Fatalf("list: %+v err=%v", checks, err)
	}
	// check 是当前核对的回调记录。
	for _, check := range checks {
		if check.MessageStatus != db.RefundMessageSent {
			t.Fatalf("慢发送后仍应记下已回复: %+v", check)
		}
	}
}
