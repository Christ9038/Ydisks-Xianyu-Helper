package orders

import (
	"context"
	"errors"
	"testing"
)

// conversationRepoFake 是会话订单服务的内存替身。
type conversationRepoFake struct {
	// owned 表示账号是否归属当前用户。
	owned bool
	// ownedErr 是归属查询错误。
	ownedErr error
	// orders 是仓储返回的订单（已按创建时间倒序）。
	orders []Order
	// ordersErr 是订单查询错误。
	ordersErr error
	// items 是按商品标识返回的商品。
	items map[string]*ItemInfo
	// itemCalls 统计商品查询次数，验证缓存。
	itemCalls int
	// checks 是退款结论。
	checks map[string][]RefundCheck
	// checksErr 是退款结论查询错误。
	checksErr error
	// statuses 是按订单号返回的退款配置状态。
	statuses map[string]RefundAPIStatus
	// statusErr 是状态查询错误。
	statusErr error
	// gotLimit 记录订单查询上限。
	gotLimit int
}

// ExistsOwned 返回预设归属结果。
func (f *conversationRepoFake) ExistsOwned(context.Context, int64, string) (bool, error) {
	return f.owned, f.ownedErr
}

// ListConversationOrders 返回预设订单并记录上限。
func (f *conversationRepoFake) ListConversationOrders(_ context.Context, _, _ string, limit int) ([]Order, error) {
	f.gotLimit = limit
	return f.orders, f.ordersErr
}

// GetItem 返回预设商品；不存在时返回错误以验证错误被视为未同步。
func (f *conversationRepoFake) GetItem(_ context.Context, _, itemID string) (*ItemInfo, error) {
	f.itemCalls++
	if // item、found 是商品查询结果与是否命中。
	item, found := f.items[itemID]; found {
		return item, nil
	}
	return nil, errors.New("not found")
}

// ListRefundChecks 返回预设退款结论。
func (f *conversationRepoFake) ListRefundChecks(context.Context, int64, []string) (map[string][]RefundCheck, error) {
	return f.checks, f.checksErr
}

// OrderRefundAPIStatus 返回预设退款配置状态。
func (f *conversationRepoFake) OrderRefundAPIStatus(_ context.Context, _ int64, _, orderID string) (RefundAPIStatus, error) {
	return f.statuses[orderID], f.statusErr
}

// TestConversationServiceOrdersByMatchPriority 验证会话、商品、买家三级排序保持稳定，退款结论与商品按订单组装，商品查询被缓存。
func TestConversationServiceOrdersByMatchPriority(t *testing.T) {
	// repo 是包含四笔订单的替身。
	repo := &conversationRepoFake{owned: true,
		orders: []Order{
			{OrderID: "o1", ItemID: "i2", ChatID: "c-old"},
			{OrderID: "o2", ItemID: "i1", ChatID: "c-old"},
			{OrderID: "o3", ItemID: "i2", ChatID: "c1"},
			{OrderID: "o4", ItemID: "i3", ChatID: ""},
		},
		items:    map[string]*ItemInfo{"i1": {ItemID: "i1", ItemTitle: "当前商品", ItemPrice: "0.88"}, "i2": {ItemID: "i2"}},
		checks:   map[string][]RefundCheck{"o3": {{CardID: 1, Status: "refundable"}}},
		statuses: map[string]RefundAPIStatus{"o3": {APIDelivered: true, RefundConfigured: true}},
	}
	// result、err 是查询结果。
	result, err := NewConversationService(repo).List(context.Background(), ConversationQuery{UserID: 1, AccountID: " acc ", BuyerID: "b", ChatID: "c1", ItemID: "i1"})
	if err != nil {
		t.Fatal(err)
	}
	// ids 是排序后的订单号。
	ids := []string{}
	// entry 是当前订单。
	for _, entry := range result.Orders {
		ids = append(ids, entry.Order.OrderID+":"+entry.Match)
	}
	if len(ids) != 4 || ids[0] != "o3:chat" || ids[1] != "o2:item" || ids[2] != "o1:buyer" || ids[3] != "o4:buyer" {
		t.Fatalf("排序错误: %v", ids)
	}
	if result.Item == nil || result.Item.ItemPrice != "0.88" || repo.gotLimit != ConversationOrderLimit {
		t.Fatalf("商品卡片或上限错误: item=%+v limit=%d", result.Item, repo.gotLimit)
	}
	if !result.Orders[0].RefundAPI.RefundConfigured || len(result.Orders[0].RefundChecks) != 1 || result.Orders[1].RefundChecks == nil {
		t.Fatalf("退款结论组装错误: %+v", result.Orders)
	}
	if result.Orders[3].Item != nil || result.Orders[3].Order.ItemID != "i3" {
		t.Fatalf("商品读取失败应视为未同步: %+v", result.Orders[3])
	}
	if repo.itemCalls != 3 {
		t.Fatalf("同一商品应只查询一次，实际查询 %d 次", repo.itemCalls)
	}
}

// TestConversationServiceGuardsAndErrors 验证账号为空或越权返回 ErrForbidden、买家为空不查订单、各仓储错误向上返回。
func TestConversationServiceGuardsAndErrors(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	if // err 是未初始化服务的返回错误。
	_, err := (*ConversationService)(nil).List(ctx, ConversationQuery{}); err == nil {
		t.Fatal("未初始化服务应返回错误")
	}
	// service 使用无归属的替身。
	service := NewConversationService(&conversationRepoFake{})
	if // err 是空账号查询的返回错误。
	_, err := service.List(ctx, ConversationQuery{AccountID: ""}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("空账号应拒绝: %v", err)
	}
	if // err 是越权查询的返回错误。
	_, err := service.List(ctx, ConversationQuery{AccountID: "a", BuyerID: "b"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("越权应拒绝: %v", err)
	}
	// boom 是模拟的数据库错误。
	boom := errors.New("boom")
	if // err 是归属查询失败时的返回错误。
	_, err := NewConversationService(&conversationRepoFake{ownedErr: boom}).List(ctx, ConversationQuery{AccountID: "a"}); !errors.Is(err, boom) {
		t.Fatalf("归属错误应返回: %v", err)
	}
	// noBuyer 是买家为空时的结果。
	noBuyer, err := NewConversationService(&conversationRepoFake{owned: true, ordersErr: boom}).List(ctx, ConversationQuery{AccountID: "a"})
	if err != nil || noBuyer.Orders == nil || len(noBuyer.Orders) != 0 {
		t.Fatalf("买家为空时不应查询订单: %+v %v", noBuyer, err)
	}
	// cases 是三类仓储错误。
	cases := []*conversationRepoFake{
		{owned: true, ordersErr: boom},
		{owned: true, orders: []Order{{OrderID: "o"}}, checksErr: boom},
		{owned: true, orders: []Order{{OrderID: "o"}}, statusErr: boom},
	}
	// repo 是当前错误用例。
	for _, repo := range cases {
		if _, err = NewConversationService(repo).List(ctx, ConversationQuery{AccountID: "a", BuyerID: "b"}); !errors.Is(err, boom) {
			t.Fatalf("仓储错误应返回: %v", err)
		}
	}
}
