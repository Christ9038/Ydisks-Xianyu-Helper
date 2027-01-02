package automation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// TestPaidSessionBuyerRole 验证本地买家证据在规则匹配和订单事实落库之前阻断付款事件。
func TestPaidSessionBuyerRole(t *testing.T) {
	// store、cleanup 提供独立 SQLite 仓储和清理方法。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 限定本用例的会话和自动化数据库操作。
	ctx := context.Background()
	// session 是与当前账号、会话和商品绑定的买家会话夹具。
	session := db.ChatSession{CookieID: "cid", ChatID: "chat", ItemID: "item", BuyerID: "seller-uid"}
	// writeErr 保存会话创建结果，创建失败会使后续角色核验失去证据。
	if writeErr := store.Chats.UpsertSession(ctx, session); writeErr != nil {
		t.Fatal(writeErr)
	}
	// roleErr 保存平台会话角色写入结果，测试只使用本地参与者标识。
	if roleErr := store.Chats.UpdateSessionRole(ctx, "cid", "chat", "item", "buyer", "buyer-uid", "seller-uid", "platform_session"); roleErr != nil {
		t.Fatal(roleErr)
	}
	// center 使用真实的自动化入口和本地仓储，未接入平台发送器。
	center := New(store, nil, nil)
	// task 模拟会话证明是买家、交易事件却标注为卖家的付款消息。
	task := Task{Source: "ws", TriggerType: TriggerOrderPaid, OrderRole: OrderRoleSeller, AccountID: "cid", ChatID: "chat", ItemID: "item", OrderID: "test-paid-order"}
	// handleErr 保存自动化入口的处理结果，拒绝买家属于正常跳过。
	if handleErr := center.HandleTask(ctx, task); handleErr != nil {
		t.Fatal(handleErr)
	}
	// readErr 保存订单读取结果，预期没有为该副本创建卖家订单。
	if _, readErr := store.Orders.Get(ctx, task.OrderID); !errors.Is(readErr, db.ErrNotFound) {
		t.Fatalf("买家付款事件不应写入卖家订单，读取结果: %v", readErr)
	}
	// reason 是审计中用于区分买家跳过和未匹配规则的原因。
	var reason string
	// auditErr 保存跳过记录读取结果。
	if auditErr := store.DB.QueryRowContext(ctx, `SELECT reason FROM automation_audit_events WHERE order_id=? AND status='skipped'`, task.OrderID).Scan(&reason); auditErr != nil {
		t.Fatal(auditErr)
	}
	if !strings.Contains(reason, "buyer_session_role") {
		t.Fatalf("审计未记录已确认的买家身份: %q", reason)
	}
	// otherItem 是同一会话的另一件商品，已有角色结论不能跨商品沿用。
	otherItem := task
	otherItem.ItemID = "other-item"
	// allowed、gateErr 保存另一商品仍按卖家事件处理的结论。
	if _, allowed, _, gateErr := center.authorizeWebSocketSellerTask(ctx, otherItem); !allowed || gateErr != nil {
		t.Fatalf("不同商品不应被阻断: %v", gateErr)
	}
	// schedulerTask 是按订单记录恢复的任务，WebSocket 会话门禁不处理这个来源。
	schedulerTask := task
	schedulerTask.Source = "scheduler"
	// allowed、gateErr 保存调度器路径的既有门禁结果。
	if _, allowed, _, gateErr := center.authorizeWebSocketSellerTask(ctx, schedulerTask); !allowed || gateErr != nil {
		t.Fatalf("调度器任务不应被会话门禁阻断: %v", gateErr)
	}
	// unknownTask 是会话已知为买家、付款事件缺少角色的副本。
	unknownTask := task
	unknownTask.OrderRole = OrderRoleUnknown
	// allowed、reason、gateErr 保存未知角色在读取订单事实前被买家门禁收口的结论。
	if _, allowed, reason, gateErr := center.authorizeWebSocketSellerTask(ctx, unknownTask); allowed || reason != "buyer_session_role" || gateErr != nil {
		t.Fatalf("缺少事件角色的买家副本未被阻断: %t %q %v", allowed, reason, gateErr)
	}
	execGapSQL(t, store, `ALTER TABLE chat_sessions RENAME TO chat_sessions_gap_hidden`)
	// allowed、gateErr 保存角色读取故障时停止规则匹配的结果。
	if _, allowed, _, gateErr := center.authorizeWebSocketSellerTask(ctx, task); allowed || gateErr == nil || !strings.Contains(gateErr.Error(), "核对付款事件会话角色") {
		t.Fatalf("角色查询失败时应返回错误: %t %v", allowed, gateErr)
	}
}
