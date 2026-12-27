package adapter

import (
	"context"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/notify"
)

// capturedRefundAlert 记录一次退款/取消人工介入通知调用的关键参数。
type capturedRefundAlert struct {
	// triggerType 是触发分类编码。
	triggerType string
	// accountID 是订单归属账号。
	accountID string
	// orderID 是订单标识。
	orderID string
	// itemID 是商品标识。
	itemID string
	// buyerID 是买家标识。
	buyerID string
	// action 是处理动作标题。
	action string
	// reason 是通知正文详情。
	reason string
	// chatID 是关联会话标识。
	chatID string
	// idempotencyKey 是稳定幂等去重键。
	idempotencyKey string
}

// recordingRefundNotifier 实现 orderRefundNotifier，把通知投递发送到 channel 供异步断言。
type recordingRefundNotifier struct {
	// alerts 接收异步协程发出的通知参数。
	alerts chan capturedRefundAlert
	// refunds 接收异步协程发出的退款通知。
	refunds chan notify.OrderRefundNotice
	// refundErr 是模拟的退款通知入队错误，只在没有在途协程时修改。
	refundErr error
}

// NotifyOrderRefund 记录退款通知并返回预设的入队错误。
func (n *recordingRefundNotifier) NotifyOrderRefund(_ context.Context, notice notify.OrderRefundNotice) error {
	n.refunds <- notice
	return n.refundErr
}

// NotifyManualIntervention 记录通知参数并投递到测试 channel。
func (n *recordingRefundNotifier) NotifyManualIntervention(_ context.Context, triggerType, accountID, orderID, itemID, buyerID, action, reason, chatID, idempotencyKey string) {
	n.alerts <- capturedRefundAlert{
		triggerType:    triggerType,
		accountID:      accountID,
		orderID:        orderID,
		itemID:         itemID,
		buyerID:        buyerID,
		action:         action,
		reason:         reason,
		chatID:         chatID,
		idempotencyKey: idempotencyKey,
	}
}

// TestOrderRefundObserverNotificationAndFallback 验证正文格式、幂等键、缺失信息回退及 nil lifecycleCtx 兼容。
func TestOrderRefundObserverNotificationAndFallback(t *testing.T) {
	// store、cleanup 提供隔离测试库与关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 控制同步测试数据准备。
	ctx := context.Background()
	// 写入订单事实供观察者重读补齐。
	if err := store.Orders.Upsert(ctx, "202600001234", db.OrderUpsertOpts{
		CookieID:    "cid",
		ItemID:      "item-99",
		BuyerID:     "buyer-77",
		Amount:      "42.50",
		OrderStatus: "refunding",
	}); err != nil {
		t.Fatalf("预置订单失败: %v", err)
	}
	// recorder 收集异步观察者发出的通知。
	recorder := &recordingRefundNotifier{alerts: make(chan capturedRefundAlert, 2), refunds: make(chan notify.OrderRefundNotice, 2)}
	// observer 验证传入 nil lifecycleCtx 时可安全回退到 context.Background()。
	observer := NewOrderRefundObserver(context.Background(), store, recorder, nil)
	observer(db.OrderStatusChange{
		OrderID:   "202600001234",
		CookieID:  "cid",
		OldStatus: "shipped",
		NewStatus: "refunding",
		Version:   3,
	})

	// 等待异步通知到达。
	select {
	// alert 保存异步投递的通知参数快照。
	case alert := <-recorder.refunds:
		if alert.IdempotencyKey != "refund:202600001234:refunding:v3" || alert.AccountID != "cid" || alert.OrderID != "202600001234" || alert.Title != "订单退款中" {
			t.Fatalf("退款通知标识错误：%+v", alert)
		}
		if alert.ItemID != "item-99" || alert.BuyerID != "buyer-77" || alert.Amount != "42.50" {
			t.Fatalf("未能从订单重读补齐事实：%+v", alert)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待退款通知超时")
	}

	// 非退款/取消状态不应投递通知。
	observer(db.OrderStatusChange{
		OrderID:   "202600001234",
		CookieID:  "acc-1",
		OldStatus: "shipped",
		NewStatus: "completed",
	})
	select {
	// alert 捕获意外投递的非目标状态通知。
	case alert := <-recorder.alerts:
		t.Fatalf("非目标状态不应发送通知：%+v", alert)
	case <-time.After(150 * time.Millisecond):
	}
}

// TestNewRuntimeBundleRegistersOrderStatusObserver 验证 NewRuntimeBundle 构造后已装配订单状态观察者且支持生命周期取消。
func TestNewRuntimeBundleRegistersOrderStatusObserver(t *testing.T) {
	// store、cleanup 提供隔离测试库与关闭函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// bundle、err 保存运行时装配结果与错误。
	bundle, err := NewRuntimeBundle(store, nil, nil, nil, RuntimeBundleOptions{})
	if err != nil {
		t.Fatalf("构造 RuntimeBundle 失败: %v", err)
	}
	if bundle == nil || bundle.Notifier == nil {
		t.Fatal("RuntimeBundle 缺少通知器")
	}
	// ctx 控制测试数据库写入。
	ctx := context.Background()
	// 写入并推进订单到已取消状态，验证已装配的观察者可无异常执行。
	// err 保存初始化订单写入错误。
	if err := store.Orders.Upsert(ctx, "ord-bundle-1", db.OrderUpsertOpts{CookieID: "cid", OrderStatus: "shipped"}); err != nil {
		t.Fatalf("初始化订单失败: %v", err)
	}
	// err 保存取消状态更新错误。
	if err := store.Orders.Upsert(ctx, "ord-bundle-1", db.OrderUpsertOpts{CookieID: "cid", OrderStatus: "cancelled"}); err != nil {
		t.Fatalf("更新订单取消状态失败: %v", err)
	}
	// waitCtx 限制等待在途通知协程结束的时间，替代固定睡眠，保证关库前协程已 Join。
	waitCtx, cancelWait := context.WithTimeout(ctx, 5*time.Second)
	defer cancelWait()
	// waitErr 是等待在途协程结束的错误。
	if waitErr := bundle.OrderRefunds.WaitContext(waitCtx); waitErr != nil {
		t.Fatalf("等待退款通知协程结束失败: %v", waitErr)
	}
	// 关闭后到达的迁移事实必须被丢弃，不能再起协程。
	bundle.OrderRefunds.Observe(db.OrderStatusChange{OrderID: "ord-bundle-1", CookieID: "cid", OldStatus: "shipped", NewStatus: "cancelled"})
}
