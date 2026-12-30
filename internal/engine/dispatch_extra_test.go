package engine

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"xianyu-go/internal/automation"
)

// TestHandleMessage_SystemEventRoutesToAutomation 付款待发货系统卡片进入自动化中心，不进入回复链。
func TestHandleMessage_SystemEventRoutesToAutomation(t *testing.T) {
	// acc、h、cleanup 用于本次流程后续判断的acc、h、cleanup
	acc, h, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// decrypted 用于本次流程后续判断的decrypted
	decrypted := mustPaidDeliveryCard(t)
	acc.handleMessage(decrypted)

	// 系统事件应交给 handler.HandleSystemEvent（recordingHandler 目前不记录系统事件，
	// 但自动化 ExtractTaskFromWS 应识别为 TriggerOrderPaid——这里通过 handler 间接断言）。
	// 直接验证：handleMessage 不应触发任何防抖回复投递。
	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	// chats 用于本次流程后续判断的chats
	chats := len(h.chats)
	h.mu.Unlock()
	if chats != 0 {
		t.Errorf("系统卡片不应进入回复链，got %d 条聊天投递", chats)
	}
}

// systemCapturingHandler 捕获系统事件，用于断言 handleMessage 把系统卡片交给自动化。
type systemCapturingHandler struct {
	recordingHandler
	mu    sync.Mutex
	tasks []automation.Task
}

// HandleSystemEvent 处理系统Event。
func (s *systemCapturingHandler) HandleSystemEvent(_ context.Context, task automation.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks = append(s.tasks, task)
	return nil
}

// TestHandleMessage_SystemEventDispatchedToHandler 系统卡片经 handleMessage 进入 handler.HandleSystemEvent。
func TestHandleMessage_SystemEventDispatchedToHandler(t *testing.T) {
	// acc、cleanup 用于本次流程后续判断的acc、cleanup
	acc, _, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// h 用于本次流程后续判断的h
	h := &systemCapturingHandler{}
	acc.handler = h
	acc.handleMessage(mustPaidDeliveryCard(t))

	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.tasks) != 1 {
		t.Fatalf("应投递 1 个系统事件，got %d", len(h.tasks))
	}
	if h.tasks[0].TriggerType != automation.TriggerOrderPaid {
		t.Errorf("TriggerType=%q want %q", h.tasks[0].TriggerType, automation.TriggerOrderPaid)
	}
	if h.tasks[0].ObservedAt <= 0 {
		t.Error("系统事件应携带引擎接收时间")
	}
}

// TestHandleMessage_PlainChatRoutesToDebounce 普通聊天消息进入防抖回复链。
func TestHandleMessage_PlainChatRoutesToDebounce(t *testing.T) {
	// acc、h、cleanup 用于本次流程后续判断的acc、h、cleanup
	acc, h, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// 构造一条普通聊天消息（非系统卡片、非 contentType 14/26）。
	decrypted := plainChatMessage(t, "你好老板", "buyer1", "chat-plain")
	acc.handleMessage(decrypted)

	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 1 {
		t.Fatalf("应投递 1 条聊天消息，got %d", len(h.chats))
	}
	if h.chats[0].Text != "你好老板" {
		t.Errorf("Text=%q want 你好老板", h.chats[0].Text)
	}
}

// TestHandleMessage_ContentType14Filtered contentType=14 系统提示不进入回复链。
func TestHandleMessage_ContentType14Filtered(t *testing.T) {
	// acc、h、cleanup 用于本次流程后续判断的acc、h、cleanup
	acc, h, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	acc.handleMessage(mustContentType14Notice(t))
	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 0 {
		t.Errorf("contentType=14 不应进入回复链，got %d", len(h.chats))
	}
}

// TestHandleMessage_RefundCardFiltered contentType=26 退款卡片不进入回复链。
func TestHandleMessage_RefundCardFiltered(t *testing.T) {
	// acc、h、cleanup 用于本次流程后续判断的acc、h、cleanup
	acc, h, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	acc.handleMessage(mustRefundTradeCard(t))
	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 0 {
		t.Errorf("退款卡片不应进入回复链，got %d", len(h.chats))
	}
}

// TestHandleMessage_DedupSkipsRepeat 同一 msgID 的重复消息只处理一次。
func TestHandleMessage_DedupSkipsRepeat(t *testing.T) {
	// acc、h、cleanup 用于本次流程后续判断的acc、h、cleanup
	acc, h, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// decrypted 用于本次流程后续判断的decrypted
	decrypted := plainChatMessage(t, "重复消息", "buyer1", "chat-dup")
	acc.handleMessage(decrypted)
	acc.handleMessage(decrypted) // 重复
	acc.handleMessage(decrypted) // 再次重复

	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 1 {
		t.Errorf("去重后应只投递 1 条，got %d", len(h.chats))
	}
}

// TestHandleMessage_RecordsOwnWebSocketEchoWithoutAutoReply 验证官方客户端回显会走出站观察持久化，但绝不触发自动回复。
func TestHandleMessage_RecordsOwnWebSocketEchoWithoutAutoReply(t *testing.T) {
	// acc 是待测账号；h 记录业务处理调用；cleanup 释放测试数据库和运行时资源。
	acc, h, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// decrypted 模拟官方客户端发送的文本回显，深链提供真实买家身份，PNM 键用于后续持久化幂等。
	decrypted := plainChatMessage(t, "官方客户端发送", "123", "chat-own")
	// envelope 保存可变测试消息信封，用于补齐官方回显的 PNM 键和对端用户标识。
	envelope := decrypted["1"].(map[string]any)
	envelope["3"] = "own-message.PNM"
	// extension 保存消息展示扩展；深链中的 peerUserId 必须指向买家而不是当前账号。
	extension := envelope["10"].(map[string]any)
	extension["reminderUrl"] = "fleamarket://message_chat?itemId=item-chat-own&peerUserId=buyer-own"
	acc.handleMessage(decrypted)
	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 0 {
		t.Fatalf("账号自身消息回显不应触发自动回复，got %d", len(h.chats))
	}
	if len(h.outgoing) != 1 {
		t.Fatalf("账号自身消息回显应交给出站观察器，got %d", len(h.outgoing))
	}
	// echo 保存观察器收到的出站回显，用于断言会话、买家和平台幂等键未丢失。
	echo := h.outgoing[0]
	if echo.AccountID != "cid" || echo.ChatID != "chat-own" || echo.BuyerID != "buyer-own" || echo.MessageKey != "own-message.PNM" || echo.Text != "官方客户端发送" {
		t.Fatalf("官方客户端出站回显字段错误: %+v", echo)
	}
}

// TestHandleMessage_NoReminderNoOp 无 reminderContent 的消息不进入回复链也不报错。
func TestHandleMessage_NoReminderNoOp(t *testing.T) {
	// acc、h、cleanup 用于本次流程后续判断的acc、h、cleanup
	acc, h, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// 缺少 reminderContent 的消息。
	decrypted := map[string]any{
		"1": map[string]any{
			"2": "123@goofish",
			"10": map[string]any{
				"senderUserId": "b1",
			},
		},
	}
	acc.handleMessage(decrypted)
	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 0 {
		t.Errorf("无 reminder 不应投递，got %d", len(h.chats))
	}
}

// TestDispatch_UpdatesLastMsgReceived dispatch 记录消息接收时间。
func TestDispatch_UpdatesLastMsgReceived(t *testing.T) {
	// acc、cleanup 用于本次流程后续判断的acc、cleanup
	acc, _, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	acc.mu.Lock()
	acc.lastMsgReceived = time.Time{}
	acc.mu.Unlock()

	// before 用于本次流程后续判断的before
	before := time.Now()
	acc.dispatch(plainChatMessage(t, "hi", "b1", "c1"))
	// dispatch 内部起 goroutine，等其更新 lastMsgReceived。
	time.Sleep(50 * time.Millisecond)

	acc.mu.Lock()
	// last 用于本次流程后续判断的last
	last := acc.lastMsgReceived
	acc.mu.Unlock()
	if last.IsZero() || last.Before(before) {
		t.Errorf("dispatch 应更新 lastMsgReceived，got %v", last)
	}
}

// TestDispatch_SemaphoreFullQueuesChatWithoutBlocking 并发槽位满时聊天消息排队等待，dispatch 不阻塞接收 goroutine。
func TestDispatch_SemaphoreFullQueuesChatWithoutBlocking(t *testing.T) {
	// acc、cleanup 用于本次流程后续判断的acc、cleanup
	acc, _, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// 把信号量填满，再投递一条：应进入排队，dispatch 立即返回。
	for i := 0; i < MessageSemaphoreSize; i++ {
		acc.sem <- struct{}{}
	}
	// done 在 dispatch 返回后关闭。
	done := make(chan struct{})
	go func() {
		acc.dispatch(plainChatMessage(t, "overflow", "b1", "c1"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("dispatch 在信号量满时应立即返回，不应阻塞")
	}
	if /* got 是当前排队长度 */ got := len(acc.chatQueue); got != 1 {
		t.Fatalf("槽位满时聊天消息应排队，队列长度=%d", got)
	}

	// 释放信号量后排队消息取得槽位并离开队列。
	for i := 0; i < MessageSemaphoreSize; i++ {
		<-acc.sem
	}
	// deadline 是等待排队消息离队的截止时间。
	deadline := time.Now().Add(time.Second)
	for len(acc.chatQueue) > 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if /* got 是当前排队长度 */ got := len(acc.chatQueue); got != 0 {
		t.Fatalf("槽位释放后排队消息应被处理，队列长度=%d", got)
	}
}

// TestDispatch_ChatQueueFullDrops 并发槽位与排队都满时才丢弃聊天消息。
func TestDispatch_ChatQueueFullDrops(t *testing.T) {
	// finished 统计被释放的任务数。
	finished := make(chan struct{}, 1)
	// dispatcher 是不启动账号网络连接的消息分发器。
	dispatcher := newMessageDispatcher(messageDispatcherConfig{
		CookieID: "cid", CurrentCookie: func() string { return "unb=123" },
		BeginTask: func() (context.Context, func(), bool) {
			return context.Background(), func() { finished <- struct{}{} }, true
		},
	})
	for range cap(dispatcher.sem) {
		dispatcher.sem <- struct{}{}
	}
	for range cap(dispatcher.chatQueue) {
		dispatcher.chatQueue <- struct{}{}
	}
	dispatcher.dispatch(plainChatMessage(t, "dropped", "b1", "c1"))
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("排队已满时聊天消息应立即丢弃并释放任务")
	}
}

// TestDispatch_SystemEventWaitsForCapacityInsteadOfDropping 封装TestDispatch系统EventWaitsForCapacityInsteadOfDropping业务协调。
func TestDispatch_SystemEventWaitsForCapacityInsteadOfDropping(t *testing.T) {
	// acc、cleanup 用于本次流程后续判断的acc、cleanup
	acc, _, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()
	// h 用于本次流程后续判断的h
	h := &systemCapturingHandler{}
	acc.handler = h
	for // i 用于本次流程后续判断的i
	i := 0; i < MessageSemaphoreSize; i++ {
		acc.sem <- struct{}{}
	}
	// event 用于本次流程后续判断的event
	event := mustPaidDeliveryCard(t)
	// done 用于本次流程后续判断的done
	done := make(chan struct{})
	go func() {
		acc.dispatch(event)
		close(done)
	}()
	// dispatch 运行在接收 goroutine 上，槽位满时也必须立即返回。
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("system event dispatch blocked the receive goroutine while semaphore was full")
	}
	time.Sleep(100 * time.Millisecond)
	h.mu.Lock()
	// early 是槽位释放前已处理的系统事件数。
	early := len(h.tasks)
	h.mu.Unlock()
	if early != 0 {
		t.Fatalf("system event should wait for capacity, handled=%d", early)
	}
	<-acc.sem
	// deadline 用于本次流程后续判断的deadline
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		// count 用于本次流程后续判断的数量
		count := len(h.tasks)
		h.mu.Unlock()
		if count == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.mu.Lock()
	// count 用于本次流程后续判断的数量
	count := len(h.tasks)
	h.mu.Unlock()
	if count != 1 {
		t.Fatalf("system event count=%d want 1", count)
	}
	for len(acc.sem) > 0 {
		<-acc.sem
	}
}

// TestScheduleDebouncedReply_DifferentChatIDsNotCoalesced 不同 chat_id 的消息各自独立防抖，不合并。
func TestScheduleDebouncedReply_DifferentChatIDsNotCoalesced(t *testing.T) {
	// acc、h、cleanup 用于本次流程后续判断的acc、h、cleanup
	acc, h, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// chat1 用于本次流程后续判断的chat1
	chat1 := ChatMessage{AccountID: "cid", ChatID: "chat-a", Text: "A1", SenderUserID: "b1"}
	// chat2 用于本次流程后续判断的chat2
	chat2 := ChatMessage{AccountID: "cid", ChatID: "chat-b", Text: "B1", SenderUserID: "b2"}
	chat1.CookieStr = "cookie"
	chat2.CookieStr = "cookie"

	acc.scheduleDebouncedReply(chat1)
	acc.scheduleDebouncedReply(chat2)

	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 2 {
		t.Fatalf("不同 chat_id 应各自投递，got %d 条: %+v", len(h.chats), h.chats)
	}
	// texts 用于本次流程后续判断的texts
	texts := map[string]bool{}
	// c 表示当前遍历过程中的c
	for _, c := range h.chats {
		texts[c.Text] = true
	}
	if !texts["A1"] || !texts["B1"] {
		t.Errorf("应投递 A1 和 B1，got %+v", texts)
	}
}

// TestScheduleDebouncedReply_TimerReset 同一 chat_id 连续消息：每条都立即交给业务处理器落库（不再被防抖吞掉），
// 但只保留一个合并等待计时器，并随新消息重置。
func TestScheduleDebouncedReply_TimerReset(t *testing.T) {
	// acc、h、store、cleanup 是账号、记录型处理器、数据库及清理函数。
	acc, h, store, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()
	attachReplyService(acc, store)

	// 第一条立即调度。
	first := ChatMessage{AccountID: "cid", ChatID: "chat-reset", Text: "first", SenderUserID: "b1"}
	first.CookieStr = "cookie"
	acc.scheduleDebouncedReply(first)
	// 第一条应当已经落库。
	h.mu.Lock()
	if len(h.chats) != 1 || h.chats[0].Text != "first" {
		h.mu.Unlock()
		t.Fatalf("第一条应立即交给业务处理器: %+v", h.chats)
	}
	h.mu.Unlock()

	// 在合并等待内再投递第二条：重置同一个计时器，而不是新增。
	time.Sleep(MessageDebounceDelay / 2)
	// second 是第二条买家消息。
	second := ChatMessage{AccountID: "cid", ChatID: "chat-reset", Text: "second", SenderUserID: "b1"}
	second.CookieStr = "cookie"
	acc.scheduleDebouncedReply(second)
	acc.debounceMu.Lock()
	// timers 是当前登记的合并等待计时器数；entry 是该会话计时条目，应指向最新消息并保留批次起点。
	timers, entry := len(acc.debounceTimers), acc.debounceTimers["chat-reset"]
	acc.debounceMu.Unlock()
	if timers != 1 || entry == nil || entry.lastMsg.Text != "second" || entry.firstAt.IsZero() {
		t.Fatalf("应只有一个计时器且指向最新消息: timers=%d entry=%+v", timers, entry)
	}

	time.Sleep(MessageDebounceDelay + 300*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 2 || h.chats[0].Text != "first" || h.chats[1].Text != "second" {
		t.Fatalf("两条消息都应按到达顺序落库: %+v", h.chats)
	}
	acc.debounceMu.Lock()
	defer acc.debounceMu.Unlock()
	if len(acc.debounceTimers) != 0 {
		t.Fatalf("到期后计时器应被清理: %d", len(acc.debounceTimers))
	}
}

// TestScheduleDebouncedReply_StopClearsTimers Stop 后未触发的合并等待计时器被取消，不再开始回复；
// 消息本身在到达时已经落库，不会重复交给业务处理器。
func TestScheduleDebouncedReply_StopClearsTimers(t *testing.T) {
	// acc、h、store、cleanup 是账号、记录型处理器、数据库及清理函数。
	acc, h, store, cleanup := newAccountForTest(t)
	defer cleanup()
	// delivery 记录回复服务发送的消息，用于确认 Stop 之后没有任何回复。
	delivery := attachReplyService(acc, store)

	// chat 是买家消息。
	chat := ChatMessage{AccountID: "cid", ChatID: "chat-stop", Text: "won't deliver", SenderUserID: "b1"}
	chat.CookieStr = "cookie"
	acc.scheduleDebouncedReply(chat)
	// 立即 Stop，定时器应被取消。
	acc.Stop()

	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 1 {
		t.Errorf("消息应在到达时落库且只落库一次，got %d", len(h.chats))
	}
	if delivery.count() != 0 {
		t.Errorf("Stop 后不应发送任何回复，got %d", delivery.count())
	}
	acc.debounceMu.Lock()
	defer acc.debounceMu.Unlock()
	if len(acc.debounceTimers) != 0 {
		t.Errorf("Stop 后不应残留计时器: %d", len(acc.debounceTimers))
	}
}

// cancelAwareHandler 用于本次流程后续判断的取消AwareHandler
type cancelAwareHandler struct {
	started  chan struct{}
	canceled chan struct{}
}

// HandleChatMessage 处理聊天消息。
func (h *cancelAwareHandler) HandleChatMessage(ctx context.Context, _ ChatMessage) error {
	close(h.started)
	<-ctx.Done()
	close(h.canceled)
	return ctx.Err()
}

// HandleSystemEvent 处理系统Event。
func (h *cancelAwareHandler) HandleSystemEvent(context.Context, automation.Task) error { return nil }

// OnPasswordLoginRefresh 封装On密码登录Refresh业务协调。
func (h *cancelAwareHandler) OnPasswordLoginRefresh(context.Context, string) bool { return false }

// OnAccountAlert 封装On账号Alert业务协调。
func (h *cancelAwareHandler) OnAccountAlert(context.Context, string, string, string, string) {}

// TestStopCancelsInFlightReplyHandler 封装TestStopCancelsInFlight回复Handler业务协调。
func TestStopCancelsInFlightReplyHandler(t *testing.T) {
	// handler 用于本次流程后续判断的handler
	handler := &cancelAwareHandler{started: make(chan struct{}), canceled: make(chan struct{})}
	// acc 用于本次流程后续判断的acc
	acc := New(Config{CookieID: "cid", CookieStr: "unb=1", Handler: handler})
	acc.reply = nil
	// ctx、cancel 用于本次流程后续判断的ctx、cancel
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	acc.lifecycle.start(ctx, cancel)
	// 业务处理器会阻塞到上下文取消；接收链路同步调用它，所以必须放在独立 goroutine（生产中每条消息本就在自己的任务里）。
	go acc.scheduleDebouncedReply(ChatMessage{ChatID: "cancel-chat", SenderUserID: "buyer", Text: "hi"})
	select {
	case <-handler.started:
	case <-time.After(MessageDebounceDelay + time.Second):
		t.Fatal("handler did not start")
	}
	// done 用于本次流程后续判断的done
	done := make(chan struct{})
	go func() {
		acc.Stop()
		close(done)
	}()
	select {
	case <-handler.canceled:
	case <-time.After(time.Second):
		t.Fatal("in-flight handler context was not canceled")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Stop did not wait for handler exit")
	}
}

// TestCleanupDedupLocked_ExpiredRemoved 过期消息 ID 被清理。
func TestCleanupDedupLocked_ExpiredRemoved(t *testing.T) {
	// acc、cleanup 用于本次流程后续判断的acc、cleanup
	acc, _, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// now 用于本次流程后续判断的now
	now := time.Now()
	acc.dedupMu.Lock()
	// 一条过期（>1h）、一条新鲜。
	acc.processed["old-msg"] = now.Add(-2 * time.Hour)
	acc.processed["fresh-msg"] = now
	acc.dedupMu.Unlock()

	acc.dedupMu.Lock()
	acc.cleanupDedupLocked(now)
	acc.dedupMu.Unlock()

	acc.dedupMu.Lock()
	defer acc.dedupMu.Unlock()
	if // ok 用于本次流程后续判断的ok
	_, ok := acc.processed["old-msg"]; ok {
		t.Error("过期消息应被清理")
	}
	if // ok 用于本次流程后续判断的ok
	_, ok := acc.processed["fresh-msg"]; !ok {
		t.Error("新鲜消息不应被清理")
	}
}

// TestCleanupDedupLocked_OverLimitDropsOldestHalf 超上限且都未过期时删最旧一半。
func TestCleanupDedupLocked_OverLimitDropsOldestHalf(t *testing.T) {
	// acc、cleanup 用于本次流程后续判断的acc、cleanup
	acc, _, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// now 用于本次流程后续判断的now
	now := time.Now()
	acc.dedupMu.Lock()
	// 填入 ProcessedIDsMaxSize + 10 条新鲜消息，时间递增。
	total := ProcessedIDsMaxSize + 10
	for // i 用于本次流程后续判断的i
	i := 0; i < total; i++ {
		// 时间按 i 递增，确保有明确的最旧一半。
		acc.processed["msg-"+itoa(i)] = now.Add(time.Duration(i) * time.Millisecond)
	}
	acc.cleanupDedupLocked(now)
	// remaining 用于本次流程后续判断的remaining
	remaining := len(acc.processed)
	acc.dedupMu.Unlock()

	// 删最旧一半后：total - total/2 = (ProcessedIDsMaxSize+10) - (ProcessedIDsMaxSize+10)/2。
	want := total - total/2
	if remaining != want {
		t.Errorf("超上限删半后剩余 %d，want %d", remaining, want)
	}
}

// itoa 简单整数转字符串，避免引入 strconv。
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	// neg 用于本次流程后续判断的neg
	neg := n < 0
	if neg {
		n = -n
	}
	// b 用于本次流程后续判断的b
	var b [20]byte
	// i 用于本次流程后续判断的i
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// TestCleanupDedupLocked_TriggeredByMarkAndCheck markAndCheckDedup 在超上限时触发清理。
func TestCleanupDedupLocked_TriggeredByMarkAndCheck(t *testing.T) {
	// acc、cleanup 用于本次流程后续判断的acc、cleanup
	acc, _, _, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// now 用于本次流程后续判断的now
	now := time.Now()
	acc.dedupMu.Lock()
	// 预填 ProcessedIDsMaxSize 条过期消息，使下一次 markAndCheckDedup 触发清理。
	for i := 0; i < ProcessedIDsMaxSize; i++ {
		acc.processed["old-"+itoa(i)] = now.Add(-2 * time.Hour)
	}
	acc.dedupMu.Unlock()

	// 构造一条新消息触发清理。msgID 由 extractMessageID 提取，这里直接用现成样本。
	decrypted := plainChatMessage(t, "trigger", "b1", "c1")
	// chat 用于本次流程后续判断的聊天
	chat := extractChatMessage(decrypted, "cid", "cookie")
	if !acc.markAndCheckDedup(decrypted, chat) {
		t.Fatal("新消息应允许处理")
	}

	acc.dedupMu.Lock()
	// remaining 用于本次流程后续判断的remaining
	remaining := len(acc.processed)
	acc.dedupMu.Unlock()
	// 过期消息应被清理，仅剩新消息 1 条（或新消息+残留，但应远小于 ProcessedIDsMaxSize）。
	if remaining >= ProcessedIDsMaxSize {
		t.Errorf("清理应大幅缩减 processed，剩 %d", remaining)
	}
}

// TestScheduleDebouncedReply_HandlerErrorLogged reply.Handle 报错仅记录日志，不影响 handler 投递。
func TestScheduleDebouncedReply_HandlerErrorLogged(t *testing.T) {
	// acc、h、store、cleanup 用于本次流程后续判断的acc、h、store、cleanup
	acc, h, store, cleanup := newAccountForTest(t)
	defer cleanup()
	defer acc.Stop()

	// 让 reply.Handle 走默认回复路径并成功发送（sender 是 acc 自身，无 conn 会失败但仅记录日志）。
	// 这里主要验证防抖回调路径在 reply 报错时仍会调用 handler.HandleChatMessage。
	// fixtureErr 写入默认回复，确保此场景确实覆盖发送器无连接的失败路径。
	if _, fixtureErr := store.DB.ExecContext(context.Background(), `INSERT INTO default_replies (cookie_id,enabled,reply_content) VALUES ('cid',1,'测试回复')`); fixtureErr != nil {
		t.Fatal(fixtureErr)
	}
	// chat 用于本次流程后续判断的聊天
	chat := ChatMessage{
		AccountID: "cid", ChatID: "chat-err", Text: "hi", ItemID: "seller-item",
		SenderUserID: "b1", CookieStr: "unb=123;",
	}
	acc.scheduleDebouncedReply(chat)
	time.Sleep(MessageDebounceDelay + 200*time.Millisecond)
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.chats) != 1 {
		t.Errorf("应投递到 handler，got %d", len(h.chats))
	}
}

// plainChatMessage 构造一条普通聊天消息（非系统卡片、contentType 非 14/26），
// 含 bizTag.messageId 以便去重提取。
// plainChatMessage 封装plain聊天消息业务协调。
func plainChatMessage(t *testing.T, text, senderUserID, chatID string) map[string]any {
	t.Helper()
	// s 用于本次流程后续判断的s
	s := `{"1":{"2":"` + chatID + `@goofish","10":{"bizTag":"{\"messageId\":\"msg-` + chatID + `\"}","reminderContent":"` + text + `","senderUserId":"` + senderUserID + `","senderNick":"买家","reminderUrl":"fleamarket://message_chat?itemId=item-` + chatID + `&peerUserId=` + senderUserID + `"}}}`
	// m 用于本次流程后续判断的m
	var m map[string]any
	if // err 用于本次流程后续判断的err
	err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return m
}

// TestExtractMessageReadEvent40103 验证紧凑和批量 40103 已读事件均能生成规范回执。
func TestExtractMessageReadEvent40103(t *testing.T) {
	// event 是单条紧凑回执的解析结果；ok 表示该输入已被识别为已读事件。
	event, ok := extractMessageReadEvent(map[string]any{
		"1": "4263141580162.PNM", "2": 2, "3": 0,
		"4": "64725235816@goofish", "5": 1, "6": 1786945729928,
	})
	if !ok || event.MessageID != "4263141580162.PNM" || event.ChatID != "64725235816" || event.ReadAt <= 0 {
		t.Fatalf("40103 event=%+v ok=%v", event, ok)
	}
	// batch 是批量编码回执的解析结果；ok 复用为该回执的事件识别结果。
	batch, ok := extractMessageReadEvent(map[string]any{
		"1": []any{"4263107993838.PNM"}, "2": 2, "3": "64725235816@goofish", "4": 1,
	})
	if !ok || batch.MessageID != "4263107993838.PNM" || batch.ChatID != "64725235816" {
		t.Fatalf("40103 batch event=%+v ok=%v", batch, ok)
	}
}
