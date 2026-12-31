package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// shipmentRecorder 是同时实现确认发货端口的业务处理器替身。
type shipmentRecorder struct {
	recordingHandler
	// requests 按顺序记录登记请求。
	requests []AgentShipmentRequest
	// ctxErrs 记录每次登记时上下文是否已被取消。
	ctxErrs []error
	// err 是登记返回的错误。
	err error
}

// ConfirmAgentShipment 记录登记请求并返回预设错误。
func (h *shipmentRecorder) ConfirmAgentShipment(ctx context.Context, request AgentShipmentRequest) error {
	h.requests = append(h.requests, request)
	h.ctxErrs = append(h.ctxErrs, ctx.Err())
	return h.err
}

// newShipmentFixture 创建装配了确认发货端口的 Agent 夹具；bodies 是依次返回的响应正文。
func newShipmentFixture(t *testing.T, bodies ...string) (*agentFixture, *shipmentRecorder) {
	t.Helper()
	// responses 是由正文转换的脚本响应。
	responses := make([]scriptedResponse, 0, len(bodies))
	// body 是一次响应正文。
	for _, body := range bodies {
		responses = append(responses, scriptedResponse{body: body})
	}
	// fixture、recorder 是 Agent 夹具与登记记录器。
	fixture, recorder := newAgentFixture(t, responses...), &shipmentRecorder{}
	fixture.replier.handler = func() Handler { return recorder }
	return fixture, recorder
}

// TestAgentConfirmShipmentRegistration 验证确认标记只在回复完整送达后登记，且每轮最多一次。
func TestAgentConfirmShipmentRegistration(t *testing.T) {
	// manyReplies 是超过单轮条数上限的回复；manyImages 是超过图片上限的回复。
	manyReplies := strings.TrimSuffix(strings.Repeat(`{"text":"x"},`, agentMaxRepliesPerTurn+1), ",")
	// manyImages 是超过单轮图片上限的回复列表。
	manyImages := strings.TrimSuffix(strings.Repeat(`{"text":"x","image_url":"https://e.com/a.png"},`, agentMaxImagesPerTurn+1), ",")
	// fullReplies 是恰好达到单轮条数上限的回复。
	fullReplies := strings.TrimSuffix(strings.Repeat(`{"text":"x"},`, agentMaxRepliesPerTurn), ",")
	// cases 是响应脚本与期望登记的订单号；want 为 nil 表示不登记。
	cases := []struct {
		// name 是子测试名称。
		name string
		// bodies 是依次返回的响应。
		bodies []string
		// want 是期望登记的订单号列表。
		want []string
	}{
		{"缺省不确认", []string{`{"replies":[{"text":"好"}]}`}, nil},
		{"送达后确认", []string{`{"replies":[{"text":"成品"}],"confirm_shipment":true}`}, []string{""}},
		{"携带订单号", []string{`{"replies":[{"text":"成品"}],"confirm_shipment":true,"order_id":" 123 "}`}, []string{"123"}},
		{"轮询末尾单独确认", []string{`{"working":true,"replies":[{"text":"成品"}]}`, `{"confirm_shipment":true}`}, []string{""}},
		{"每轮最多一次", []string{`{"working":true,"replies":[{"text":"成品"}],"confirm_shipment":true}`, `{"replies":[{"text":"再见"}],"confirm_shipment":true}`}, []string{""}},
		{"没有送达内容", []string{`{"confirm_shipment":true}`}, nil},
		{"未接手", []string{`{"handled":false,"confirm_shipment":true}`}, nil},
		{"发满后轮询确认", []string{`{"working":true,"replies":[` + fullReplies + `]}`, `{"working":true}`, `{"confirm_shipment":true}`}, []string{""}},
		{"发满后又有回复", []string{`{"working":true,"replies":[` + fullReplies + `]}`, `{"replies":[{"text":"多余"}],"confirm_shipment":true}`}, nil},
		{"确认字段无效", []string{`{"replies":[{"text":"成品"}],"confirm_shipment":true,"order_id":[]}`}, nil},
		{"条数超限", []string{`{"replies":[` + manyReplies + `],"confirm_shipment":true}`}, nil},
		{"图片超限", []string{`{"replies":[` + manyImages + `],"confirm_shipment":true}`}, nil},
		{"图片地址无效", []string{`{"replies":[{"text":"成品","image_url":"file:///a"}],"confirm_shipment":true}`}, nil},
		{"前一响应内容被丢弃", []string{`{"working":true,"replies":[{"text":"一"},{"image_url":"ftp://a"}]}`, `{"replies":[{"text":"二"}],"confirm_shipment":true}`}, nil},
	}
	// tc 是当前脚本。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f、recorder 是夹具与登记记录器。
			f, recorder := newShipmentFixture(t, tc.bodies...)
			// err 是回复错误。
			if _, err := f.replier.Reply(context.Background(), chatMsg("需求", "item-1", "chat-1")); err != nil {
				t.Fatal(err)
			}
			// got 是实际登记的订单号。
			var got []string
			// request 是一次登记请求，会话身份必须来自本轮消息。
			for _, request := range recorder.requests {
				if request.AccountID != "cid" || request.ChatID != "chat-1" || request.BuyerID != "buyer1" || request.ItemID != "item-1" {
					t.Fatalf("登记身份错误: %+v", request)
				}
				got = append(got, request.OrderID)
			}
			if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", tc.want) {
				t.Fatalf("登记=%q want=%q", got, tc.want)
			}
		})
	}
}

// partialDelivery 是带图片的回复只送达图片、文字未送达且不报错的投递替身。
type partialDelivery struct{}

// SendReply 只确认图片。
func (partialDelivery) SendReply(context.Context, ReplyMessage) (ReplySendResult, error) {
	return ReplySendResult{ImageSent: true}, nil
}

// TestAgentConfirmShipmentDeliveryFailures 验证发送失败、结果不确定或只送达一部分时不登记，登记失败与缺少端口不影响回复。
func TestAgentConfirmShipmentDeliveryFailures(t *testing.T) {
	// body 是两条回复并请求确认的响应。
	const body = `{"replies":[{"text":"一"},{"text":"二","image_url":"https://e.com/a.png"}],"confirm_shipment":true}`
	// uncertain 表示第二条回复的失败方式。
	for _, uncertain := range []bool{false, true} {
		// f、recorder 是夹具与登记记录器。
		f, recorder := newShipmentFixture(t, body)
		f.delivery.failAt, f.delivery.uncertain = 2, uncertain
		if !uncertain {
			f.delivery.err = errors.New("send failed")
		}
		// result、err 是回复结果。
		if result, err := f.replier.Reply(context.Background(), chatMsg("需求", "item", "chat")); err != nil || result == nil || len(recorder.requests) != 0 {
			t.Fatalf("uncertain=%v 不应登记: %v %v", uncertain, recorder.requests, err)
		}
	}
	// partial、partialRecorder 验证部分送达。
	partial, partialRecorder := newShipmentFixture(t, body)
	partial.replier.delivery = partialDelivery{}
	// err 是回复错误。
	if _, err := partial.replier.Reply(context.Background(), chatMsg("需求", "item", "chat")); err != nil || len(partialRecorder.requests) != 0 {
		t.Fatalf("部分送达不应登记: %v %v", partialRecorder.requests, err)
	}
	// rejected、rejectedRecorder 验证登记被拒绝时仍返回已接手。
	rejected, rejectedRecorder := newShipmentFixture(t, body)
	rejectedRecorder.err = errors.New("没有待发货订单")
	// result、err 是回复结果。
	if result, err := rejected.replier.Reply(context.Background(), chatMsg("需求", "item", "chat")); err != nil || result == nil || !result.Skip || len(rejectedRecorder.requests) != 1 {
		t.Fatalf("登记失败不应影响回复: %+v %v", result, err)
	}
	// provider 依次为未注入处理器、空处理器和不支持端口的处理器。
	for _, provider := range []func() Handler{nil, func() Handler { return nil }, func() Handler { return &recordingHandler{} }} {
		// plain 是没有确认端口的夹具。
		plain, _ := newShipmentFixture(t, body)
		plain.replier.handler = provider
		// result、err 是回复结果。
		if result, err := plain.replier.Reply(context.Background(), chatMsg("需求", "item", "chat")); err != nil || result == nil || plain.delivery.count() != 2 {
			t.Fatalf("缺少端口时应照常回复: %+v %v", result, err)
		}
	}
}

// supersedingDelivery 在发送回复时模拟买家又发来新消息，使本轮在送达后立即被顶替。
type supersedingDelivery struct {
	// coordinator 是本轮所属协调器。
	coordinator *replyTurnCoordinator
}

// SendReply 先让新消息顶替本轮，再返回送达成功。
func (d supersedingDelivery) SendReply(_ context.Context, message ReplyMessage) (ReplySendResult, error) {
	d.coordinator.enqueue(chatMsg("谢谢", "item", message.ChatID))
	return ReplySendResult{TextSent: true}, nil
}

// TestAgentConfirmShipmentSurvivesSupersede 验证内容已送达后买家新消息顶替本轮时，确认发货仍在未取消的上下文中登记；
// 还有回复没有发出时则不登记。
func TestAgentConfirmShipmentSurvivesSupersede(t *testing.T) {
	// body、want 是响应与期望登记次数。
	for body, want := range map[string]int{
		`{"replies":[{"text":"成品"}],"confirm_shipment":true}`:             1,
		`{"replies":[{"text":"上"},{"text":"下"}],"confirm_shipment":true}`: 0,
	} {
		// f、recorder 是夹具与登记记录器。
		f, recorder := newShipmentFixture(t, body)
		// coordinator 是本轮协调器。
		coordinator := &replyTurnCoordinator{}
		f.replier.delivery = supersedingDelivery{coordinator: coordinator}
		coordinator.enqueue(chatMsg("需求", "item", "chat-s"))
		// turn、parts 是开启的轮次与合并消息。
		turn, parts := mustBegin(t, coordinator, context.Background(), "chat-s")
		// err 是回复错误。
		if _, err := f.replier.Reply(context.Background(), mergeChatMessages(parts, turn)); err != nil {
			t.Fatal(err)
		}
		if len(recorder.requests) != want || (want == 1 && recorder.ctxErrs[0] != nil) {
			t.Fatalf("登记次数=%d want=%d ctx=%v", len(recorder.requests), want, recorder.ctxErrs)
		}
	}
}

// TestAgentConfirmShipmentCarriedToNextTurn 验证内容送达后、确认前被买家新消息中断时，下一轮可以补确认；
// 买家或商品不同、内容不完整、记录过期或上一轮正常结束时不能沿用。
func TestAgentConfirmShipmentCarriedToNextTurn(t *testing.T) {
	// cases 是中断轮次的响应、下一轮的商品和期望登记次数。
	cases := []struct {
		// name 是子测试名称；first 是中断轮次的响应；item 是下一轮的商品。
		name, first, item string
		// want 是期望登记次数。
		want int
	}{
		{"补确认", `{"working":true,"replies":[{"text":"成品"}]}`, "item", 1},
		{"商品不同", `{"working":true,"replies":[{"text":"成品"}]}`, "other", 0},
		{"内容没有发完", `{"working":true,"replies":[{"text":"上"},{"text":"下"}]}`, "item", 0},
	}
	// tc 是当前场景。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f、recorder 是夹具与登记记录器；第二个响应属于下一轮。
			f, recorder := newShipmentFixture(t, tc.first, `{"confirm_shipment":true}`)
			f.replier.pollSleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
			// coordinator 是本轮协调器，发送期间会登记买家新消息。
			coordinator := &replyTurnCoordinator{}
			f.replier.delivery = supersedingDelivery{coordinator: coordinator}
			coordinator.enqueue(chatMsg("需求", "item", "chat-c"))
			// turn、parts 是被中断的轮次与消息。
			turn, parts := mustBegin(t, coordinator, context.Background(), "chat-c")
			// firstErr 是中断轮次的错误。
			if _, firstErr := f.replier.Reply(context.Background(), mergeChatMessages(parts, turn)); firstErr != nil || len(recorder.requests) != 0 {
				t.Fatalf("中断轮次不应登记: %v %v", recorder.requests, firstErr)
			}
			// nextErr 是下一轮的错误。
			if _, nextErr := f.replier.Reply(context.Background(), chatMsg("收到", tc.item, "chat-c")); nextErr != nil {
				t.Fatal(nextErr)
			}
			if len(recorder.requests) != tc.want {
				t.Fatalf("登记次数=%d want=%d", len(recorder.requests), tc.want)
			}
		})
	}
	// finished、finishedRecorder 验证正常结束的轮次不留给下一轮。
	finished, finishedRecorder := newShipmentFixture(t, `{"replies":[{"text":"请描述需求"}]}`, `{"confirm_shipment":true}`)
	// text 是依次到达的买家消息。
	for _, text := range []string{"在吗", "好的"} {
		// err 是回复错误。
		if _, err := finished.replier.Reply(context.Background(), chatMsg(text, "item", "chat")); err != nil {
			t.Fatal(err)
		}
	}
	if len(finishedRecorder.requests) != 0 {
		t.Fatalf("正常结束的轮次不应沿用: %v", finishedRecorder.requests)
	}
	// declined、declinedRecorder 验证中间一轮没有接手时归还记录。
	declined, declinedRecorder := newShipmentFixture(t, `{"handled":false}`, `{"confirm_shipment":true}`)
	declined.replier.delivered.remember(chatMsg("需求", "item", "chat"), time.Now())
	for range 2 {
		// err 是回复错误。
		if _, err := declined.replier.Reply(context.Background(), chatMsg("收到", "item", "chat")); err != nil {
			t.Fatal(err)
		}
	}
	if len(declinedRecorder.requests) != 1 {
		t.Fatalf("未接手时应归还记录: %v", declinedRecorder.requests)
	}
}

// TestAgentDeliveredTurnsBounds 验证中断记录一次性取出、按时过期并限制数量。
func TestAgentDeliveredTurnsBounds(t *testing.T) {
	// turns 是被测记录；now 是固定起始时刻。
	turns, now := &agentDeliveredTurns{}, time.Now()
	// message 是登记所用的消息。
	message := chatMsg("x", "item", "chat")
	turns.remember(message, now)
	if turns.take(message, now.Add(agentDeliveredRetention+time.Second)) {
		t.Fatal("过期记录不得使用")
	}
	turns.remember(message, now)
	if !turns.take(message, now) || turns.take(message, now) {
		t.Fatal("记录只能使用一次")
	}
	// index 是会话序号，越大登记越晚。
	for index := 0; index <= maxAgentDeliveredChats; index++ {
		turns.remember(chatMsg("x", "item", fmt.Sprint("c", index)), now.Add(time.Duration(index)))
	}
	if len(turns.chats) != maxAgentDeliveredChats || turns.take(chatMsg("x", "item", "c0"), now) {
		t.Fatalf("应淘汰最早的记录: %d", len(turns.chats))
	}
	turns.remember(message, now.Add(2*agentDeliveredRetention))
	if len(turns.chats) != 1 {
		t.Fatalf("登记时应清理过期记录: %d", len(turns.chats))
	}
}

// TestItemGreetingSkippedForPaidOrder 验证买家有已付款待发货订单时跳过首次回复且不占用一次性记录；其他阶段或查询失败时照常发送。
func TestItemGreetingSkippedForPaidOrder(t *testing.T) {
	// cases 是订单状态与是否应发送首次回复；空状态表示没有订单。
	cases := []struct {
		// name 是子测试名称；status 是订单状态；statement 是额外夹具语句。
		name, status, statement string
		// greeted 表示是否应发送首次回复。
		greeted bool
	}{
		{"没有订单", "", "", true},
		{"已付款待发货", "pending_ship", "", false},
		{"未付款", "processing", "", true},
		{"已完成", "completed", "", true},
		{"其他买家的订单", "pending_ship", `UPDATE orders SET buyer_id='someone-else'`, true},
		{"查询失败", "pending_ship", `ALTER TABLE orders RENAME TO orders_broken`, true},
	}
	// tc 是当前订单阶段。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// store、cleanup 是隔离数据库及释放函数。
			store, cleanup := newReplyStore(t)
			defer cleanup()
			// ctx 是本用例上下文。
			ctx := context.Background()
			seedGreeting(t, store, true, "欢迎")
			if tc.status != "" {
				// upsertErr 是订单写入错误。
				if upsertErr := store.Orders.Upsert(ctx, "o1", db.OrderUpsertOpts{CookieID: "cid", ItemID: "item1", BuyerID: "buyer1", ChatID: "chat1", OrderStatus: tc.status}); upsertErr != nil {
					t.Fatal(upsertErr)
				}
			}
			if tc.statement != "" {
				// execErr 是夹具语句错误。
				if _, execErr := store.DB.ExecContext(ctx, tc.statement); execErr != nil {
					t.Fatal(execErr)
				}
			}
			// delivery 记录发送内容；service 是被测回复服务。
			delivery := &recordingReplyDelivery{result: ReplySendResult{TextSent: true}}
			// service 是被测回复服务。
			service := NewReplyService("cid", store, delivery, nil, nil, nil)
			// got 是是否发送了首次回复。
			if got := service.handleItemGreeting(ctx, chatMsg("在吗", "item1", "chat1")); got != tc.greeted || (len(delivery.messages) == 1) != tc.greeted {
				t.Fatalf("greeted=%v want=%v messages=%v", got, tc.greeted, sentTexts(delivery))
			}
			if tc.status == "pending_ship" && !tc.greeted {
				// 发货后再次咨询：一次性记录没有被占用，首次回复仍可发送。
				if _, execErr := store.DB.ExecContext(ctx, `UPDATE orders SET order_status='completed'`); execErr != nil { // execErr 是状态改写错误。
					t.Fatal(execErr)
				}
				if !service.handleItemGreeting(ctx, chatMsg("在吗", "item1", "chat1")) {
					t.Fatal("跳过时不应占用一次性记录")
				}
			}
		})
	}
}
