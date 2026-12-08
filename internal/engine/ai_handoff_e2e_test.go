package engine

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/llmclient"
	"xianyu-go/internal/llmclient/llmsim"
)

// handoffE2E 是“AI 判断需要人工”端到端夹具：真实 SQLite、真实回复服务与 AI 回复器、真实 llmclient，
// 只有模型端点（llmsim 网关）、消息投递和人工客服通知接收方是替身。
type handoffE2E struct {
	// store 是隔离 SQLite 仓储。
	store *db.Store
	// gateway 是脚本化的 LLM 网关，记录发给模型的全部请求。
	gateway *llmsim.Gateway
	// service 是装配了人工介入跟踪器与通知端口的回复服务。
	service *ReplyService
	// tracker 是账号级人工介入跟踪器。
	tracker *manualTakeoverTracker
	// clock 是跟踪器的模拟时钟。
	clock *fakeClock
	// delivery 记录实际发给买家的回复。
	delivery *recordingDelivery
	// handler 记录收到的人工客服通知。
	handler *manualRequestRecorder
}

// handoffE2EOptions 描述一次端到端夹具的账号配置。
type handoffE2EOptions struct {
	// protocol 是模型协议（openai 或 anthropic）。
	protocol string
	// handoff 是账号“AI 判断需要人工时通知”开关。
	handoff bool
	// minutes 是人工介入暂停分钟数。
	minutes int
	// scope 是人工介入暂停范围（ai 或 all）。
	scope string
}

// newHandoffE2E 创建端到端夹具并写入账号 AI 配置与模型端点设置。
func newHandoffE2E(t *testing.T, options handoffE2EOptions) *handoffE2E {
	t.Helper()
	// store、cleanup 是隔离数据库及其关闭函数。
	store, cleanup := newReplyStore(t)
	t.Cleanup(cleanup)
	// ctx 是夹具初始化使用的测试上下文。
	ctx := context.Background()
	// admin 是夹具账号所有者。
	admin, _ := store.Users.GetByUsername(ctx, "admin")
	// err 保存该步骤返回的错误，非空即说明未按预期完成。
	if _, err := store.Cookies.UpdateSettings(ctx, "cid", db.AccountSettingsUpdate{UserID: admin.ID, ManualTakeoverMinutes: &options.minutes, ManualTakeoverScope: &options.scope}); err != nil {
		t.Fatalf("保存人工介入配置: %v", err)
	}
	// gateway 是脚本化 LLM 网关。
	gateway := llmsim.New(t)
	// handoffFlag 是开关写入数据库的整数值。
	handoffFlag := 0
	if options.handoff {
		handoffFlag = 1
	}
	// err 保存该步骤返回的错误，非空即说明未按预期完成。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings (cookie_id, ai_enabled, custom_prompts, ai_mode, ai_handoff_enabled) VALUES ('cid', 1, '', 'full_service', ?)`, handoffFlag); err != nil {
		t.Fatalf("写入 AI 设置: %v", err)
	}
	for /* key、value 是全局模型端点设置。 */ key, value := range map[string]string{"ai_api_key": "sk-e2e", "ai_api_url": gateway.URL(), "ai_api_protocol": options.protocol} {
		if err := store.Settings.Set(ctx, key, value); err != nil {
			t.Fatalf("写入设置 %s: %v", key, err)
		}
	}
	// fixture 汇总全部真实组件与替身。
	fixture := &handoffE2E{store: store, gateway: gateway, delivery: &recordingDelivery{}, handler: &manualRequestRecorder{}}
	fixture.tracker, fixture.clock = newTestManualTakeover()
	fixture.service = NewReplyService("cid", store, fixture.delivery, nil, NewAIReplier("cid", store, nil), nil)
	fixture.service.manualTakeover = fixture.tracker
	fixture.service.manualRequests = func() Handler { return fixture.handler }
	return fixture
}

// say 模拟买家在会话 chat-1 发来一条消息并同步跑完一个回复轮次（与生产的合并轮次入口一致）。
func (f *handoffE2E) say(t *testing.T, text string) {
	t.Helper()
	// message 是买家消息。
	message := ChatMessage{AccountID: "cid", ChatID: "chat-1", ItemID: "item1", SenderUserID: "buyer1", SenderName: "小明", Text: text, MessageID: "m-" + text}
	f.service.enqueueIncoming(message)
	// err 保存该步骤返回的错误，非空即说明未按预期完成。
	if err := f.service.HandleBatch(context.Background(), "chat-1"); err != nil {
		t.Fatalf("回复轮次失败: %v", err)
	}
}

// sent 返回已发送给买家的回复文本。
func (f *handoffE2E) sent() []string {
	f.delivery.mu.Lock()
	defer f.delivery.mu.Unlock()
	// texts 收集回复文本。
	texts := make([]string, 0, len(f.delivery.messages))
	for /* message 是单条已发送回复。 */ _, message := range f.delivery.messages {
		texts = append(texts, message.Text)
	}
	return texts
}

// notifications 返回已收到的人工客服通知快照。
func (f *handoffE2E) notifications() []ChatManualRequest {
	f.handler.requestMu.Lock()
	defer f.handler.requestMu.Unlock()
	return append([]ChatManualRequest(nil), f.handler.requests...)
}

// TestHandoffE2EBothProtocols 验证两种模型协议下的完整链路：提示词带规则、标记被剥离、回复照常发送、
// 通知带完整定位信息、会话进入暂停，暂停期间 AI 不再被调用。
func TestHandoffE2EBothProtocols(t *testing.T) {
	for /* protocol 是被测模型协议。 */ _, protocol := range []string{llmclient.ProtocolOpenAI, llmclient.ProtocolAnthropic} {
		t.Run(protocol, func(t *testing.T) {
			// fixture 是开启开关、暂停 10 分钟（仅 AI）的夹具。
			fixture := newHandoffE2E(t, handoffE2EOptions{protocol: protocol, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAI})
			fixture.gateway.Enqueue(llmsim.Step{Text: "已通知店主，请稍候。[[NEED_HUMAN]]"})
			fixture.say(t, "我要退款")
			// got 是已发送给买家的回复文本列表。
			if got := fixture.sent(); len(got) != 1 || got[0] != "已通知店主，请稍候。" {
				t.Fatalf("买家只应看到去掉标记的正文: %#v", got)
			}
			// requests 是发给模型的请求记录。
			requests := fixture.gateway.Requests()
			if len(requests) != 1 || requests[0].Protocol != protocol || !strings.Contains(requests[0].System, "[[NEED_HUMAN]]") || requests[0].UserText() != "我要退款" {
				t.Fatalf("发给模型的请求不符: %+v", requests)
			}
			// notes 是收到的人工客服通知。
			notes := fixture.notifications()
			if len(notes) != 1 || notes[0].Trigger != ManualTriggerAI || notes[0].AccountID != "cid" || notes[0].ChatID != "chat-1" || notes[0].ItemID != "item1" ||
				notes[0].BuyerID != "buyer1" || notes[0].BuyerName != "小明" || notes[0].Text != "我要退款" {
				t.Fatalf("通知内容不符: %#v", notes)
			}
			if !fixture.tracker.isPaused("chat-1", 10*time.Minute) {
				t.Fatal("会话应进入人工介入暂停")
			}
			// 保存的对话历史不得含内部标记，否则会回灌进后续提示词。
			history, err := fixture.store.AIReply.ConversationHistory(context.Background(), "cid", "chat-1", "item1", 10)
			if err != nil || len(history) != 2 || strings.Contains(history[1].Content, "[[") {
				t.Fatalf("对话历史应已剥离标记: %+v err=%v", history, err)
			}
			// 暂停期间买家继续发言：AI 不再被调用，也不再发送或通知。
			fixture.say(t, "怎么还没人理我")
			if fixture.gateway.Calls() != 1 || len(fixture.sent()) != 1 || len(fixture.notifications()) != 1 {
				t.Fatalf("暂停期间不应调用 AI/发送/通知: calls=%d sent=%d notes=%d", fixture.gateway.Calls(), len(fixture.sent()), len(fixture.notifications()))
			}
		})
	}
}

// TestHandoffE2EPauseExpiryAndNotificationDedup 验证暂停到期后 AI 恢复，且 10 分钟去重窗口内再次转人工不重复通知、窗口外再次通知。
func TestHandoffE2EPauseExpiryAndNotificationDedup(t *testing.T) {
	// fixture 是暂停 5 分钟的夹具。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolOpenAI, handoff: true, minutes: 5, scope: db.ManualTakeoverScopeAI})
	fixture.gateway.Enqueue(llmsim.Step{Text: "稍等[[NEED_HUMAN]]"}, llmsim.Step{Text: "好的"}, llmsim.Step{Text: "再稍等[[NEED_HUMAN]]"}, llmsim.Step{Text: "第三次[[NEED_HUMAN]]"})
	fixture.say(t, "我要投诉") // t=0：通知 #1，暂停到 5 分钟。
	fixture.clock.advance(5*time.Minute + time.Second)
	fixture.say(t, "还在吗") // 暂停到期，AI 恢复，普通回复。
	if fixture.gateway.Calls() != 2 || len(fixture.notifications()) != 1 {
		t.Fatalf("暂停到期后 AI 应恢复且不通知: calls=%d notes=%d", fixture.gateway.Calls(), len(fixture.notifications()))
	}
	fixture.say(t, "我还是要投诉") // t≈5m：再次转人工，仍在 10 分钟去重窗口内，不重复通知。
	if len(fixture.notifications()) != 1 {
		t.Fatalf("去重窗口内不应重复通知: %d", len(fixture.notifications()))
	}
	if !fixture.tracker.isPaused("chat-1", 5*time.Minute) {
		t.Fatal("即使不重复通知，会话也应重新进入暂停")
	}
	fixture.clock.advance(6 * time.Minute)
	fixture.say(t, "怎么办") // t≈11m：超出去重窗口，再次通知。
	if got := fixture.notifications(); len(got) != 2 {
		t.Fatalf("超出去重窗口应再次通知: %d", len(got))
	}
	// got 是已发送给买家的回复文本列表。
	if got := fixture.sent(); len(got) != 4 || got[1] != "好的" {
		t.Fatalf("四轮回复都应发出: %#v", got)
	}
}

// TestHandoffE2EDisabledStripsMarkerWithoutNotifying 验证开关关闭时：提示词不含规则、标记仍被剥离、不通知也不暂停。
func TestHandoffE2EDisabledStripsMarkerWithoutNotifying(t *testing.T) {
	// fixture 是关闭开关的夹具。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolOpenAI, handoff: false, minutes: 10, scope: db.ManualTakeoverScopeAI})
	fixture.gateway.Enqueue(llmsim.Step{Text: "好的[[NEED_HUMAN]]"})
	fixture.say(t, "我要退款")
	// requests 是发给模型的请求记录。
	requests := fixture.gateway.Requests()
	if len(requests) != 1 || strings.Contains(requests[0].System, "NEED_HUMAN") {
		t.Fatalf("关闭时提示词不应含转人工规则: %+v", requests)
	}
	// got 是已发送给买家的回复文本列表。
	if got := fixture.sent(); len(got) != 1 || got[0] != "好的" {
		t.Fatalf("标记必须剥离: %#v", got)
	}
	if len(fixture.notifications()) != 0 || fixture.tracker.isPaused("chat-1", 10*time.Minute) {
		t.Fatal("关闭时不应通知或暂停")
	}
}

// TestHandoffE2EMarkerOnlyNotifiesWithoutSending 验证模型只输出标记时：不发空消息、不写对话历史，但通知并暂停。
func TestHandoffE2EMarkerOnlyNotifiesWithoutSending(t *testing.T) {
	// fixture 是开启开关的夹具。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolAnthropic, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAI})
	fixture.gateway.Enqueue(llmsim.Step{Text: "[[NEED_HUMAN]]"})
	fixture.say(t, "我要找人工")
	if len(fixture.sent()) != 0 || len(fixture.notifications()) != 1 || !fixture.tracker.isPaused("chat-1", 10*time.Minute) {
		t.Fatalf("仅标记应只通知并暂停: sent=%#v notes=%d", fixture.sent(), len(fixture.notifications()))
	}
	// err 保存该步骤返回的错误，非空即说明未按预期完成；history 是已保存的 AI 对话历史。
	history, err := fixture.store.AIReply.ConversationHistory(context.Background(), "cid", "chat-1", "item1", 10)
	if err != nil || len(history) != 0 {
		t.Fatalf("仅标记不应写入对话历史: %+v err=%v", history, err)
	}
}

// TestHandoffE2EScopeAllSilencesEverythingAfterHandoff 验证暂停范围为全部时：转人工后默认回复也不再发送。
func TestHandoffE2EScopeAllSilencesEverythingAfterHandoff(t *testing.T) {
	// fixture 是暂停范围为全部的夹具。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolOpenAI, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAll})
	// err 保存该步骤返回的错误，非空即说明未按预期完成。
	if _, err := fixture.store.DB.ExecContext(context.Background(), `INSERT INTO default_replies (cookie_id, enabled, reply_content, reply_once) VALUES ('cid', 1, '默认回复', 0)`); err != nil {
		t.Skipf("默认回复表结构不同，跳过: %v", err)
	}
	fixture.gateway.Enqueue(llmsim.Step{Text: "已转人工[[NEED_HUMAN]]"})
	fixture.say(t, "我要退款")
	fixture.say(t, "在吗")
	// got 是已发送给买家的回复文本列表。
	if got := fixture.sent(); len(got) != 1 || got[0] != "已转人工" || fixture.gateway.Calls() != 1 {
		t.Fatalf("全部暂停后不应再有任何自动回复: sent=%#v calls=%d", got, fixture.gateway.Calls())
	}
}

// TestHandoffE2EKeywordAndAICoexist 验证关键词“通知人工”与 AI 转人工并存：关键词命中时 AI 不被调用且只通知一次；
// 未命中关键词的会话由 AI 触发。
func TestHandoffE2EKeywordAndAICoexist(t *testing.T) {
	// fixture 是开启开关的夹具。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolOpenAI, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAI})
	// err 保存该步骤返回的错误，非空即说明未按预期完成。
	if _, err := fixture.store.DB.ExecContext(context.Background(), `INSERT INTO keywords (cookie_id,keyword,reply,type,notify_manual) VALUES ('cid','转人工','好的，已通知','text',1)`); err != nil {
		t.Fatal(err)
	}
	fixture.gateway.Enqueue(llmsim.Step{Text: "AI 判断[[NEED_HUMAN]]"})
	fixture.say(t, "请转人工")
	if fixture.gateway.Calls() != 0 {
		t.Fatalf("关键词命中时不应调用 AI: %d", fixture.gateway.Calls())
	}
	// notes 是关键词触发的通知。
	notes := fixture.notifications()
	if len(notes) != 1 || notes[0].Trigger != ManualTriggerKeyword {
		t.Fatalf("应为一条关键词通知: %#v", notes)
	}
	// 另一个会话没有命中关键词，由 AI 触发。
	message := ChatMessage{AccountID: "cid", ChatID: "chat-2", ItemID: "item1", SenderUserID: "buyer2", SenderName: "小红", Text: "东西坏了怎么办", MessageID: "m-2"}
	fixture.service.enqueueIncoming(message)
	// err 保存该步骤返回的错误，非空即说明未按预期完成。
	if err := fixture.service.HandleBatch(context.Background(), "chat-2"); err != nil {
		t.Fatal(err)
	}
	if notes = fixture.notifications(); len(notes) != 2 || notes[1].Trigger != ManualTriggerAI || notes[1].ChatID != "chat-2" {
		t.Fatalf("第二个会话应由 AI 触发通知: %#v", notes)
	}
}

// TestHandoffE2EModelFailuresNeverNotify 验证模型 HTTP 错误、拒绝回答、空内容时不通知、不暂停，也不发送空消息。
func TestHandoffE2EModelFailuresNeverNotify(t *testing.T) {
	// steps 是各种失败形态的模型响应。
	steps := map[string]llmsim.Step{
		"HTTP 500": {Status: http.StatusInternalServerError},
		"限流 429":   {Status: http.StatusTooManyRequests},
		"拒绝回答":     {Refuse: true},
		"空内容":      {Text: ""},
	}
	for /* name、step 是失败形态及其响应。 */ name, step := range steps {
		t.Run(name, func(t *testing.T) {
			// fixture 是开启开关的夹具。
			fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolAnthropic, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAI})
			fixture.gateway.Enqueue(step)
			fixture.say(t, "我要退款")
			if len(fixture.sent()) != 0 || len(fixture.notifications()) != 0 || fixture.tracker.isPaused("chat-1", 10*time.Minute) {
				t.Fatalf("模型失败时不应发送/通知/暂停: sent=%#v notes=%d", fixture.sent(), len(fixture.notifications()))
			}
		})
	}
}

// failingManualHandler 是通知端口总是失败的处理器替身，用于验证通知失败不影响回复。
type failingManualHandler struct {
	recordingHandler
}

// RequestManualReply 总是返回错误。
func (h *failingManualHandler) RequestManualReply(_ context.Context, _ ChatManualRequest) error {
	return errors.New("通知渠道不可用")
}

// TestHandoffE2ENotifierFailureDoesNotBlockReply 验证通知发送失败时，AI 回复仍发给买家，会话仍进入暂停。
func TestHandoffE2ENotifierFailureDoesNotBlockReply(t *testing.T) {
	// fixture 是开启开关的夹具，通知端口替换为总是失败的处理器。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolOpenAI, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAI})
	// failing 是总是失败的通知处理器。
	failing := &failingManualHandler{}
	fixture.service.manualRequests = func() Handler { return failing }
	fixture.gateway.Enqueue(llmsim.Step{Text: "已转人工[[NEED_HUMAN]]"})
	fixture.say(t, "我要退款")
	// got 是已发送给买家的回复文本列表。
	if got := fixture.sent(); len(got) != 1 || got[0] != "已转人工" || !fixture.tracker.isPaused("chat-1", 10*time.Minute) {
		t.Fatalf("通知失败不应影响回复与暂停: %#v", got)
	}
}

// TestHandoffE2EHumanAlreadyIntervenedDuringGeneration 验证模型生成期间人工已回复：AI 回复被丢弃且不再通知。
func TestHandoffE2EHumanAlreadyIntervenedDuringGeneration(t *testing.T) {
	// fixture 是开启开关的夹具。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolOpenAI, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAI})
	// 模型响应前延迟 200ms，期间人工在会话里回复。
	fixture.gateway.Enqueue(llmsim.Step{Text: "已转人工[[NEED_HUMAN]]", Delay: 200 * time.Millisecond})
	go func() {
		time.Sleep(50 * time.Millisecond)
		fixture.tracker.markManual("chat-1", fixture.clock.now())
	}()
	fixture.say(t, "我要退款")
	if len(fixture.sent()) != 0 || len(fixture.notifications()) != 0 {
		t.Fatalf("人工已在场时应丢弃 AI 回复且不通知: sent=%#v notes=%d", fixture.sent(), len(fixture.notifications()))
	}
}

// TestHandoffE2EConcurrentChatsNotifiedIndependently 验证多个会话并发转人工时，每个会话各通知一次、各自暂停（含 -race）。
func TestHandoffE2EConcurrentChatsNotifiedIndependently(t *testing.T) {
	// fixture 是开启开关的夹具；脚本耗尽后一律返回带标记的回复。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolOpenAI, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAI})
	fixture.gateway.SetFallback(llmsim.Step{Text: "已转人工[[NEED_HUMAN]]"})
	// chats 是并发咨询的会话数。
	const chats = 8
	// group 等待全部会话完成。
	var group sync.WaitGroup
	for /* index 是会话序号。 */ index := 0; index < chats; index++ {
		group.Add(1)
		go func(chatID string) {
			defer group.Done()
			// message 是该会话买家的消息。
			message := ChatMessage{AccountID: "cid", ChatID: chatID, ItemID: "item1", SenderUserID: "buyer-" + chatID, Text: "我要退款", MessageID: "m-" + chatID}
			fixture.service.enqueueIncoming(message)
			_ = fixture.service.HandleBatch(context.Background(), chatID)
		}("chat-" + string(rune('a'+index)))
	}
	group.Wait()
	// seen 统计各会话收到的通知次数。
	seen := map[string]int{}
	for /* note 是一条收到的通知。 */ _, note := range fixture.notifications() {
		seen[note.ChatID]++
	}
	if len(seen) != chats || len(fixture.sent()) != chats {
		t.Fatalf("每个会话应通知并回复一次: notified=%v sent=%d", seen, len(fixture.sent()))
	}
	for /* chatID、count 是会话及其通知次数。 */ chatID, count := range seen {
		if count != 1 {
			t.Fatalf("会话 %s 通知了 %d 次", chatID, count)
		}
	}
}

// TestHandoffE2EThroughDispatcherDebounce 经真实分发器的合并等待入口验证：买家连发两条消息合并为一轮，只调用一次模型、通知一次。
func TestHandoffE2EThroughDispatcherDebounce(t *testing.T) {
	// fixture 是开启开关的夹具；合并等待缩短为 1 秒。
	fixture := newHandoffE2E(t, handoffE2EOptions{protocol: llmclient.ProtocolOpenAI, handoff: true, minutes: 10, scope: db.ManualTakeoverScopeAI})
	shortenMergeWindow(fixture.store)
	fixture.gateway.Enqueue(llmsim.Step{Text: "已转人工[[NEED_HUMAN]]"})
	// observer 提供会话角色与本地商品归属，使自动回复前置检查通过。
	observer := &localOwnershipHandlerFixture{roleHandlerFixture: &roleHandlerFixture{recordingHandler: &recordingHandler{}}, owned: true}
	// dispatcher 是真实消息分发器，复用夹具的回复服务与跟踪器。
	dispatcher := newMessageDispatcher(messageDispatcherConfig{
		CookieID: "cid", Reply: fixture.service, ManualTakeover: fixture.tracker,
		CurrentCookie:  func() string { return "unb=123" },
		CurrentHandler: func() Handler { return observer },
	})
	defer dispatcher.stop()
	for /* text 是买家依次发送的分段消息。 */ _, text := range []string{"你好", "我要退款"} {
		dispatcher.scheduleDebouncedReply(ChatMessage{AccountID: "cid", ChatID: "chat-d", ItemID: "item1", SenderUserID: "buyer1", SenderName: "小明", Text: text, MessageID: "id-" + text})
		time.Sleep(100 * time.Millisecond)
	}
	waitFor(t, "合并回复与通知", 6*time.Second, func() bool { return len(fixture.sent()) == 1 && len(fixture.notifications()) == 1 })
	if fixture.gateway.Calls() != 1 || fixture.gateway.Requests()[0].UserText() != "你好\n我要退款" {
		t.Fatalf("应合并为一次模型请求: calls=%d", fixture.gateway.Calls())
	}
	// note 是收到的第一条人工客服通知。
	if note := fixture.notifications()[0]; note.Trigger != ManualTriggerAI || note.Text != "你好\n我要退款" {
		t.Fatalf("通知应携带合并后的买家原话: %#v", note)
	}
}
