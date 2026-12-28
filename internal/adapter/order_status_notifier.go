// order_status_notifier.go 把买家退款申请卡片与 db 层的订单状态迁移适配为退款/取消通知。
// 观察者在订单写入提交成功后回调，通知准备（重读订单事实、查商品标题、查买家昵称、
// 入队通知渠道）全部放在独立协程中执行，避免阻塞或影响订单写入主链路。
package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

// refundRetryDelays 是读取本地事实或通知入队临时失败后的重试间隔，总时长受 orderStatusNotificationTimeout 约束；只读。
var refundRetryDelays = []time.Duration{200 * time.Millisecond, time.Second, 2 * time.Second}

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
	// stopSweep 结束补发检查协程，Start 之前为空；由 mu 保护。
	stopSweep context.CancelFunc
	// closed 表示已进入关闭阶段，之后的迁移事实被丢弃，避免关闭后再起协程。
	closed bool
	// retryDelays 是临时失败的重试间隔，构造后只读，测试可在使用前替换。
	retryDelays []time.Duration
	// notices 缓存各订单最近的退款提醒，与 order_refund_notices 表一致；淘汰或重启后从表中读回。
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
	return &OrderRefundDispatcher{store: store, notifier: notifier, logger: logger, now: time.Now, retryDelays: refundRetryDelays,
		notices: map[refundNoticeKey]refundNoticeState{}, inflight: map[refundNoticeKey]chan struct{}{}}
}

// Start 注入进程根 Context 并启动补发检查协程；通知超时与该协程随 Context 取消，协程由 WaitContext 结束并等待。
// 重复调用以最后一次为准，之前的检查协程随即结束。
func (d *OrderRefundDispatcher) Start(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.baseCtx = ctx
	if d.stopSweep != nil {
		d.stopSweep()
		d.stopSweep = nil
	}
	if d.closed || d.notifier == nil || d.store == nil {
		return nil
	}
	// sweepCtx 是补发检查协程的上下文。
	var sweepCtx context.Context
	sweepCtx, d.stopSweep = context.WithCancel(ctx)
	d.wg.Add(1)
	go d.sweepLoop(sweepCtx)
	return nil
}

// WaitContext 进入关闭阶段，结束补发检查并等待在途协程结束；ctx 取消时返回其错误，可重复调用。
func (d *OrderRefundDispatcher) WaitContext(ctx context.Context) error {
	d.mu.Lock()
	d.closed = true
	if d.stopSweep != nil {
		d.stopSweep()
	}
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
		d.run(baseCtx, key, work)
	}()
}

// run 取得订单 key 的处理权后在通知预算内同步执行 work；baseCtx 取消时放弃等待，异常只记日志。
func (d *OrderRefundDispatcher) run(baseCtx context.Context, key refundNoticeKey, work func(context.Context)) {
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
	covered := d.consumeStatusMerge(ctx, key)
	if refunding && covered {
		return
	}
	// order、err 保存重读的订单快照与查询错误；失败时保留写入携带值继续投递。
	order, err := d.loadOrder(ctx, change.OrderID)
	if err != nil {
		d.logger.Warn("退款/取消通知重读订单失败，使用写入时事实", "order_id", logsafe.ID(change.OrderID), "err", err)
		order = nil
	}
	// facts 是补齐后的订单通知事实，默认使用写入时携带字段。
	facts := d.completeFacts(ctx, orderRefundFacts{AccountID: change.CookieID, ItemID: change.ItemID, BuyerID: change.BuyerID, Amount: change.Amount}, order)
	// idempotencyKey 带订单版本：同一次写入重试不重复入队，撤销后再次退款则得到新的键，不会被遗留的旧记录忽略。
	idempotencyKey := fmt.Sprintf("refund:%s:%s:v%d", change.OrderID, db.NormalizeOrderStatus(change.NewStatus), change.Version)
	// paid 综合取消前状态与付款时间；付款事件可能只记录时间而尚未推进状态。
	// 有退款消息待补发同样说明买家已付款。
	paid := orderStatusPaid(change.OldStatus) || !d.loadNotice(ctx, key).pendingAt.IsZero() || (order != nil && strings.TrimSpace(order.PaidAt) != "")
	if !refunding && !paid {
		// 未付款订单关闭不涉及退款，沿用原有的人工处理类别。
		// reason 汇总商品、买家、金额、订单尾号与新状态，便于值守快速判断。
		reason := fmt.Sprintf("商品「%s」买家 %s 金额 ¥%s，订单尾号 %s，新状态：%s",
			firstNonEmptyString(facts.ItemTitle, facts.ItemID), firstNonEmptyString(facts.BuyerName, facts.BuyerID), amountOrUnknown(facts.Amount), orderTail(change.OrderID), statusLabel)
		d.notifier.NotifyManualIntervention(ctx, "order_refund", change.CookieID, change.OrderID, facts.ItemID, facts.BuyerID,
			"订单取消", reason, facts.ChatID, idempotencyKey)
		return
	}
	// title、body 是按状态区分的说明。
	title, body := refundStatusText(refunding)
	if d.send(ctx, change.OrderID, title, body, idempotencyKey, facts) != nil {
		// 订单状态已写入，之后的同步不会再次触发，必须登记补发。
		d.recordPending(ctx, key, "", "通知入队失败")
		return
	}
	d.recordStatusNotice(ctx, key)
}

// refundStatusText 返回按订单状态提醒时的标题与处理提示；refunding 为 false 表示已付款订单取消。
func refundStatusText(refunding bool) (title, body string) {
	if refunding {
		return "订单退款中", "订单已进入退款中，请前往闲鱼核对并处理。"
	}
	return "已付款订单取消", "已付款的订单已取消，请核对退款结果和已发出的商品。"
}

// notifyRequest 核验退款申请卡片属于本账号的卖出订单后投递通知；暂时无法确认时登记，待订单同步后补发。
func (d *OrderRefundDispatcher) notifyRequest(ctx context.Context, task automation.Task) {
	// order、err 是本地订单及读取错误；未同步到本地的订单改用商品归属证明卖家身份。
	order, err := d.loadOrder(ctx, task.OrderID)
	// key 是该订单的提醒登记键。
	key := refundNoticeKey{accountID: task.AccountID, orderID: task.OrderID}
	// messageID、createdAt 是退款卡片的平台消息 ID 与发送时间，均可能为空。
	messageID, createdAt := refundEventKey(task.Raw), refundEventTime(task.Raw)
	// park 登记暂时无法确认的卡片等待补发；已提醒过的重推卡片不登记，订单状态未知时按可能仍在退款中合并。
	park := func(reason string) {
		if !d.requestCovered(ctx, key, messageID, createdAt, true) {
			d.recordPending(ctx, key, messageID, reason)
		}
	}
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		d.logger.Warn("退款申请通知读取订单失败", "order_id", logsafe.ID(task.OrderID), "seller_card", task.OrderRole == automation.OrderRoleSeller, "err", logsafe.Error(err))
		if task.OrderRole != automation.OrderRoleSeller {
			park("读取本地订单失败")
			return
		}
	}
	// readFailed 表示本地订单可能存在但未能读出。
	readFailed := err != nil && !errors.Is(err, db.ErrNotFound)
	if err != nil {
		// 卡片已写明本账号是卖家时，仅凭卡片内容也要提醒。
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
			park("订单未同步且消息没有商品编号")
			return
		}
		// owned 表示卡片商品属于本账号；软删除商品同样是卖家证据。
		var owned bool
		// itemErr 是重试后仍存在的商品查询错误。
		itemErr := d.retry(ctx, func() (err error) {
			owned, err = d.store.Items.ExistsByCookieItem(ctx, task.AccountID, task.ItemID)
			return err
		})
		if itemErr != nil {
			d.logger.Warn("退款申请通知核对商品归属失败", "order_id", logsafe.ID(task.OrderID), "err", logsafe.Error(itemErr))
			park("核对商品归属失败")
			return
		}
		if !owned {
			park("订单和商品均未同步到本地")
			return
		}
	}
	// refunding 表示本地订单仍处于退款中，说明已提醒的那次退款尚未结束。
	refunding := order != nil && db.NormalizeOrderStatus(order.OrderStatus) == "refunding"
	if d.requestCovered(ctx, key, messageID, createdAt, refunding) {
		return
	}
	// statusMerge 是随后订单同步报告同一次退款时不再提醒的时长。
	// 已知的其他状态会在同步时迁移到退款中；未知或已是退款中时只需覆盖与本卡片并发的同步。
	// 订单未能读出时按已知状态处理，避免恢复后的同步重复提醒。
	statusMerge := refundNoticeMergeWindow
	// status 是本地订单的归一化状态，没有本地订单时为空。
	status := ""
	if order != nil {
		status = db.NormalizeOrderStatus(strings.TrimSpace(order.OrderStatus))
	}
	if readFailed || (status != "" && status != "unknown" && status != "refunding") {
		statusMerge = refundStatusMergeLimit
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
	// 只在入队成功后登记为已提醒，失败时登记待补发；卡片重推或订单状态变化仍会先行提醒。
	if d.send(ctx, task.OrderID, "买家申请退款", "买家发起了退款申请，请前往闲鱼核对并处理。", idempotencyKey, facts) == nil {
		d.recordNotice(ctx, key, messageID, createdAt, statusMerge)
	} else {
		d.recordPending(ctx, key, messageID, "通知入队失败")
	}
}

// loadOrder 读取本地订单，临时失败时重试；订单不存在时返回 db.ErrNotFound。
func (d *OrderRefundDispatcher) loadOrder(ctx context.Context, orderID string) (order *db.Order, err error) {
	err = d.retry(ctx, func() (readErr error) {
		order, readErr = d.store.Orders.Get(ctx, orderID)
		return readErr
	})
	return order, err
}

// retry 执行 operation，失败后按 retryDelays 重试并返回最后一次错误；db.ErrNotFound 是明确结果，不重试。
func (d *OrderRefundDispatcher) retry(ctx context.Context, operation func() error) error {
	// err 是最近一次执行结果。
	err := operation()
	// delay 是下一次重试前的等待时间。
	for _, delay := range d.retryDelays {
		if err == nil || errors.Is(err, db.ErrNotFound) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(delay):
		}
		err = operation()
	}
	return err
}

// send 按订单事实组装并入队一条退款通知，临时失败时重试；最终失败时记录日志并返回错误。
func (d *OrderRefundDispatcher) send(ctx context.Context, orderID, title, body, idempotencyKey string, facts orderRefundFacts) error {
	// err 是通知入队错误。
	err := d.retry(ctx, func() error {
		return d.notifier.NotifyOrderRefund(ctx, notify.OrderRefundNotice{
			AccountID: facts.AccountID, OrderID: orderID, ItemID: facts.ItemID, ItemTitle: facts.ItemTitle,
			BuyerID: facts.BuyerID, BuyerName: facts.BuyerName, Amount: facts.Amount, ChatID: facts.ChatID,
			Title: title, Body: body, IdempotencyKey: idempotencyKey,
		})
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

// orderStatusPaid 判断取消前的订单状态是否表示买家已付款；能退款的订单必然已付款。
func orderStatusPaid(status string) bool {
	switch db.NormalizeOrderStatus(strings.TrimSpace(status)) {
	case "pending_ship", "shipped", "completed", "refunding", "partial_success", "partial_pending_finalize":
		return true
	default:
		return false
	}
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
