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

const (
	// refundNoticeMergeWindow 是缺少卡片消息 ID 可比对时，把先后两次报告视为同一次退款的时间窗。
	refundNoticeMergeWindow = 10 * time.Minute
	// refundNoticeLimit 是内存中保留的退款提醒登记上限，超出后淘汰最早的一条。
	refundNoticeLimit = 2048
)

// OrderRefundDispatcher 把订单退款/取消迁移事实异步投递为通知。
// 所有权：由运行时组合根创建并登记为生命周期组件；Start 注入进程根 Context，WaitContext 关闭后等待全部在途协程。
// 并发：mu 保护 baseCtx、closed、notices 与 wg.Add；锁内不执行任何 I/O。
type OrderRefundDispatcher struct {
	// store 提供订单、商品、会话的只读重读能力。
	store *db.Store
	// notifier 是人工介入通知端口，为空时观察者不做任何事。
	notifier orderRefundNotifier
	// logger 记录不含凭证的投递异常，构造后不为空。
	logger *slog.Logger
	// now 提供当前时间，构造后只读，测试可在使用前替换。
	now func() time.Time
	// mu 保护 baseCtx、closed、notices 和 wg.Add 的先后顺序。
	mu sync.Mutex
	// baseCtx 是进程根 Context，Start 之前为空并回退到 context.Background()。
	baseCtx context.Context
	// closed 表示已进入关闭阶段，之后的迁移事实被丢弃，避免关闭后再起协程。
	closed bool
	// notices 保存各订单最近的退款提醒，仅在内存中；重启后同一退款可能多提醒一次。
	notices map[refundNoticeKey]refundNoticeState
	// wg 跟踪在途通知协程，供关闭时 Join。
	wg sync.WaitGroup
}

// NewOrderRefundDispatcher 构造分发器；store 或 notifier 为空时 Observe 为空操作。
func NewOrderRefundDispatcher(store *db.Store, notifier orderRefundNotifier, logger *slog.Logger) *OrderRefundDispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &OrderRefundDispatcher{store: store, notifier: notifier, logger: logger, now: time.Now, notices: map[refundNoticeKey]refundNoticeState{}}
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
	d.dispatch(change.OrderID, func(ctx context.Context) { d.notifyStatusChange(ctx, change) })
}

// ObserveRequest 处理买家退款申请卡片：在独立协程内核验卖家身份并立即提醒，不等待订单同步，也不阻塞消息处理。
// 只读本地数据，不修改订单状态、不请求平台。
func (d *OrderRefundDispatcher) ObserveRequest(task automation.Task) {
	if strings.TrimSpace(task.OrderID) == "" || strings.TrimSpace(task.AccountID) == "" {
		return
	}
	d.dispatch(task.OrderID, func(ctx context.Context) { d.notifyRequest(ctx, task) })
}

// dispatch 在受生命周期管理的独立协程中执行 work；依赖缺失或已关闭时丢弃。orderID 只用于异常日志。
func (d *OrderRefundDispatcher) dispatch(orderID string, work func(context.Context)) {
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
	// notifyCtx、cancel 为通知准备提供独立超时预算，避免阻塞调用方。
	notifyCtx, cancel := context.WithTimeout(baseCtx, orderStatusNotificationTimeout)
	go func() {
		defer d.wg.Done()
		defer cancel()
		defer func() {
			// recovered 捕获通知准备中的意外异常，防止拖垮主进程。
			if recovered := recover(); recovered != nil {
				d.logger.Error("退款/取消通知协程异常", "order_id", logsafe.ID(orderID), "panic", recovered)
			}
		}()
		work(notifyCtx)
	}()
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
	if refunding && !d.claimStatus(change.CookieID, change.OrderID) {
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
	if !refunding && !orderStatusPaid(change.OldStatus) {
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
	// sendErr 是通知入队错误；释放占用，使之后到达的退款卡片仍能提醒。
	if sendErr := d.send(ctx, change.OrderID, title, body, idempotencyKey, facts); sendErr != nil && refunding {
		d.releaseNotice(change.CookieID, change.OrderID)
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
		if order.CookieID != task.AccountID {
			return
		}
	} else {
		if d.store.Items == nil || strings.TrimSpace(task.ItemID) == "" {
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
	// awaitingStatus 表示本地订单还没有进入退款中，随后的订单同步会再报告一次同一退款。
	awaitingStatus := order != nil && db.NormalizeOrderStatus(order.OrderStatus) != "refunding"
	if !d.claimRequest(task.AccountID, task.OrderID, messageID, awaitingStatus) {
		return
	}
	if messageID == "" {
		// 没有消息 ID 时以当前秒数区分先后两次申请，短时间重复已由 claimRequest 拦截。
		messageID = strconv.FormatInt(d.now().Unix(), 10)
	}
	// facts 是以卡片字段为基础、由本地订单补齐的通知事实。
	facts := d.completeFacts(ctx, orderRefundFacts{AccountID: task.AccountID, ItemID: task.ItemID, BuyerID: task.BuyerID, BuyerName: task.BuyerNickname, Amount: task.Amount, ChatID: task.ChatID}, order)
	// idempotencyKey 绑定账号、订单与卡片消息，买家撤销后再次申请会得到新的键。
	idempotencyKey := fmt.Sprintf("refund-request:%s:%s:%s", task.AccountID, task.OrderID, messageID)
	// sendErr 是通知入队错误；释放占用，使卡片重推或订单同步仍能提醒。
	if sendErr := d.send(ctx, task.OrderID, "买家申请退款", "买家发起了退款申请，请前往闲鱼核对并处理。", idempotencyKey, facts); sendErr != nil {
		d.releaseNotice(task.AccountID, task.OrderID)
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
	// messageID 是最近一次已提醒的退款卡片消息 ID；只由订单同步提醒过时为空。
	messageID string
	// at 是最近一次提醒的时间。
	at time.Time
	// awaitingStatus 表示卡片已提醒、订单同步尚未报告退款中；该次同步不再重复提醒。
	awaitingStatus bool
}

// claimRequest 登记一张退款卡片并返回是否需要提醒；同一卡片只提醒一次。
// 卡片或上次提醒缺少消息 ID 时，refundNoticeMergeWindow 内视为同一次申请。
func (d *OrderRefundDispatcher) claimRequest(accountID, orderID, messageID string, awaitingStatus bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	// key 是账号与订单组成的登记键。
	key := refundNoticeKey{accountID: accountID, orderID: orderID}
	// now 是本次登记时间。
	now := d.now()
	// previous、exists 是该订单上次提醒的登记及是否存在。
	if previous, exists := d.notices[key]; exists {
		if messageID != "" && previous.messageID == messageID {
			return false
		}
		if (messageID == "" || previous.messageID == "") && now.Sub(previous.at) < refundNoticeMergeWindow {
			if previous.messageID == "" {
				previous.messageID = messageID
				d.notices[key] = previous
			}
			return false
		}
	}
	d.storeNoticeLocked(key, refundNoticeState{messageID: messageID, at: now, awaitingStatus: awaitingStatus})
	return true
}

// claimStatus 登记一次“进入退款中”迁移并返回是否需要提醒；卡片已提醒过的同一次退款只消耗登记、不再提醒。
func (d *OrderRefundDispatcher) claimStatus(accountID, orderID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	// key 是账号与订单组成的登记键。
	key := refundNoticeKey{accountID: accountID, orderID: orderID}
	// state 是该订单上次提醒的登记，不存在时为零值。
	state := d.notices[key]
	if state.awaitingStatus {
		state.awaitingStatus = false
		d.notices[key] = state
		return false
	}
	state.at = d.now()
	d.storeNoticeLocked(key, state)
	return true
}

// releaseNotice 在通知入队失败后删除登记，使后续事件可以重新提醒。
func (d *OrderRefundDispatcher) releaseNotice(accountID, orderID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.notices, refundNoticeKey{accountID: accountID, orderID: orderID})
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
