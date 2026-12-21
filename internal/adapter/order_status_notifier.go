// order_status_notifier.go 把 db 层的订单状态迁移观察者适配为退款/取消通知。
// 观察者在订单写入提交成功后回调，通知准备（重读订单事实、查商品标题、查买家昵称、
// 入队通知渠道）全部放在独立协程中执行，避免阻塞或影响订单写入主链路。
package adapter

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/logsafe"
)

// orderRefundNotifier 是退款/取消通知需要的最小通知端口；*notify.Notifier 结构性实现。
type orderRefundNotifier interface {
	// NotifyManualIntervention 按稳定业务幂等键发送一条需要人工介入的通知。
	NotifyManualIntervention(ctx context.Context, triggerType, accountID, orderID, itemID, buyerID, action, reason, chatID, idempotencyKey string)
}

// orderStatusNotificationTimeout 限制单次通知准备（订单重读与通知渠道入队）的总预算。
const orderStatusNotificationTimeout = 10 * time.Second

// OrderRefundDispatcher 把订单退款/取消迁移事实异步投递为通知。
// 所有权：由运行时组合根创建并登记为生命周期组件；Start 注入进程根 Context，WaitContext 关闭后等待全部在途协程。
// 并发：mu 保护 baseCtx、closed 与 wg.Add；协程之间不共享可变状态，锁内不执行任何 I/O。
type OrderRefundDispatcher struct {
	// store 提供订单、商品、会话的只读重读能力。
	store *db.Store
	// notifier 是人工介入通知端口，为空时观察者不做任何事。
	notifier orderRefundNotifier
	// logger 记录不含凭证的投递异常，可为空。
	logger *slog.Logger
	// mu 保护 baseCtx、closed 和 wg.Add 的先后顺序。
	mu sync.Mutex
	// baseCtx 是进程根 Context，Start 之前为空并回退到 context.Background()。
	baseCtx context.Context
	// closed 表示已进入关闭阶段，之后的迁移事实被丢弃，避免关闭后再起协程。
	closed bool
	// wg 跟踪在途通知协程，供关闭时 Join。
	wg sync.WaitGroup
}

// NewOrderRefundDispatcher 构造分发器；store 或 notifier 为空时 Observe 为空操作。
func NewOrderRefundDispatcher(store *db.Store, notifier orderRefundNotifier, logger *slog.Logger) *OrderRefundDispatcher {
	return &OrderRefundDispatcher{store: store, notifier: notifier, logger: logger}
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
// 幂等键 refund:<orderID>:<归一化新状态> 防止推送与同步扫描重复告警。
func (d *OrderRefundDispatcher) Observe(change db.OrderStatusChange) {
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
	// notifyCtx、cancel 为通知准备提供独立超时预算，避免阻塞订单写入调用方。
	notifyCtx, cancel := context.WithTimeout(baseCtx, orderStatusNotificationTimeout)
	go func() {
		defer d.wg.Done()
		defer cancel()
		defer func() {
			// recovered 捕获通知准备中的意外异常，防止拖垮主进程。
			if recovered := recover(); recovered != nil && d.logger != nil {
				d.logger.Error("退款/取消通知协程异常", "order_id", logsafe.ID(change.OrderID), "panic", recovered)
			}
		}()
		sendOrderRefundNotification(notifyCtx, d.store, d.notifier, d.logger, change)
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

// sendOrderRefundNotification 组装并投递一条退款/取消通知正文。
// change 携带的写入事实可能不完整（例如实时事件仅含状态），这里重读订单补齐；
// 查询缺失时回退到商品 ID 或买家 ID，不影响告警送达。
func sendOrderRefundNotification(ctx context.Context, store *db.Store, notifier orderRefundNotifier, logger *slog.Logger, change db.OrderStatusChange) {
	// statusLabel 是新状态的中文展示名；空串表示非目标迁移。
	statusLabel := db.RefundOrCancelStatusLabel(change.NewStatus)
	if statusLabel == "" {
		return
	}
	// facts 保存补齐后的订单通知事实，默认使用写入时携带字段。
	facts := orderRefundFacts{
		ItemID:   change.ItemID,
		BuyerID:  change.BuyerID,
		Amount:   change.Amount,
		Quantity: change.Quantity,
		ChatID:   "",
	}
	// order、err 保存重读的订单快照与查询错误；失败时保留写入携带值继续投递。
	if order, err := store.Orders.Get(ctx, change.OrderID); err == nil && order != nil {
		if order.ItemID != "" {
			facts.ItemID = order.ItemID
		}
		if order.BuyerID != "" {
			facts.BuyerID = order.BuyerID
		}
		if order.Amount != "" {
			facts.Amount = order.Amount
		}
		facts.ChatID = order.ChatID
	} else if logger != nil {
		logger.Warn("退款/取消通知重读订单失败，使用写入时事实", "order_id", logsafe.ID(change.OrderID), "err", err)
	}
	// itemTitle 保存商品标题；查询失败或为空时回退商品 ID。
	itemTitle := facts.ItemID
	if store.Items != nil && facts.ItemID != "" {
		// item、err 保存本地商品查询结果与错误。
		if item, err := store.Items.Get(ctx, change.CookieID, facts.ItemID); err == nil && item != nil && strings.TrimSpace(item.ItemTitle) != "" {
			itemTitle = strings.TrimSpace(item.ItemTitle)
		}
	}
	// buyerName 保存会话内买家昵称；查询失败或为空时回退买家 ID。
	buyerName := facts.BuyerID
	if store.Chats != nil && facts.ChatID != "" {
		// name、err 保存买家昵称查询结果与错误。
		if name, err := store.Chats.BuyerNicknameForAutomation(ctx, change.CookieID, facts.ChatID); err == nil && strings.TrimSpace(name) != "" {
			buyerName = strings.TrimSpace(name)
		}
	}
	// reason 汇总商品、买家、金额、订单尾号与新状态，便于值守快速判断。
	reason := fmt.Sprintf("商品「%s」买家 %s 金额 ¥%s，订单尾号 %s，新状态：%s",
		itemTitle, buyerName, amountOrUnknown(facts.Amount), orderTail(change.OrderID), statusLabel)
	// idempotencyKey 按订单号与归一化新状态稳定去重，防止多源更新重复通知。
	idempotencyKey := fmt.Sprintf("refund:%s:%s", change.OrderID, db.NormalizeOrderStatus(change.NewStatus))
	notifier.NotifyManualIntervention(ctx, "order_refund", change.CookieID, change.OrderID, facts.ItemID, facts.BuyerID,
		"订单退款/取消受理", reason, facts.ChatID, idempotencyKey)
}

// orderRefundFacts 保存通知正文所需的订单事实快照。
type orderRefundFacts struct {
	// ItemID 是订单关联的商品标识。
	ItemID string
	// BuyerID 是订单关联的买家标识。
	BuyerID string
	// Amount 是订单金额文本。
	Amount string
	// Quantity 是购买数量文本。
	Quantity string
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
