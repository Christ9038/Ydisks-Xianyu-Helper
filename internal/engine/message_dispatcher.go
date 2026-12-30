package engine

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/logging"
	"xianyu-go/internal/xianyu/mtop"
)

// messageDispatcher 负责 WebSocket 消息的事实解析、去重、防抖、出站回显观察和并发投递。
// 各锁只保护本组件字段；持锁时不执行 handler、回复服务或数据库 I/O。
// messageDispatcher 用于本次流程后续判断的消息Dispatcher
type messageDispatcher struct {
	// dedupMu 保护 processed 去重时间表。
	dedupMu sync.Mutex
	// processed 保存最近已处理消息的稳定 ID 和时间。
	processed map[string]time.Time
	// debounceMu 保护 debounceTimers 防抖定时器表。
	debounceMu sync.Mutex
	// debounceTimers 保存每个聊天会话当前的防抖句柄。
	debounceTimers map[string]*debounceEntry
	// sem 限制同时执行的消息处理任务数量。
	sem chan struct{}
	// chatQueue 限制并发槽位满时排队等待的普通聊天消息数量；系统事件不占用、永不丢弃。
	chatQueue chan struct{}
	// cookieID 是消息所属账号标识。
	cookieID string
	// currentCookie 返回当前账号 Cookie 快照，不在本组件中持有凭证。
	currentCookie func() string
	// currentHandler 返回最新的系统事件和聊天旁路处理器。
	currentHandler func() Handler
	// observeOutgoing 将账号自身回显交给账号级发送确认器；回调不得执行不可控外部 I/O。
	observeOutgoing func(OutgoingChatMessage)
	// reply 负责自动回复链，可能为空。
	reply *ReplyService
	// manualTakeover 是账号级人工介入跟踪器，判定自身回显是否为人工发送；为空时不识别人工介入。
	manualTakeover *manualTakeoverTracker
	// logger 记录消息分发和防抖错误。
	logger *slog.Logger
	// beginTask 登记账号生命周期任务，并返回该任务唯一的释放函数。
	beginTask func() (context.Context, func(), bool)
	// recordMessage 更新账号最近收消息时间。
	recordMessage func(time.Time)
	// arrivals 是本账号消息到达序号计数器，在接收 goroutine 上递增。
	arrivals atomic.Uint64
}

// chatPersistRetryDelays 是买家消息落库失败后的重试间隔；全部失败后撤销去重标记，允许平台重推时重新处理。
var chatPersistRetryDelays = []time.Duration{200 * time.Millisecond, time.Second}

// messageArrival 保存一条消息在接收 goroutine 上固定的到达顺序，不受后续并发排队影响。
type messageArrival struct {
	// sequence 是账号内递增的到达序号。
	sequence uint64
	// observedAt 是到达时的 Unix 毫秒时间。
	observedAt int64
}

// nextArrival 为一条刚收到的消息分配到达序号与时间；可并发调用。
func (d *messageDispatcher) nextArrival() messageArrival {
	return messageArrival{sequence: d.arrivals.Add(1), observedAt: time.Now().UTC().UnixMilli()}
}

// MessageQueueLimit 是并发槽位满时最多排队等待的普通聊天消息数；超出后才丢弃并告警。
const MessageQueueLimit = 1000

// messageDispatcherConfig 描述消息分发组件所需的窄依赖。
type messageDispatcherConfig struct {
	// CookieID 是消息所属账号标识。
	CookieID string
	// CurrentCookie 返回当前 Cookie 快照。
	CurrentCookie func() string
	// CurrentHandler 返回最新的系统事件和聊天旁路处理器。
	CurrentHandler func() Handler
	// ObserveOutgoing 接收账号自身 WebSocket 回显，供自动化发送确认使用。
	ObserveOutgoing func(OutgoingChatMessage)
	// Reply 是自动回复服务。
	Reply *ReplyService
	// ManualTakeover 是账号级人工介入跟踪器；为空时自身回显只用于发送确认和落库。
	ManualTakeover *manualTakeoverTracker
	// Logger 记录分发过程中的错误和诊断信息。
	Logger *slog.Logger
	// BeginTask 登记账号生命周期任务，并返回该任务唯一的释放函数。
	BeginTask func() (context.Context, func(), bool)
	// RecordMessage 更新最近收到消息时间。
	RecordMessage func(time.Time)
}

// newMessageDispatcher 构造消息分发组件并初始化其有界状态。
func newMessageDispatcher(config messageDispatcherConfig) messageDispatcher {
	// logger 用于本次流程后续判断的logger
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	// currentCookie 用于本次流程后续判断的current登录凭证
	currentCookie := config.CurrentCookie
	if currentCookie == nil {
		currentCookie = func() string { return "" }
	}
	// beginTask 用于本次流程后续判断的begin任务
	beginTask := config.BeginTask
	if beginTask == nil {
		// 缺少生命周期登记器时使用受限同步兼容预算，测试构造不能产生长期游离任务。
		beginTask = func() (context.Context, func(), bool) {
			// fallbackCtx 是没有账号 owner 时仅供一次消息分发使用的有限 Context。
			fallbackCtx, fallbackCancel := context.WithTimeout(context.Background(), bootstrapTaskTimeout)
			return fallbackCtx, fallbackCancel, true
		}
	}
	// recordMessage 用于本次流程后续判断的record消息
	recordMessage := config.RecordMessage
	if recordMessage == nil {
		recordMessage = func(time.Time) {}
	}
	// currentHandler 用于本次流程后续判断的currentHandler
	currentHandler := config.CurrentHandler
	if currentHandler == nil {
		currentHandler = func() Handler { return nil }
	}
	// observeOutgoing 保存账号级自身回显观察回调；未注入时保持旧版仅过滤回显语义。
	observeOutgoing := config.ObserveOutgoing
	if observeOutgoing == nil {
		observeOutgoing = func(OutgoingChatMessage) {}
	}
	return messageDispatcher{
		processed:       make(map[string]time.Time),
		debounceTimers:  make(map[string]*debounceEntry),
		sem:             make(chan struct{}, MessageSemaphoreSize),
		chatQueue:       make(chan struct{}, MessageQueueLimit),
		cookieID:        config.CookieID,
		currentCookie:   currentCookie,
		currentHandler:  currentHandler,
		observeOutgoing: observeOutgoing,
		reply:           config.Reply,
		manualTakeover:  config.ManualTakeover,
		logger:          logger,
		beginTask:       beginTask,
		recordMessage:   recordMessage,
	}
}

// dispatch 接收一条解密消息并安排系统事件或聊天消息处理。
func (d *messageDispatcher) dispatch(decrypted map[string]any) {
	// ctx、finish、ok 分别是当前消息任务的上下文、释放函数与生命周期接纳结果。
	ctx, finish, ok := d.beginTask()
	if !ok {
		return
	}
	d.recordMessage(time.Now())
	// arrival 必须在接收 goroutine 上固定，后台任务抢占处理槽位的先后不代表买家发送顺序。
	arrival := d.nextArrival()
	// dispatch 运行在 WebSocket 接收 goroutine 上，必须立即返回：等待处理槽位放到
	// 后台 goroutine 里，避免订单事件排队时卡住 ACK、踢下线识别和后续收包。
	// 系统业务事件不能丢弃，始终排队等待槽位；普通聊天最多排队 MessageQueueLimit 条，
	// 超出时才丢弃并告警，避免聊天洪峰无限堆积。
	// isSystemEvent 表示本条消息是否为订单等系统业务事件。
	isSystemEvent := automation.ExtractTaskFromWS(d.cookieID, d.currentCookie(), decrypted) != nil
	if !isSystemEvent {
		select {
		case d.chatQueue <- struct{}{}:
		default:
			finish()
			d.logger.Warn("消息处理排队已满，丢弃聊天消息", "concurrency", MessageSemaphoreSize, "queue", MessageQueueLimit)
			return
		}
	}
	go func() {
		defer finish()
		select {
		case d.sem <- struct{}{}:
		case <-ctx.Done():
			if !isSystemEvent {
				<-d.chatQueue
			}
			return
		}
		if !isSystemEvent {
			<-d.chatQueue
		}
		defer func() { <-d.sem }()
		d.handleArrivedMessage(ctx, decrypted, arrival)
	}()
}

// handleMessage 分类并投递消息，供 Account facade 和测试调用。
func (d *messageDispatcher) handleMessage(decrypted map[string]any) {
	// ctx、finish、accepted 分别是同步分发任务的上下文、释放函数及生命周期接纳结果。
	ctx, finish, accepted := d.beginTask()
	if !accepted {
		return
	}
	defer finish()
	d.handleMessageContext(ctx, decrypted)
}

// handleMessageContext 为同步调用方分配到达顺序后处理一条消息。
func (d *messageDispatcher) handleMessageContext(ctx context.Context, decrypted map[string]any) {
	d.handleArrivedMessage(ctx, decrypted, d.nextArrival())
}

// handleArrivedMessage 将系统事件和聊天消息分别交给对应业务链；arrival 是接收时固定的到达顺序。
func (d *messageDispatcher) handleArrivedMessage(ctx context.Context, decrypted map[string]any, arrival messageArrival) {
	// 每条消息的处理链都带账号标识，系统事件分支再补充订单与触发类型，聊天分支由回复链补充 chat_id。
	ctx = logging.With(ctx, slog.String("account", d.cookieID))
	ctx = mtop.WithAccountScope(ctx, d.cookieID)
	// observedAt 在分类和防抖之前固定消息的本地接纳顺序，后续数据库写入延迟不会改变它与删除动作的先后关系。
	observedAt := arrival.observedAt
	// receipt、ok 保存解析出的平台已读回执及是否命中已读事件格式。
	if receipt, ok := extractMessageReadEvent(decrypted); ok {
		receipt.AccountID = d.cookieID
		// handler 保存当前可选处理器；旧集成不实现回执端口时保持兼容。
		if handler := d.currentHandler(); handler != nil {
			// reader 是可消费已读回执的可选端口；supported 表示当前集成实现了该端口。
			if reader, supported := handler.(MessageReadHandler); supported {
				// err 保存回执持久化错误；失败不应中断 WebSocket 接收循环。
				if err := reader.HandleMessageRead(ctx, receipt); err != nil {
					d.logger.WarnContext(ctx, "处理聊天已读回执失败", "err", err, "message_id", receipt.MessageID)
				}
			}
		}
		return
	}
	// 系统卡片和平台通知优先进入自动化中心，永远不进入 AI 回复范围。
	if task := automation.ExtractTaskFromWS(d.cookieID, d.currentCookie(), decrypted); task != nil {
		task.ObservedAt = observedAt
		ctx = logging.With(ctx, slog.String("order_id", task.OrderID), slog.String("trigger", task.TriggerType))
		if // handler 用于本次流程后续判断的handler
		handler := d.currentHandler(); handler != nil {
			if // err 用于本次流程后续判断的err
			err := handler.HandleSystemEvent(ctx, *task); err != nil {
				d.logger.ErrorContext(ctx, "处理系统自动化事件失败", "err", err)
			}
		}
		return
	}
	// notice、suspected 保存疑似买家评价卡片的诊断摘要；只输出日志，后续仍按原有聊天分流处理，不改变任何自动化判断。
	if notice, suspected := automation.DetectUnrecognizedReviewNotice(decrypted); suspected {
		d.logger.InfoContext(ctx, "收到疑似评价卡片但未识别为买家评价，未触发评价赠品",
			"chat_id", notice.ChatID, "order_id", notice.OrderID, "content_type", notice.ContentType,
			"reason", notice.Reason, "update_key_shape", notice.KeyShape)
	}
	// ownEcho 保存当前账号从官方客户端发出后回显的消息；它必须实时落库，但绝不能进入自动回复防抖链。
	if ownEcho := extractOwnWebSocketEcho(decrypted, d.cookieID, d.currentCookie()); ownEcho != nil {
		ownEcho.ObservedAt = observedAt
		// observeOutgoing 先于业务旁路执行，确保等待中的自动化发送不受数据库写入延迟影响。
		d.observeOutgoing(*ownEcho)
		// 未被本系统出站登记消费的新鲜自身回显来自官方客户端的人工发送，会话进入人工介入暂停窗口；判定只读写内存。
		if d.manualTakeover.observeOwnEcho(*ownEcho, MessageCreatedAt(decrypted)) {
			d.logger.InfoContext(ctx, "检测到人工回复，会话进入人工介入暂停窗口", "chat_id", ownEcho.ChatID)
			// 人工已经回答：取消尚未开始的合并等待，并顶替正在生成但未提交的 AI/Agent 回复。
			d.cancelPendingReply(ownEcho.ChatID)
		}
		// handler 保存当前可选业务处理器；旧集成未实现出站观察能力时保持原有仅过滤语义。
		if handler := d.currentHandler(); handler != nil {
			// observer、supported 保存出站观察接口及其实现判断，避免扩大基础 Handler 的必选职责。
			if observer, supported := handler.(outgoingChatHandler); supported {
				// err 保存自身回显持久化或实时发布失败；失败不应影响 WebSocket 接收循环或误触发自动回复。
				if err := observer.HandleOutgoingChatMessage(ctx, *ownEcho); err != nil {
					d.logger.WarnContext(ctx, "处理官方客户端出站消息回显失败", "err", err, "chat_id", ownEcho.ChatID)
				}
			}
		}
		return
	}

	// chat 用于本次流程后续判断的聊天
	chat := extractChatMessage(decrypted, d.cookieID, d.currentCookie())
	if chat != nil && chat.Text != "" {
		chat.ObservedAt = observedAt
		chat.arrival = arrival.sequence
		if !d.markAndCheckDedup(decrypted, chat) {
			return
		}
		if !d.receiveChat(ctx, *chat) {
			// 消息没有落库成功：撤销去重标记，平台重推同一消息时仍能补录，而不是被静默跳过。
			d.forgetDedup(dedupMessageID(decrypted, chat))
		}
		return
	}
	// notice 是只需要在聊天页显示的平台通知；不登记去重和回复批次，落库按平台消息 ID 幂等。
	if notice := extractSystemNotice(decrypted, d.cookieID, d.currentCookie()); notice != nil {
		notice.ObservedAt = observedAt
		// recorder、supported 是可选展示端口及当前处理器是否实现。
		if recorder, supported := d.currentHandler().(SystemNoticeHandler); supported {
			// err 是写入失败原因；失败后仍可由历史同步补齐，不影响消息循环。
			if err := recorder.HandleSystemNotice(ctx, *notice); err != nil {
				d.logger.WarnContext(ctx, "保存平台通知失败", "err", err, "chat_id", notice.ChatID)
			}
		}
	}
}

// forgetDedup 删除一条去重记录；仅用于业务处理确定失败的消息。
func (d *messageDispatcher) forgetDedup(messageID string) {
	d.dedupMu.Lock()
	defer d.dedupMu.Unlock()
	delete(d.processed, messageID)
}

// persistIncoming 调用业务处理器落库并通知，失败时按 chatPersistRetryDelays 有限重试；落库按消息标识幂等，重试不会重复通知。
func (d *messageDispatcher) persistIncoming(ctx context.Context, handler Handler, chat ChatMessage) error {
	// err 保存最近一次处理失败原因。
	err := handler.HandleChatMessage(ctx, chat)
	// delay 是当前重试前的等待时长。
	for _, delay := range chatPersistRetryDelays {
		if err == nil {
			return nil
		}
		// sleepErr 表示账号停止等原因取消了重试等待。
		if sleepErr := sleepCtx(ctx, delay); sleepErr != nil {
			return err
		}
		err = handler.HandleChatMessage(ctx, chat)
	}
	return err
}

// dedupMessageID 返回消息的稳定去重标识；平台未提供消息 ID 时由会话、正文和创建时间组成。
func dedupMessageID(decrypted map[string]any, chat *ChatMessage) string {
	// msgID 用于本次流程后续判断的msgID
	msgID := extractMessageID(decrypted)
	if msgID == "" {
		// 备用标识：chat_id + text + create_time。
		createTime := "0"
		if // m1、ok 用于本次流程后续判断的m1、ok
		m1, ok := decrypted["1"].(map[string]any); ok {
			if // t、ok 用于本次流程后续判断的t、ok
			t, ok := m1["5"]; ok {
				createTime = toString(t)
			}
		}
		msgID = chat.ChatID + "_" + chat.Text + "_" + createTime
	}
	return msgID
}

// markAndCheckDedup 提取消息 ID，检查有效期内是否已经处理。
func (d *messageDispatcher) markAndCheckDedup(decrypted map[string]any, chat *ChatMessage) bool {
	// msgID 是本条消息的稳定去重标识。
	msgID := dedupMessageID(decrypted, chat)
	d.dedupMu.Lock()
	defer d.dedupMu.Unlock()
	// now 用于本次流程后续判断的now
	now := time.Now()
	if // last、ok 用于本次流程后续判断的last、ok
	last, ok := d.processed[msgID]; ok {
		if now.Sub(last) < MessageExpireTime {
			d.logger.Debug("消息已处理过，跳过", "msg_id", truncID(msgID))
			return false
		}
	}
	d.processed[msgID] = now
	if len(d.processed) > ProcessedIDsMaxSize {
		d.cleanupDedupLocked(now)
	}
	return true
}

// cleanupDedupLocked 清理过期去重记录，并在仍超限时删除最旧的一半。
func (d *messageDispatcher) cleanupDedupLocked(now time.Time) {
	// id、timestamp 表示当前遍历过程中的id、timestamp
	for id, timestamp := range d.processed {
		if now.Sub(timestamp) > MessageExpireTime {
			delete(d.processed, id)
		}
	}
	if len(d.processed) <= ProcessedIDsMaxSize {
		return
	}
	// entry 是按时间排序的去重记录临时项。
	type entry struct {
		id string
		at time.Time
	}
	// entries 用于本次流程后续判断的entries
	entries := make([]entry, 0, len(d.processed))
	// id、timestamp 表示当前遍历过程中的id、timestamp
	for id, timestamp := range d.processed {
		entries = append(entries, entry{id: id, at: timestamp})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].at.Before(entries[j].at) })
	// remove 用于本次流程后续判断的remove
	remove := len(entries) / 2
	for // i 用于本次流程后续判断的i
	i := 0; i < remove; i++ {
		delete(d.processed, entries[i].id)
	}
}

// scheduleDebouncedReply 为一条已通过去重的买家消息登记生命周期任务并交给 receiveChat；
// 生产路径的 handleMessageContext 已经处于任务内，直接调用 receiveChat，本方法供测试和独立入口使用。
func (d *messageDispatcher) scheduleDebouncedReply(chat ChatMessage) {
	// ctx、finish、ok 分别是本条消息接收任务的上下文、释放函数及生命周期接纳结果。
	ctx, finish, ok := d.beginTask()
	if !ok {
		return
	}
	defer finish()
	d.receiveChat(ctx, chat)
}

// receiveChat 接收一条已通过去重的买家消息：立即交给业务处理器落库和通知（每条消息都处理，不再被防抖吞掉），
// 登记为等待合并的消息并顶替该会话尚未提交的回复生成，然后重置“合并等待”安静计时。
// 买家在账号配置的合并等待时长内没有再发消息，计时器到期后才把这一批消息合并回复；
// 从一批消息的第一条算起最迟 MessageDebounceMaxWait 必定到期，避免买家持续连发导致一直不回复。
// ctx 必须来自账号生命周期任务；chat 是已完成去重的买家入站消息。返回 false 表示消息落库最终失败。
func (d *messageDispatcher) receiveChat(ctx context.Context, chat ChatMessage) bool {
	// 接收链路的日志统一带账号与会话，落库失败与回复决策无需再逐条补参。
	ctx = logging.With(ctx, slog.String("account", d.cookieID), slog.String("chat_id", chat.ChatID), slog.String("item_id", chat.ItemID))
	ctx = mtop.WithAccountScope(ctx, d.cookieID)
	// handler 是当前业务处理器，负责消息落库与新消息通知。
	if handler := d.currentHandler(); handler != nil {
		// err 是落库或通知失败原因；失败时不进入自动回复，与历史行为一致。
		if err := d.persistIncoming(ctx, handler, chat); err != nil {
			d.logger.ErrorContext(ctx, "处理聊天消息失败", "err", err)
			return false
		}
	}
	if d.reply == nil {
		return true
	}
	// 先登记等待消息再读取窗口配置：登记会立刻取消同会话尚未提交的生成，不必等数据库读取。
	d.reply.enqueueIncoming(chat)
	// window 是账号配置的合并等待时长。
	window := d.reply.mergeWindow(ctx)

	d.debounceMu.Lock()
	defer d.debounceMu.Unlock()
	// now、firstAt 是本条消息到达时刻与这一批消息第一条的到达时刻。
	now := time.Now()
	// firstAt 是这一批消息第一条的到达时刻，用于计算硬上限。
	firstAt := now
	// old、ok 是同会话已有的防抖条目；沿用它的批次起点并停止旧计时器。
	if old, ok := d.debounceTimers[chat.ChatID]; ok {
		if old.timer != nil {
			old.timer.Stop()
		}
		firstAt = old.firstAt
		if old.lastMsg.arrival > chat.arrival {
			// 更晚到达的消息已先完成落库，资格核验仍以买家最新一条为准。
			chat = old.lastMsg
		}
	}
	// delay 是距离计时器到期的时长：合并窗口，但不得超过从批次起点算起的硬上限。
	delay := window
	// remaining 是距离硬上限还剩的时长，小于合并窗口时缩短计时。
	if remaining := MessageDebounceMaxWait - now.Sub(firstAt); remaining < delay {
		delay = max(remaining, 0)
	}
	// entry 是本次计时的防抖条目；deadline 兼作代际标识，防止被停止的旧计时器误触发。
	entry := &debounceEntry{lastMsg: chat, deadline: now, firstAt: firstAt, due: now.Add(delay)}
	d.debounceTimers[chat.ChatID] = entry
	entry.timer = time.AfterFunc(delay, func() { d.fireDebounced(chat.ChatID, entry.deadline) })
	return true
}

// fireDebounced 在合并等待到期后开始一个回复轮次；deadline 不匹配说明计时器已被更新的消息替换，直接忽略。
func (d *messageDispatcher) fireDebounced(chatID string, deadline time.Time) {
	d.debounceMu.Lock()
	// current、ok 是该会话当前的防抖条目及其是否存在。
	current, ok := d.debounceTimers[chatID]
	if !ok || current.deadline != deadline {
		d.debounceMu.Unlock()
		return
	}
	delete(d.debounceTimers, chatID)
	// lastMessage 是这一批消息中最新的一条，用于自动回复资格核验。
	lastMessage := current.lastMsg
	d.debounceMu.Unlock()
	// ctx、finish、accepted 分别是回复任务的上下文、释放函数及生命周期接纳结果。
	ctx, finish, accepted := d.beginTask()
	if !accepted {
		return
	}
	defer finish()
	// 回复链路的日志统一带账号与会话，回复决策与发送失败无需再逐条补参。
	ctx = logging.With(ctx, slog.String("account", d.cookieID), slog.String("chat_id", lastMessage.ChatID), slog.String("item_id", lastMessage.ItemID))
	ctx = mtop.WithAccountScope(ctx, d.cookieID)
	if !d.canAutoReply(ctx, lastMessage) {
		// 不允许自动回复的会话（商品不属于本账号、缺少身份等）不会有回复轮次消费等待消息，必须主动丢弃以免滞留。
		d.reply.discardPending(chatID)
		return
	}
	// err 是回复链失败原因，只记录日志，不影响后续消息。
	if err := d.reply.HandleBatch(ctx, chatID); err != nil {
		d.logger.ErrorContext(ctx, "处理自动回复失败", "err", err)
	}
}

// cancelPendingReply 在人工已经回复该会话时取消尚未开始的合并等待并丢弃已等待的消息、顶替未提交的回复生成，
// 避免助手紧接着人工再发一条自动回复。不持有 debounceMu 调用回复服务。
func (d *messageDispatcher) cancelPendingReply(chatID string) {
	d.debounceMu.Lock()
	// entry、ok 是该会话的防抖条目及其是否存在。
	if entry, ok := d.debounceTimers[chatID]; ok {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(d.debounceTimers, chatID)
	}
	d.debounceMu.Unlock()
	if d.reply != nil {
		d.reply.discardPending(chatID)
	}
}

// suspendPendingReply 在网页人工消息写入平台之前停止会话的合并计时并顶替未提交的生成，避免助手与人工同时回答；
// 等待消息仍保留。返回当时的最大登记序号（供送达后只丢弃在此之前到达的消息）与被停止的计时条目。
func (d *messageDispatcher) suspendPendingReply(chatID string) (uint64, *debounceEntry) {
	d.debounceMu.Lock()
	// entry 是该会话的防抖条目，没有计时则为 nil。
	entry := d.debounceTimers[chatID]
	if entry != nil {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(d.debounceTimers, chatID)
	}
	d.debounceMu.Unlock()
	if d.reply == nil {
		return 0, entry
	}
	return d.reply.turns.suspend(chatID), entry
}

// settlePendingReply 在人工消息送达后丢弃挂起时已到达的买家消息；发送期间新到的消息保留自己的计时。
func (d *messageDispatcher) settlePendingReply(chatID string, seq uint64) {
	if d.reply != nil {
		d.reply.turns.discardThrough(chatID, seq)
	}
}

// resumePendingReply 在人工消息确定未送达后恢复仍在等待的买家消息；held 是挂起时停止的计时，按剩余时长继续等待，
// 为空或已过期则立即开始回复。已有新计时或没有等待消息时不处理。
func (d *messageDispatcher) resumePendingReply(chatID string, held *debounceEntry) {
	if d.reply == nil {
		return
	}
	// latest、ok 是最新一条等待消息及其是否存在。
	latest, ok := d.reply.turns.release(chatID)
	if !ok {
		return
	}
	d.debounceMu.Lock()
	defer d.debounceMu.Unlock()
	if d.debounceTimers[chatID] != nil {
		return
	}
	// now 是重新计时的时刻，兼作代际标识。
	now := time.Now()
	// entry 是恢复后的防抖条目，默认立即到期。
	entry := &debounceEntry{lastMsg: latest, deadline: now, firstAt: now, due: now}
	if held != nil {
		entry.firstAt = held.firstAt
		if held.due.After(now) {
			entry.due = held.due
		}
	}
	d.debounceTimers[chatID] = entry
	entry.timer = time.AfterFunc(entry.due.Sub(now), func() { d.fireDebounced(chatID, entry.deadline) })
}

// stop 取消所有防抖定时器，不持锁等待回调任务；回调任务由 Account lifecycle 等待。
func (d *messageDispatcher) stop() {
	d.debounceMu.Lock()
	defer d.debounceMu.Unlock()
	// entry 表示当前遍历过程中的entry
	for _, entry := range d.debounceTimers {
		if entry.timer != nil {
			entry.timer.Stop()
		}
	}
	d.debounceTimers = make(map[string]*debounceEntry)
}
