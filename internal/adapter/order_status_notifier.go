// order_status_notifier.go 把买家退款申请卡片与 db 层的订单状态迁移适配为退款/取消通知。
// 观察者在订单写入提交成功后回调，通知准备（重读订单事实、查商品标题、查买家昵称、
// 入队通知渠道）全部放在独立协程中执行，避免阻塞或影响订单写入主链路。
package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/logsafe"
	"xianyu-go/internal/notify"
)

// orderRefundNotifier 是退款/取消通知需要的最小通知端口；*notify.Notifier 结构性实现。
type orderRefundNotifier interface {
	// NotifyOrderRefund 入队一条退款通知；返回错误表示未入队。
	NotifyOrderRefund(ctx context.Context, notice notify.OrderRefundNotice) error
	// NotifyManualIntervention 按稳定业务幂等键发送一条需要人工介入的通知。
	NotifyManualIntervention(ctx context.Context, triggerType, accountID, orderID, itemID, buyerID, action, reason, chatID, idempotencyKey string)
}

// orderStatusNotificationTimeout 限制单次通知准备（订单重读与通知渠道入队）的总预算。
const orderStatusNotificationTimeout = 10 * time.Second

const (
	// refundNoticeMergeWindow 是把先后到达的不同退款消息视为同一次申请的时间窗，与退款 API 回调的重领间隔一致。
	refundNoticeMergeWindow = db.RefundCheckRenewGapSeconds * time.Second
	// refundStatusMergeLimit 是卡片提醒后等待订单同步报告同一次退款的最长时间；
	// 超过后不再跳过同步提醒，避免买家撤销后遗留的登记吞掉以后真正的退款。
	refundStatusMergeLimit = 24 * time.Hour
	// refundNoticeMessageLimit 是每笔订单保留的已处理退款消息 ID 上限。
	refundNoticeMessageLimit = 8
	// refundNoticeLimit 是内存中保留的退款提醒登记上限，超出后淘汰最早的一条。
	refundNoticeLimit = 2048
)

// OrderRefundDispatcher 把订单退款/取消迁移事实异步投递为通知。
// 所有权：由运行时组合根创建并登记为生命周期组件；Start 注入进程根 Context，WaitContext 关闭后等待全部在途协程。
// 并发：mu 保护 baseCtx、closed、notices、inflight 与 wg.Add；锁内不执行任何 I/O。
// 同一订单的事件经 inflight 逐个处理：后到事件等前一个入队出结果后再判断是否重复，前者失败时由后者补发。
type OrderRefundDispatcher struct {
	// store 提供订单、商品、会话的只读重读能力。
	store *db.Store
	// notifier 是人工介入通知端口，为空时观察者不做任何事。
	notifier orderRefundNotifier
	// logger 记录不含凭证的投递异常，构造后不为空。
	logger *slog.Logger
	// now 提供当前时间，构造后只读，测试可在使用前替换。
	now func() time.Time
	// mu 保护 baseCtx、closed、notices、inflight 和 wg.Add 的先后顺序。
	mu sync.Mutex
	// baseCtx 是进程根 Context，Start 之前为空并回退到 context.Background()。
	baseCtx context.Context
	// closed 表示已进入关闭阶段，之后的迁移事实被丢弃，避免关闭后再起协程。
	closed bool
	// notices 保存各订单最近的退款提醒，仅在内存中；重启后同一退款可能多提醒一次。
	notices map[refundNoticeKey]refundNoticeState
	// inflight 保存正在处理的订单；对应通道由持有者在处理结束时关闭，用于唤醒等待者。
	inflight map[refundNoticeKey]chan struct{}
	// wg 跟踪在途通知协程，供关闭时 Join。
	wg sync.WaitGroup
}

// NewOrderRefundDispatcher 构造分发器；store 或 notifier 为空时 Observe 为空操作。
func NewOrderRefundDispatcher(store *db.Store, notifier orderRefundNotifier, logger *slog.Logger) *OrderRefundDispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &OrderRefundDispatcher{store: store, notifier: notifier, logger: logger, now: time.Now,
		notices: map[refundNoticeKey]refundNoticeState{}, inflight: map[refundNoticeKey]chan struct{}{}}
}

// Start 注入进程根 Context，之后派生的通知超时随其取消；重复调用以最后一次为准。
func (d *OrderRefundDispatcher) Start(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.baseCtx = ctx
	return nil
}

// WaitContext 进入关闭阶段并等待在途通知协程结束；ctx 取消时返回其错误，可重复调用。
func (d *OrderRefundDispatcher) WaitContext(ctx context.Context) error {
	d.mu.Lock()
	d.closed = true
	d.mu.Unlock()
	// done 在全部协程结束后关闭。
	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Observe 是 db.OrderStatusObserver 实现：在独立协程内重读订单并投递通知，绝不阻塞订单写入链路。
func (d *OrderRefundDispatcher) Observe(change db.OrderStatusChange) {
	d.dispatch(refundNoticeKey{accountID: change.CookieID, orderID: change.OrderID}, func(ctx context.Context) { d.notifyStatusChange(ctx, change) })
}

// ObserveRequest 处理买家退款申请卡片：在独立协程内核验卖家身份并立即提醒，不等待订单同步，也不阻塞消息处理。
// 只读本地数据，不修改订单状态、不请求平台。
func (d *OrderRefundDispatcher) ObserveRequest(task automation.Task) {
	if strings.TrimSpace(task.OrderID) == "" || strings.TrimSpace(task.AccountID) == "" {
		return
	}
	d.dispatch(refundNoticeKey{accountID: task.AccountID, orderID: task.OrderID}, func(ctx context.Context) { d.notifyRequest(ctx, task) })
}

// dispatch 在受生命周期管理的独立协程中执行 work，同一订单 key 的 work 逐个执行；依赖缺失或已关闭时丢弃。
func (d *OrderRefundDispatcher) dispatch(key refundNoticeKey, work func(context.Context)) {
	if d == nil || d.notifier == nil || d.store == nil {
		return
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	// baseCtx 是派生通知超时的父上下文；未 Start 时回退后台上下文。
	baseCtx := d.baseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	d.wg.Add(1)
	d.mu.Unlock()
	go func() {
		defer d.wg.Done()
		if !d.acquire(baseCtx, key) {
			return
		}
		defer d.release(key)
		// notifyCtx、cancel 在取得执行权后才开始计时，等待前一事件不占用本次预算。
		notifyCtx, cancel := context.WithTimeout(baseCtx, orderStatusNotificationTimeout)
		defer cancel()
		defer func() {
			// recovered 捕获通知准备中的意外异常，防止拖垮主进程。
			if recovered := recover(); recovered != nil {
				d.logger.Error("退款/取消通知协程异常", "order_id", logsafe.ID(key.orderID), "panic", recovered)
			}
		}()
		work(notifyCtx)
	}()
}

// acquire 等待并取得一笔订单的处理权；ctx 取消时返回 false。每个持有者受通知超时约束，等待因此有界。
func (d *OrderRefundDispatcher) acquire(ctx context.Context, key refundNoticeKey) bool {
	for {
		d.mu.Lock()
		// busy、held 是当前持有者的完成通道及是否有人持有。
		busy, held := d.inflight[key]
		if !held {
			d.inflight[key] = make(chan struct{})
			d.mu.Unlock()
			return true
		}
		d.mu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return false
		}
	}
}

// release 交还订单处理权并唤醒等待者；只能由 acquire 成功的协程调用一次。
func (d *OrderRefundDispatcher) release(key refundNoticeKey) {
	d.mu.Lock()
	defer d.mu.Unlock()
	close(d.inflight[key])
	delete(d.inflight, key)
}

// NewOrderRefundObserver 构造已 Start 的观察者，lifecycleCtx 为空时回退 context.Background()；主要供测试使用。
func NewOrderRefundObserver(lifecycleCtx context.Context, store *db.Store, notifier orderRefundNotifier, logger *slog.Logger) db.OrderStatusObserver {
	// dispatcher 是承载观察逻辑的分发器，测试中无需登记生命周期组件。
	dispatcher := NewOrderRefundDispatcher(store, notifier, logger)
	if lifecycleCtx != nil {
		_ = dispatcher.Start(lifecycleCtx)
	}
	return dispatcher.Observe
}

// notifyStatusChange 投递订单进入退款中或已取消的通知。
// change 携带的写入事实可能不完整（例如实时事件仅含状态），这里重读订单补齐；
// 查询缺失时回退到商品 ID 或买家 ID，不影响告警送达。
func (d *OrderRefundDispatcher) notifyStatusChange(ctx context.Context, change db.OrderStatusChange) {
	// statusLabel 是新状态的中文展示名；空串表示非目标迁移。
	statusLabel := db.RefundOrCancelStatusLabel(change.NewStatus)
	if statusLabel == "" {
		return
	}
	// refunding 表示订单进入退款中；否则为已取消。
	refunding := db.NormalizeOrderStatus(change.NewStatus) == "refunding"
	// key 是该订单的提醒登记键。
	key := refundNoticeKey{accountID: change.CookieID, orderID: change.OrderID}
	// covered 表示已有退款卡片提醒过这次状态变化；取消同样结束等待，但作为新的进展仍要通知。
	covered := d.consumeStatusMerge(key)
	if refunding && covered {
		return
	}
	// order、err 保存重读的订单快照与查询错误；失败时保留写入携带值继续投递。
	order, err := d.store.Orders.Get(ctx, change.OrderID)
	if err != nil {
		d.logger.Warn("退款/取消通知重读订单失败，使用写入时事实", "order_id", logsafe.ID(change.OrderID), "err", err)
		order = nil
	}
	// facts 是补齐后的订单通知事实，默认使用写入时携带字段。
	facts := d.completeFacts(ctx, orderRefundFacts{AccountID: change.CookieID, ItemID: change.ItemID, BuyerID: change.BuyerID, Amount: change.Amount}, order)
	// idempotencyKey 按订单号与归一化新状态稳定去重，防止多源更新重复入队。
	idempotencyKey := fmt.Sprintf("refund:%s:%s", change.OrderID, db.NormalizeOrderStatus(change.NewStatus))
	// paid 综合取消前状态与付款时间；付款事件可能只记录时间而尚未推进状态。
	paid := orderStatusPaid(change.OldStatus) || (order != nil && strings.TrimSpace(order.PaidAt) != "")
	if !refunding && !paid {
		// 未付款订单关闭不涉及退款，沿用原有的人工处理类别。
		// reason 汇总商品、买家、金额、订单尾号与新状态，便于值守快速判断。
		reason := fmt.Sprintf("商品「%s」买家 %s 金额 ¥%s，订单尾号 %s，新状态：%s",
			firstNonEmptyString(facts.ItemTitle, facts.ItemID), firstNonEmptyString(facts.BuyerName, facts.BuyerID), amountOrUnknown(facts.Amount), orderTail(change.OrderID), statusLabel)
		d.notifier.NotifyManualIntervention(ctx, "order_refund", change.CookieID, change.OrderID, facts.ItemID, facts.BuyerID,
			"订单取消", reason, facts.ChatID, idempotencyKey)
		return
	}
	// title、body 按退款中与已付款取消区分首行说明和处理提示。
	title, body := "订单退款中", "订单已进入退款中，请前往闲鱼核对并处理。"
	if !refunding {
		title, body = "已付款订单取消", "已付款的订单已取消，请核对退款结果和已发出的商品。"
	}
	// 只在入队成功后登记，失败时之后到达的退款卡片仍能提醒。
	if d.send(ctx, change.OrderID, title, body, idempotencyKey, facts) == nil && refunding {
		d.recordNotice(key, "", 0)
	}
}

// notifyRequest 核验退款申请卡片属于本账号的卖出订单后投递通知；无法证明卖家身份时静默跳过。
func (d *OrderRefundDispatcher) notifyRequest(ctx context.Context, task automation.Task) {
	// order、err 是本地订单及读取错误；未同步到本地的订单改用商品归属证明卖家身份。
	order, err := d.store.Orders.Get(ctx, task.OrderID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		d.logger.Warn("退款申请通知读取订单失败", "order_id", logsafe.ID(task.OrderID), "err", err)
		return
	}
	if err != nil {
		order = nil
	}
	if order != nil {
		// 已取消的订单无需再处理退款，常见于重启后平台重推旧卡片。
		if order.CookieID != task.AccountID || db.NormalizeOrderStatus(order.OrderStatus) == "cancelled" {
			return
		}
	} else if task.OrderRole != automation.OrderRoleSeller {
		// 平台未写明卖家身份时，只有商品属于本账号才能证明。
		if d.store.Items == nil || strings.TrimSpace(task.ItemID) == "" {
			d.logger.Debug("退款申请通知跳过：无法证明本账号是卖家", "order_id", logsafe.ID(task.OrderID))
			return
		}
		// owned、itemErr 是卡片商品是否属于本账号及查询错误；软删除商品同样是卖家证据。
		owned, itemErr := d.store.Items.ExistsByCookieItem(ctx, task.AccountID, task.ItemID)
		if itemErr != nil {
			d.logger.Warn("退款申请通知核对商品归属失败", "order_id", logsafe.ID(task.OrderID), "err", itemErr)
			return
		}
		if !owned {
			return
		}
	}
	// messageID 是退款卡片的平台消息 ID，可能为空。
	messageID := refundEventKey(task.Raw)
	// key 是该订单的提醒登记键。
	key := refundNoticeKey{accountID: task.AccountID, orderID: task.OrderID}
	if d.requestCovered(key, messageID) {
		return
	}
	// statusMerge 是随后订单同步报告同一次退款时不再提醒的时长。
	// 已知的其他状态会在同步时迁移到退款中；未知或已是退款中时只需覆盖与本卡片并发的同步。
	statusMerge := refundNoticeMergeWindow
	if order != nil {
		switch db.NormalizeOrderStatus(strings.TrimSpace(order.OrderStatus)) {
		case "", "unknown", "refunding":
		default:
			statusMerge = refundStatusMergeLimit
		}
	}
	// keyID 是幂等键中的消息部分。
	keyID := messageID
	if keyID == "" {
		// 没有消息 ID 时以当前秒数区分先后两次申请，短时间重复已由 requestCovered 拦截。
		keyID = strconv.FormatInt(d.now().Unix(), 10)
	}
	// facts 是以卡片字段为基础、由本地订单补齐的通知事实。
	facts := d.completeFacts(ctx, orderRefundFacts{AccountID: task.AccountID, ItemID: task.ItemID, BuyerID: task.BuyerID, BuyerName: task.BuyerNickname, Amount: task.Amount, ChatID: task.ChatID}, order)
	// idempotencyKey 绑定账号、订单与卡片消息，买家撤销后再次申请会得到新的键。
	idempotencyKey := fmt.Sprintf("refund-request:%s:%s:%s", task.AccountID, task.OrderID, keyID)
	// 只在入队成功后登记，失败时卡片重推或订单同步仍能提醒。
	if d.send(ctx, task.OrderID, "买家申请退款", "买家发起了退款申请，请前往闲鱼核对并处理。", idempotencyKey, facts) == nil {
		d.recordNotice(key, messageID, statusMerge)
	}
}

// send 按订单事实组装并入队一条退款通知；入队失败时记录日志并返回错误。
func (d *OrderRefundDispatcher) send(ctx context.Context, orderID, title, body, idempotencyKey string, facts orderRefundFacts) error {
	// err 是通知入队错误。
	err := d.notifier.NotifyOrderRefund(ctx, notify.OrderRefundNotice{
		AccountID: facts.AccountID, OrderID: orderID, ItemID: facts.ItemID, ItemTitle: facts.ItemTitle,
		BuyerID: facts.BuyerID, BuyerName: facts.BuyerName, Amount: facts.Amount, ChatID: facts.ChatID,
		Title: title, Body: body, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		d.logger.Warn("退款通知入队失败", "order_id", logsafe.ID(orderID), "err", logsafe.Error(err))
	}
	return err
}

// completeFacts 用本地订单（可为空）、商品标题和会话昵称补齐 facts；查询失败时保留已有值。
func (d *OrderRefundDispatcher) completeFacts(ctx context.Context, facts orderRefundFacts, order *db.Order) orderRefundFacts {
	if order != nil {
		facts.ItemID = firstNonEmptyString(order.ItemID, facts.ItemID)
		facts.BuyerID = firstNonEmptyString(order.BuyerID, facts.BuyerID)
		facts.Amount = firstNonEmptyString(order.Amount, facts.Amount)
		facts.ChatID = firstNonEmptyString(order.ChatID, facts.ChatID)
	}
	if d.store.Items != nil && facts.ItemID != "" {
		// item、err 保存本地商品查询结果与错误。
		if item, err := d.store.Items.Get(ctx, facts.AccountID, facts.ItemID); err == nil && item != nil {
			facts.ItemTitle = strings.TrimSpace(item.ItemTitle)
		}
	}
	if d.store.Chats != nil && facts.ChatID != "" {
		// name、err 保存买家昵称查询结果与错误。
		if name, err := d.store.Chats.BuyerNicknameForAutomation(ctx, facts.AccountID, facts.ChatID); err == nil {
			facts.BuyerName = firstNonEmptyString(name, facts.BuyerName)
		}
	}
	return facts
}

// orderStatusPaid 判断取消前的订单状态是否表示买家已付款。
func orderStatusPaid(status string) bool {
	switch db.NormalizeOrderStatus(strings.TrimSpace(status)) {
	case "pending_ship", "shipped", "completed", "partial_success", "partial_pending_finalize":
		return true
	default:
		return false
	}
}

// refundNoticeKey 标识一个账号下的一笔订单。
type refundNoticeKey struct {
	// accountID、orderID 分别是卖家账号标识与订单号。
	accountID, orderID string
}

// refundNoticeState 记录一笔订单最近一次退款提醒，用于合并卡片与订单同步对同一次退款的重复报告。
type refundNoticeState struct {
	// messageIDs 是已提醒或已合并的退款卡片消息 ID，最新的在末尾，最多 refundNoticeMessageLimit 个。
	messageIDs []string
	// at 是最近一次提醒的时间；合并的重复消息不延长时间窗。
	at time.Time
	// statusMergeUntil 是订单同步报告同一次退款时无需再提醒的截止时间；零值表示没有待合并的卡片提醒。
	statusMergeUntil time.Time
}

// requestCovered 判断退款卡片是否属于已提醒的退款：消息 ID 处理过，或距上次提醒不足 refundNoticeMergeWindow。
// 被合并的新消息 ID 会记下，之后重推同样不再提醒。调用方必须持有该订单的处理权。
func (d *OrderRefundDispatcher) requestCovered(key refundNoticeKey, messageID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	// state、exists 是该订单上次提醒的登记及是否存在。
	state, exists := d.notices[key]
	if !exists {
		return false
	}
	if messageID != "" && slices.Contains(state.messageIDs, messageID) {
		return true
	}
	if d.now().Sub(state.at) >= refundNoticeMergeWindow {
		return false
	}
	state.messageIDs = appendRefundMessageID(state.messageIDs, messageID)
	d.notices[key] = state
	return true
}

// consumeStatusMerge 返回订单状态变化是否已由退款卡片提醒过，并清除该标记，使下一次退款重新提醒。
func (d *OrderRefundDispatcher) consumeStatusMerge(key refundNoticeKey) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	// state、exists 是该订单上次提醒的登记及是否存在。
	state, exists := d.notices[key]
	if !exists {
		return false
	}
	// covered 表示标记仍在有效期内。
	covered := d.now().Before(state.statusMergeUntil)
	state.statusMergeUntil = time.Time{}
	d.notices[key] = state
	return covered
}

// recordNotice 登记一次已成功入队的退款提醒；messageID 可为空，statusMerge 为 0 表示不合并随后的订单同步。
func (d *OrderRefundDispatcher) recordNotice(key refundNoticeKey, messageID string, statusMerge time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// state 是该订单的登记，不存在时为零值；保留已处理的消息 ID。
	state := d.notices[key]
	state.at = d.now()
	state.messageIDs = appendRefundMessageID(state.messageIDs, messageID)
	state.statusMergeUntil = time.Time{}
	if statusMerge > 0 {
		state.statusMergeUntil = state.at.Add(statusMerge)
	}
	d.storeNoticeLocked(key, state)
}

// appendRefundMessageID 追加非空消息 ID，超过上限时丢弃最早的。
func appendRefundMessageID(messageIDs []string, messageID string) []string {
	if messageID == "" {
		return messageIDs
	}
	messageIDs = append(messageIDs, messageID)
	if len(messageIDs) > refundNoticeMessageLimit {
		messageIDs = messageIDs[1:]
	}
	return messageIDs
}

// storeNoticeLocked 写入登记，超过上限时淘汰最早的一条；调用方必须持有 mu。
func (d *OrderRefundDispatcher) storeNoticeLocked(key refundNoticeKey, state refundNoticeState) {
	d.notices[key] = state
	if len(d.notices) <= refundNoticeLimit {
		return
	}
	// oldest 是当前找到的最早登记键。
	oldest := key
	// candidate、value 是遍历中的登记键与内容。
	for candidate, value := range d.notices {
		if value.at.Before(d.notices[oldest].at) {
			oldest = candidate
		}
	}
	delete(d.notices, oldest)
}

// orderRefundFacts 保存通知正文所需的订单事实快照。
type orderRefundFacts struct {
	// AccountID 是订单归属账号。
	AccountID string
	// ItemID、ItemTitle 是订单关联的商品标识与本地标题。
	ItemID, ItemTitle string
	// BuyerID、BuyerName 是订单关联的买家标识与会话昵称。
	BuyerID, BuyerName string
	// Amount 是订单金额文本。
	Amount string
	// ChatID 是订单关联的会话标识。
	ChatID string
}

// amountOrUnknown 返回展示金额；缺失时返回稳定占位文案。
func amountOrUnknown(amount string) string {
	if strings.TrimSpace(amount) == "" {
		return "未知"
	}
	return strings.TrimSpace(amount)
}

// orderTail 返回订单号最后 4 位尾号；不足 4 位时原样返回，空值返回「未知」。
func orderTail(orderID string) string {
	// tail 保存去首尾空白后的订单标识片段。
	tail := strings.TrimSpace(orderID)
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	if tail == "" {
		return "未知"
	}
	return tail
}
