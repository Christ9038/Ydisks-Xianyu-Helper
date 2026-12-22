package engine

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

// handoffTestAccount 以 fixture 的本地仓储和 tracker 装配账号，不创建平台客户端或连接。
func handoffTestAccount(fixture *manualTakeoverFixture) *Account {
	return &Account{CookieID: "cid", accountDependencies: accountDependencies{store: fixture.store, reply: fixture.service}, accountRuntimeComponents: accountRuntimeComponents{outgoing: outgoingMessageCoordinator{manualTakeover: fixture.tracker}, messageDispatcher: messageDispatcher{reply: fixture.service}}}
}

// TestConversationHandoffZeroTimeout 验证关闭自动检测时仍可显式接管、幂等、双会话隔离、交回无发送和较新人工标记冲突。
func TestConversationHandoffZeroTimeout(t *testing.T) {
	// fixture、account、ctx 使用隔离 SQLite、可控时钟及无网络账号。
	fixture := newManualTakeoverFixture(t, 0, "ai")
	// account、ctx 使用同一隔离本地仓储，不具备平台连接。
	account, ctx := handoffTestAccount(fixture), context.Background()
	fixture.tracker.markManual("chat", fixture.clock.now())
	// initial、err 是自动触发关闭后的真实快照。
	initial, err := account.ConversationHandoff(ctx, "chat")
	if err != nil || initial.Paused {
		t.Fatalf("自动暂停关闭结果=%+v err=%v", initial, err)
	}
	// human、err 是显式手动恢复接管，不能补造 24 小时。
	human, err := account.TransferConversation(ctx, "chat", "human", initial.Version)
	if err != nil || !human.Paused || !human.Explicit || human.ResumeAt != 0 || human.Scope != "all" {
		t.Fatalf("显式接管=%+v err=%v", human, err)
	}
	// repeated、err 验证相同目标即使重传旧版本也不延长或改写状态。
	repeated, err := account.TransferConversation(ctx, "chat", "human", initial.Version)
	if err != nil || repeated != human {
		t.Fatalf("重复操作改变状态=%+v err=%v", repeated, err)
	}
	if !fixture.service.loadManualTakeoverGate(ctx, "chat").skipAll() || fixture.service.loadManualTakeoverGate(ctx, "other").skipAll() {
		t.Fatal("显式门禁范围错误")
	}
	fixture.tracker.markManual("chat", fixture.clock.now())
	// conflict 是旧快照交回较新人工介入时必须返回的冲突。
	if _, conflict := account.TransferConversation(ctx, "chat", "ai", human.Version); !errors.Is(conflict, ErrHandoffConflict) {
		t.Fatalf("旧请求恢复新接管=%v", conflict)
	}
	// current、err 是较新人工介入版本；只有新版本可交回。
	current, err := account.ConversationHandoff(ctx, "chat")
	if err != nil {
		t.Fatal(err)
	}
	// resumed、err 是本会话解除人工门禁的结果。
	resumed, err := account.TransferConversation(ctx, "chat", "ai", current.Version)
	if err != nil || resumed.Paused {
		t.Fatalf("交回=%+v err=%v", resumed, err)
	}
	if len(fixture.delivery.messages) != 0 {
		t.Fatal("状态切换不应发送消息")
	}
}

// TestConversationHandoffExpiryAndAccountIsolation 验证沿用现有分钟数、到期与相同会话键的账号隔离。
func TestConversationHandoffExpiryAndAccountIsolation(t *testing.T) {
	// first、second 的账号 tracker 相互独立，即使 chatID 相同也不能共用状态。
	first, second := newManualTakeoverFixture(t, 10, "ai"), newManualTakeoverFixture(t, 10, "ai")
	// account、other、ctx 是两个无网络运行时及本地请求上下文。
	account, other, ctx := handoffTestAccount(first), handoffTestAccount(second), context.Background()
	// initial、err 是第一账号的初始版本。
	initial, err := account.ConversationHandoff(ctx, "same-chat")
	if err != nil {
		t.Fatal(err)
	}
	// human、err 是沿用十分钟窗口的显式接管。
	human, err := account.TransferConversation(ctx, "same-chat", "human", initial.Version)
	if err != nil || human.ResumeAt != first.clock.now().Add(10*time.Minute).Unix() {
		t.Fatalf("截止时间=%+v err=%v", human, err)
	}
	// isolated、err 必须仍未暂停。
	isolated, err := other.ConversationHandoff(ctx, "same-chat")
	if err != nil || isolated.Paused {
		t.Fatalf("跨账号泄漏=%+v err=%v", isolated, err)
	}
	first.clock.advance(10 * time.Minute)
	if first.tracker.isPaused("same-chat", 10*time.Minute) {
		t.Fatal("到期后门禁仍阻止自动回复")
	}
	// expired、err 验证截止后同一 tracker 自然恢复。
	expired, err := account.ConversationHandoff(ctx, "same-chat")
	if err != nil || expired.Paused {
		t.Fatalf("到期未恢复=%+v err=%v", expired, err)
	}
}

// TestConversationHandoffBoundedVersions 验证代际单调、有界清理不丢失活动接管以及容量耗尽时拒绝而非提前恢复。
func TestConversationHandoffBoundedVersions(t *testing.T) {
	// fixture、account、ctx 是零时长的手动恢复模式与隔离账号。
	fixture := newManualTakeoverFixture(t, 0, "ai")
	// account、ctx 不启动网络任务。
	account, ctx := handoffTestAccount(fixture), context.Background()
	fixture.tracker.handoffVersions["same"] = time.Now().Add(time.Hour).UnixNano()
	// previous 是人为设在未来的旧版本，后续递增不能倒退。
	previous := fixture.tracker.handoffVersions["same"]
	fixture.tracker.advanceHandoffLocked("same")
	if fixture.tracker.handoffVersions["same"] <= previous {
		t.Fatal("版本倒退")
	}
	// index 为本地容量边界夹具，不产生任何平台请求。
	for index := 0; index < maxManualMarkedChats; index++ {
		fixture.tracker.handoffVersions[strconv.Itoa(index)] = int64(index + 1)
	}
	fixture.tracker.explicitHandoffs["0"] = time.Time{}
	fixture.tracker.advanceHandoffLocked("new")
	// active 验证容量淘汰不影响既有显式接管。
	if _, active := fixture.tracker.explicitHandoffs["0"]; !active {
		t.Fatal("容量清理提前恢复活动接管")
	}
	// index 先写入已经过期的显式记录，验证新操作可以主动回收它们。
	for index := 0; index < maxManualMarkedChats/2; index++ {
		fixture.tracker.explicitHandoffs[strconv.Itoa(index)] = fixture.clock.now().Add(-time.Second)
	}
	// err 是回收过期记录后新增显式接管的结果。
	if _, err := account.TransferConversation(ctx, "fresh", "human", "0"); err != nil {
		t.Fatal(err)
	}
	// index 改写为无期限记录，满载必须拒绝新操作而不是淘汰人工接管。
	for index := 0; index < maxManualMarkedChats/2; index++ {
		fixture.tracker.explicitHandoffs[strconv.Itoa(index)] = time.Time{}
	}
	// err 是容量满载的明确拒绝，不得恢复任何活动会话。
	if _, err := account.TransferConversation(ctx, "overflow", "human", "0"); !errors.Is(err, ErrHandoffCapacity) {
		t.Fatalf("容量失败=%v", err)
	}
	// canceled、cancel 验证已取消的本地读取不改变任何运行时状态。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	// err 保留已取消读取的错误而不伪造状态。
	if _, err := account.ConversationHandoff(canceled, "fresh"); err == nil {
		t.Fatal("取消读取未失败")
	}
	// err 表示取消后的动作不能触及内存门禁。
	if _, err := account.TransferConversation(canceled, "fresh", "ai", "0"); err == nil {
		t.Fatal("取消切换未失败")
	}
}

// TestConversationHandoffCancelsPendingWithoutReplay 验证显式接管顶替未提交轮次，交回后旧生成仍不能提交或补发。
func TestConversationHandoffCancelsPendingWithoutReplay(t *testing.T) {
	// fixture 使用已启用的自动策略，账号只装配内存取消和本地仓储。
	fixture := newManualTakeoverFixture(t, 10, "all")
	// account、ctx 是无网络账号与本地上下文。
	account, ctx := handoffTestAccount(fixture), context.Background()
	fixture.service.enqueueIncoming(ChatMessage{ChatID: "chat", Text: "测试消息"})
	// turn、parts、err 是已开始但尚未提交的回复轮次。
	turn, parts, err := fixture.service.turns.begin(ctx, "chat")
	if err != nil || turn == nil || len(parts) != 1 {
		t.Fatalf("轮次未建立 err=%v", err)
	}
	defer turn.finish()
	// human、err 在同一 tracker 建立门禁并取消此轮。
	human, err := account.TransferConversation(ctx, "chat", "human", "0")
	if err != nil || !turn.Superseded() {
		t.Fatalf("未取消旧轮次 err=%v", err)
	}
	// resumeErr 是只清除本会话门禁的结果，不能恢复旧轮次。
	if _, resumeErr := account.TransferConversation(ctx, "chat", "ai", human.Version); resumeErr != nil {
		t.Fatal(resumeErr)
	}
	// committed 即使交回后也不得让旧轮次恢复提交资格。
	if _, committed := turn.Commit(ctx, false); committed {
		t.Fatal("交回恢复了旧轮次")
	}
	// err 是交回后尝试消费空等待队列的结果，不应产生任何消息。
	if err := fixture.service.HandleBatch(ctx, "chat"); err != nil {
		t.Fatal(err)
	}
	if len(fixture.delivery.messages) != 0 {
		t.Fatal("接管和交回不得发送或重放")
	}
}

// TestConversationHandoffsBatchMatchesSingleReads 验证批量读取与逐条读取结果一致、保持输入顺序，且读取失败时整体返回错误。
func TestConversationHandoffsBatchMatchesSingleReads(t *testing.T) {
	// fixture、account、ctx 使用隔离 SQLite、可控时钟及无网络账号。
	fixture := newManualTakeoverFixture(t, 5, "ai")
	// account 是无网络的测试账号。
	account := handoffTestAccount(fixture)
	// ctx 是本地读取上下文。
	ctx := context.Background()
	fixture.tracker.markManual("paused", fixture.clock.now())
	// chatIDs 混合已人工标记与未标记的会话。
	chatIDs := []string{"fresh", "paused", "other"}
	// batch、err 是一次批量读取结果。
	batch, err := account.ConversationHandoffs(ctx, chatIDs)
	if err != nil || len(batch) != len(chatIDs) {
		t.Fatalf("批量读取=%+v err=%v", batch, err)
	}
	// index、chatID 是批内位置及会话标识。
	for index, chatID := range chatIDs {
		// single、singleErr 是同一会话的逐条读取结果。
		single, singleErr := account.ConversationHandoff(ctx, chatID)
		if singleErr != nil || single != batch[index] {
			t.Fatalf("会话 %s 批量=%+v 单条=%+v err=%v", chatID, batch[index], single, singleErr)
		}
	}
	if batch[0].Paused || !batch[1].Paused || batch[2].Paused {
		t.Fatalf("暂停状态错误=%+v", batch)
	}
	// canceled 是已取消的上下文，配置读取必须失败且不返回部分结果。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	// partial 是取消后不应返回的部分结果。
	// readErr 是配置读取失败错误。
	if partial, readErr := account.ConversationHandoffs(canceled, chatIDs); readErr == nil || partial != nil {
		t.Fatalf("取消后应整体失败：%+v err=%v", partial, readErr)
	}
}
