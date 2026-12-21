// order_status_notifier.go 把 db 层的订单状态迁移观察者适配为退款/取消通知。
// 观察者在订单写入提交成功后回调，通知准备（重读订单事实、查商品标题、查买家昵称、
// 入队通知渠道）全部放在独立协程中执行，避免阻塞或影响订单写入主链路。
package adapter

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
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

// NewOrderRefundObserver 构造订单退款/取消迁移观察者。
// lifecycleCtx 控制进程生命周期，传 nil 时回退为 context.Background()；
// 回调在独立协程内重读订单补充展示信息后经 NotifyManualIntervention(triggerType=order_refund)
// 投递到已绑定通知渠道，幂等键 refund:<orderID>:<归一化新状态> 防止推送与同步扫描重复告警。
func NewOrderRefundObserver(lifecycleCtx context.Context, store *db.Store, notifier orderRefundNotifier, logger *slog.Logger) db.OrderStatusObserver {
	// baseCtx 保存派生通知超时的父上下文；未传入生命周期上下文时回退后台上下文。
	baseCtx := lifecycleCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	return func(change db.OrderStatusChange) {
		if notifier == nil || store == nil {
			return
		}
		// notifyCtx、cancel 为通知准备提供独立超时预算，避免阻塞订单写入调用方。
		notifyCtx, cancel := context.WithTimeout(baseCtx, orderStatusNotificationTimeout)
		go func() {
			defer cancel()
			defer func() {
				// recovered 捕获通知准备中的意外异常，防止拖垮主进程。
				if recovered := recover(); recovered != nil && logger != nil {
					logger.Error("退款/取消通知协程异常", "order_id", logsafe.ID(change.OrderID), "panic", recovered)
				}
			}()
			sendOrderRefundNotification(notifyCtx, store, notifier, logger, change)
		}()
	}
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
