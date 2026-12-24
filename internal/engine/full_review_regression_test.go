package engine

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestUnsafeOfferedPriceUnderstandsAmountMeaning 验证成交价、优惠幅度、运费与拒绝用语分别按各自含义核对底价。
func TestUnsafeOfferedPriceUnderstandsAmountMeaning(t *testing.T) {
	// cases 以标价 100、底价 80 核对正文；unsafe 表示是否越界。
	cases := map[string]bool{
		"90元给你": false, "50元给你": true, "¥50 可以": true, "50给你": true,
		"可以优惠5元": false, "优惠30元": true, "优惠到90元": false, "优惠到50元": true,
		"运费10元": false, "50元卖不了": false, "有3件库存": false,
		"最少90元": false, "至少50元": true, "50元真的不能再低了": true, "50元不能卖": false, "50元不能，抱歉": false,
		"连运费50元给你": true, "含运费50元给你": true, "含运费10元": false,
		"90元可以，今晚8:30给你发货": false, "明天8点30给您": false, "价格：50给你": true,
		"90元可以，给您免运费10元": false, "90元，不包邮费10元": false, "90元，不含运费10元": false,
		"免运费50元给你": true, "免运费90元给你": false, "不包邮费50元给你": true,
		"不能再便宜了最少90元": false, "不能再优惠了至少90元": false, "不能再降了最少50元": true,
		"买2给你包邮": false, "拍2给您一起发": false,
		"低于60元不卖哦": true, "少于60元不行": true, "不到60元不卖": true, "低于90元不卖": false, "60元不卖哦": false,
		"拍8.8给你包邮": true, "买6.6给您发货": true, "那你拍5给你哈": true, "拍5给你啦": true, "买5给你、马上发": true,
		"你诚心买50给你": true, "今天拍50给你": true, "买2给你优惠": false, "买5给你": true,
		"可以给您优惠至少5元": false, "便宜最少30元": true, "优惠不少于5元": false,
	}
	// reply、unsafe 是当前正文与期望结论。
	for reply, unsafe := range cases {
		// offered、got 是折算成交价与越界结论。
		if offered, got := unsafeOfferedPrice(reply, 100, 80); got != unsafe {
			t.Fatalf("%s: offered=%v unsafe=%v", reply, offered, got)
		}
	}
	// got 表示标价未知时的结论；没有依据时任何报价都必须拦截。
	if _, got := unsafeOfferedPrice("90元给你", 0, 0); !got {
		t.Fatal("标价未知时报价应拦截")
	}
	// message、want 是买家消息与是否属于议价。
	for message, want := range map[string]bool{"80卖吗": true, "50行不行": true, "有42码吗": false, "买2件": false} {
		if isBargainMessageText(message) != want {
			t.Fatalf("%s: want %v", message, want)
		}
	}
}

// TestRejectedOutgoingRestoresManualTakeover 验证平台明确拒绝网页人工消息后恢复原标记，且随后的同文人工回显仍判为人工。
func TestRejectedOutgoingRestoresManualTakeover(t *testing.T) {
	// tracker、clock 是人工介入跟踪器及其模拟时钟。
	tracker, clock := newTestManualTakeover()
	// coordinator 只装配跟踪器，账号缺省时不触发取消待回复。
	coordinator := &outgoingMessageCoordinator{manualTakeover: tracker}
	// ctx 是没有自动发送标记的人工发送上下文。
	ctx := context.Background()
	// mark 是第一次人工发送的标记。
	mark := coordinator.noteOutgoing(ctx, "chat", "text", "你好")
	if !tracker.isPaused("chat", time.Minute) {
		t.Fatal("人工发送后应暂停自动回复")
	}
	coordinator.rollbackOutgoing(ctx, "chat", "text", "你好", mark)
	if tracker.isPaused("chat", time.Minute) || !tracker.observeOwnEcho(OutgoingChatMessage{ChatID: "chat", Text: "你好", MessageKey: "m1"}, clock.now()) {
		t.Fatal("被拒绝的发送应完整撤销")
	}
	// stale 是更早的人工标记；撤销它不得影响回显产生的新标记。
	stale := manualMark{at: clock.now().Add(-time.Second)}
	tracker.restoreManual("chat", stale)
	if !tracker.isPaused("chat", time.Minute) {
		t.Fatal("撤销旧标记不能清除更新的人工介入")
	}
}

// TestOutgoingSettleKeepsPendingReplyUntilSent 验证登记人工发送不取消待回复，只有发送被接受或结果不确定后才取消，自动发送从不取消。
func TestOutgoingSettleKeepsPendingReplyUntilSent(t *testing.T) {
	// account 只装配分发器与回复轮次协调器，不启动回复任务。
	account := &Account{}
	account.messageDispatcher.reply = &ReplyService{}
	// turns 是被测会话的回复轮次协调器。
	turns := &account.messageDispatcher.reply.turns
	turns.enqueue(ChatMessage{ChatID: "chat", Text: "旧问题"})
	// turn 是人工发送前正在生成的回复轮次。
	turn, _, beginErr := turns.begin(context.Background(), "chat")
	if beginErr != nil {
		t.Fatal(beginErr)
	}
	// due 是原计时的到期时刻。
	due := time.Now().Add(time.Hour)
	account.debounceTimers = map[string]*debounceEntry{"chat": {due: due}}
	// tracker 是人工介入跟踪器。
	tracker, _ := newTestManualTakeover()
	// coordinator 绑定账号与跟踪器。
	coordinator := &outgoingMessageCoordinator{account: account, manualTakeover: tracker}
	// ctx 是人工发送上下文。
	ctx := context.Background()
	// mark 是被平台拒绝的人工发送标记。
	mark := coordinator.noteOutgoing(ctx, "chat", "text", "你好")
	if _, committed := turn.Commit(ctx, false); committed || len(account.debounceTimers) != 0 { // committed 表示旧生成是否仍能发送。
		t.Fatal("人工消息写入前必须先挂起自动回复")
	}
	turn.finish()
	// late 是人工发送期间才开始的轮次，只含旧问题，不得提交。
	late, _, lateErr := turns.begin(ctx, "chat")
	if lateErr != nil {
		t.Fatal(lateErr)
	}
	if _, committed := late.Commit(ctx, false); committed { // committed 表示发送期间的轮次是否抢答。
		t.Fatal("人工发送期间不得提交旧问题的回复")
	}
	late.finish()
	coordinator.settleOutgoing(WithAutomaticReply(ctx), "chat", mark)
	coordinator.rollbackOutgoing(ctx, "chat", "text", "你好", mark)
	if entry := account.debounceTimers["chat"]; entry == nil || !entry.due.Equal(due) || entry.lastMsg.Text != "旧问题" { // entry 是恢复后的计时。
		t.Fatal("未送达的人工消息应按剩余时长恢复待回复")
	}
	// segmented 是已开始分段发送的 Agent 轮次。
	segmented, _, segmentedErr := turns.begin(ctx, "chat")
	if segmentedErr != nil {
		t.Fatal(segmentedErr)
	}
	if _, committed := segmented.Commit(ctx, true); !committed { // committed 表示恢复后可以正常回复。
		t.Fatal("恢复后应允许提交")
	}
	mark = coordinator.noteOutgoing(ctx, "chat", "text", "你好")
	if segmented.Superseded() {
		t.Fatal("发送结果未知前不得截断分段回复")
	}
	coordinator.rollbackOutgoing(ctx, "chat", "text", "你好", mark)
	mark = coordinator.noteOutgoing(ctx, "chat", "text", "你好")
	turns.enqueue(ChatMessage{ChatID: "other", Text: "其他会话"})
	coordinator.settleOutgoing(ctx, "chat", mark)
	if !segmented.Superseded() {
		t.Fatal("人工消息送达后应停止分段回复")
	}
	segmented.finish()
	turns.discardThrough("other", turns.seq)
	turns.enqueue(ChatMessage{ChatID: "chat", Text: "旧问题"})
	mark = coordinator.noteOutgoing(ctx, "chat", "text", "你好")
	turns.enqueue(ChatMessage{ChatID: "chat", Text: "新问题"})
	coordinator.settleOutgoing(ctx, "chat", mark)
	// latest、pending 是送达后仍等待回复的最新消息及其是否存在。
	latest, pending := turns.release("chat")
	if state := turns.chats["chat"]; !pending || latest.Text != "新问题" || len(state.pending) != 1 { // state 是会话合并状态。
		t.Fatalf("只应取消人工消息之前的问题: latest=%q pending=%v", latest.Text, pending)
	}
	turns.discardThrough("chat", turns.seq)
	turns.discardThrough("chat", turns.seq)
	if len(turns.chats) != 0 {
		t.Fatal("没有等待消息的会话应释放")
	}
	account.resumePendingReply("chat", nil)
	if account.debounceTimers["chat"] != nil {
		t.Fatal("没有等待消息时不应重新计时")
	}
}

// failingPersistHandler 在前 failures 次落库时返回错误。
type failingPersistHandler struct {
	Handler
	// failures 是剩余失败次数。
	failures int
	// calls 是落库调用次数。
	calls int
}

// HandleChatMessage 按预置次数失败后成功。
func (h *failingPersistHandler) HandleChatMessage(context.Context, ChatMessage) error {
	h.calls++
	if h.calls <= h.failures {
		return errors.New("database locked")
	}
	return nil
}

// TestPersistIncomingRetriesAndStopsOnCancel 验证买家消息落库失败会有限重试，取消后立即返回最近错误。
func TestPersistIncomingRetriesAndStopsOnCancel(t *testing.T) {
	// dispatcher 只使用重试逻辑。
	dispatcher := &messageDispatcher{}
	// handler 首次失败、第二次成功。
	handler := &failingPersistHandler{failures: 1}
	// err 是最终落库结果。
	if err := dispatcher.persistIncoming(context.Background(), handler, ChatMessage{}); err != nil || handler.calls != 2 {
		t.Fatalf("err=%v calls=%d", err, handler.calls)
	}
	// ctx 是已取消的账号上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// blocked 始终失败。
	blocked := &failingPersistHandler{failures: 9}
	// err 是取消后的落库结果。
	if err := dispatcher.persistIncoming(ctx, blocked, ChatMessage{}); err == nil || blocked.calls != 1 {
		t.Fatalf("err=%v calls=%d", err, blocked.calls)
	}
}

// TestWaitAccountStatusRetriesTransientDatabaseFailure 验证读库故障不会被当成账号停用，只在恢复或取消后返回。
func TestWaitAccountStatusRetriesTransientDatabaseFailure(t *testing.T) {
	// store、cleanup 是隔离数据库及清理函数。
	store, cleanup := newReplyStore(t)
	defer cleanup()
	// ctx 在第三次退避时取消。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// attempts 是退避次数。
	attempts := 0
	// account 使用零等待退避。
	account := New(Config{CookieID: "missing", Store: store})
	account.dialRetryDelayFn = func(failures int) time.Duration { // failures 是连续失败次数。
		attempts = failures
		if failures == 3 {
			cancel()
		}
		return 0
	}
	// coordinator 是待测连接协调器。
	coordinator := &connectionCoordinator{account: account}
	// enabled、err 是账号不存在时的结论：视为停用而不是故障。
	if enabled, err := coordinator.waitAccountStatus(ctx); err != nil || enabled {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}
	// closeErr 是关闭数据库以制造读取故障时的错误。
	if closeErr := store.DB.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	// err 必须是取消错误，不能返回“已停用”。
	if _, err := coordinator.waitAccountStatus(ctx); !errors.Is(err, context.Canceled) || attempts != 3 {
		t.Fatalf("err=%v attempts=%d", err, attempts)
	}
}
