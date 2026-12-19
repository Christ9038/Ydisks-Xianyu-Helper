package adapter

import (
	"context"
	"fmt"
	"testing"
	"time"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// TestOrderRefreshStandardFallbackSkipsCleanupAndRemembersAccount 端到端验证：
// 1. 无商家权限时自动回退到 standard 接口并落库（跟踪中的订单补记 completed_at，新发现的历史订单不补记，已有值不覆盖）；
// 2. 回退路径直接跳过缺失订单清理，不误软删本地历史订单；
// 3. 账号记住回退状态，二次同步不再重复请求无权限的 merchant 接口；
// 4. 遇风控时绝不回退且立即终止本批次。
func TestOrderRefreshStandardFallbackSkipsCleanupAndRemembersAccount(t *testing.T) {
	// store、cleanup 是隔离的临时 SQLite 存储及释放函数。
	store, cleanup := newAdapterTestStore(t)
	t.Cleanup(cleanup)
	// ctx 是测试共用上下文。
	ctx := context.Background()

	// gateway 是带状态的模拟平台网关。
	gateway := mtopsim.New()
	// sellerCookie 是模拟个人号卖家的初始 Cookie。
	sellerCookie := gateway.AddAccount("50001", "个人卖家")
	gateway.SetMerchantSoldDenied("50001", true)
	// itemID 是测试商品标识。
	itemID := gateway.AddItem("50001", "测试商品", "15.00", false)
	// completedID 是已确认收货订单，验证 endTime 回填 completed_at。
	completedID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "60001", BuyerNick: "买家1", Amount: "15.00"})
	gateway.PayOrder(completedID)
	// wantCompletedAt 是平台返回的确认收货时间。
	wantCompletedAt := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	gateway.SetOrderCompletedAt(completedID, wantCompletedAt)
	gateway.ConfirmReceipt(completedID)

	// unseenID 是本地从未跟踪的已完成订单，不得补记确认收货时间。
	unseenID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "60003", BuyerNick: "买家3", Amount: "15.00"})
	gateway.PayOrder(unseenID)
	gateway.SetOrderCompletedAt(unseenID, wantCompletedAt)
	gateway.ConfirmReceipt(unseenID)

	// keepExistingID 是本地已记录 completed_at 的已完成订单，验证同步不会覆盖原有事件时间。
	keepExistingID := gateway.PlaceOrder(mtopsim.OrderInput{ItemID: itemID, BuyerID: "60002", BuyerNick: "买家2", Amount: "15.00"})
	gateway.PayOrder(keepExistingID)
	gateway.SetOrderCompletedAt(keepExistingID, wantCompletedAt)
	gateway.ConfirmReceipt(keepExistingID)

	// saveErr 是保存个人号测试账号的错误。
	if saveErr := store.Cookies.Save(ctx, "acc-personal", sellerCookie, 1); saveErr != nil {
		t.Fatalf("保存账号失败: %v", saveErr)
	}
	// historicalLocalID 模拟仅存在本地、不在 standard 窗口内的历史订单，回退路径不得软删除它。
	historicalLocalID := "9999999999999999001"
	// histUpsertErr 是写入本地历史订单时的错误。
	if histUpsertErr := store.Orders.Upsert(ctx, historicalLocalID, db.OrderUpsertOpts{
		CookieID: "acc-personal", ItemID: itemID, BuyerID: "60099", OrderStatus: "completed", Amount: "15.00",
	}); histUpsertErr != nil {
		t.Fatalf("写入本地历史订单失败: %v", histUpsertErr)
	}
	// trackedErr 是写入本地跟踪中订单的错误。
	if trackedErr := store.Orders.Upsert(ctx, completedID, db.OrderUpsertOpts{
		CookieID: "acc-personal", ItemID: itemID, BuyerID: "60001", OrderStatus: "shipped", Amount: "15.00",
	}); trackedErr != nil {
		t.Fatalf("写入跟踪中订单失败: %v", trackedErr)
	}
	// preservedTime 是预先写入本地的精确完成时间。
	preservedTime := "2026-12-16T08:00:00Z"
	// keepUpsertErr 是写入预置 completed_at 订单时的错误。
	if keepUpsertErr := store.Orders.Upsert(ctx, keepExistingID, db.OrderUpsertOpts{
		CookieID: "acc-personal", ItemID: itemID, BuyerID: "60002", OrderStatus: "shipped", Amount: "15.00",
	}); keepUpsertErr != nil {
		t.Fatalf("写入带 completed_at 订单失败: %v", keepUpsertErr)
	}
	// markErr 是按确认收货事件路径预置 completed_at 的错误。
	if _, markErr := store.DB.ExecContext(ctx, `UPDATE orders SET completed_at=? WHERE order_id=?`, preservedTime, keepExistingID); markErr != nil {
		t.Fatalf("预置 completed_at 失败: %v", markErr)
	}

	// client 是连接到模拟网关的真实 mtop.ClientImpl。
	client := gateway.Client()
	// runtime 是待测的订单运行时适配器。
	runtime := NewOrderRuntime(store, OrderRuntimeHooks{
		Client:          func() mtop.Client { return client },
		ClientAvailable: func() bool { return true },
	}, nil, nil)
	// repo 是订单持久化适配器。
	repo := NewOrderRepository(store)
	// svc 是完整订单刷新应用服务。
	svc := orderapp.NewRefreshService(repo, runtime, 20)

	// res1、err1 是第一次同步结果：应命中一次 merchant 无权限后回退 standard 成功。
	res1, err1 := svc.Refresh(ctx, 1, "acc-personal", "")
	if err1 != nil || res1.PartialFailure {
		t.Fatalf("首次回退同步应成功，res=%+v err=%v", res1, err1)
	}
	if res1.Summary.SoftDeleted != 0 {
		t.Fatalf("standard 回退路径必须跳过缺失清理，SoftDeleted=%d", res1.Summary.SoftDeleted)
	}
	// histOrder、histErr 验证本地历史订单未被软删除。
	histOrder, histErr := store.Orders.Get(ctx, historicalLocalID)
	if histErr != nil || histOrder == nil {
		t.Fatalf("本地历史订单不应被软删除: order=%+v err=%v", histOrder, histErr)
	}
	// syncedCompleted、syncedErr 验证 completed_at 已由 endTime 准确回填。
	syncedCompleted, syncedErr := store.Orders.Get(ctx, completedID)
	if syncedErr != nil || syncedCompleted.CompletedAt != wantCompletedAt.Format(time.RFC3339) {
		t.Fatalf("completed_at 回填错误: got=%q want=%q err=%v", syncedCompleted.CompletedAt, wantCompletedAt.Format(time.RFC3339), syncedErr)
	}
	// keptOrder、keptErr 验证已有 completed_at 未被覆盖。
	keptOrder, keptErr := store.Orders.Get(ctx, keepExistingID)
	if keptErr != nil || keptOrder.CompletedAt != preservedTime {
		t.Fatalf("已有 completed_at 不得被覆盖: got=%q want=%q err=%v", keptOrder.CompletedAt, preservedTime, keptErr)
	}
	// unseen、unseenErr 验证首次发现的历史订单未补记确认收货时间。
	unseen, unseenErr := store.Orders.Get(ctx, unseenID)
	if unseenErr != nil || unseen.CompletedAt != "" {
		t.Fatalf("新发现订单不应补记 completed_at: order=%+v err=%v", unseen, unseenErr)
	}
	// merchantCallsAfterFirst 记录第一次同步调用 merchant 接口的次数，应恰好为 1。
	merchantCallsAfterFirst := gateway.CallCount(mtopsim.APISoldOrders)
	if merchantCallsAfterFirst != 1 || gateway.CallCount(mtopsim.APISoldOrdersStandard) != 1 {
		t.Fatalf("首次同步调用次数异常: merchant=%d standard=%d", merchantCallsAfterFirst, gateway.CallCount(mtopsim.APISoldOrdersStandard))
	}

	// 第二次同步应直接走 standard，不再请求 merchant 接口。
	res2, err2 := svc.Refresh(ctx, 1, "acc-personal", "")
	if err2 != nil || res2.PartialFailure {
		t.Fatalf("二次同步应直接走 standard 成功，res=%+v err=%v", res2, err2)
	}
	if gateway.CallCount(mtopsim.APISoldOrders) != merchantCallsAfterFirst {
		t.Fatalf("已记住回退的账号不应再次请求 merchant 接口: merchant=%d", gateway.CallCount(mtopsim.APISoldOrders))
	}
	if gateway.CallCount(mtopsim.APISoldOrdersStandard) != 2 {
		t.Fatalf("二次同步应请求一次 standard 接口: standard=%d", gateway.CallCount(mtopsim.APISoldOrdersStandard))
	}
}

// TestOrderRuntimeStandardFallbackStopsOnRiskAndPageLimit 验证风控不触发回退、回退遇风控立即中止及页数上限保护。
func TestOrderRuntimeStandardFallbackStopsOnRiskAndPageLimit(t *testing.T) {
	t.Run("merchant_risk_never_falls_back", func(t *testing.T) {
		// gateway 是带状态模拟网关。
		gateway := mtopsim.New()
		// cookie 是风控账号的凭证。
		cookie := gateway.AddAccount("50002", "风控账号")
		gateway.SetRiskControl("50002", true)
		// client 是真实 MTOP 客户端。
		client := gateway.Client()
		// runtime 是订单运行时。
		runtime := NewOrderRuntime(nil, OrderRuntimeHooks{
			Client:          func() mtop.Client { return client },
			ClientAvailable: func() bool { return true },
		}, nil, nil)
		// _, err 是预期返回的风控错误。
		_, err := runtime.FetchSoldOrders(context.Background(), &orderapp.PlatformRuntimeData{ID: "acc-risk", Value: cookie})
		if err == nil || !mtop.IsRiskVerificationErr(err) {
			t.Fatalf("风控应原样终止并返回风控错误，err=%v", err)
		}
		if gateway.CallCount(mtopsim.APISoldOrdersStandard) != 0 {
			t.Fatalf("风控绝不应触发 standard 回退，standardCalls=%d", gateway.CallCount(mtopsim.APISoldOrdersStandard))
		}
	})

	t.Run("merchant_stops_at_age_cutoff", func(t *testing.T) {
		// calls 记录 merchant 分页调用次数。
		calls := 0
		// fake 返回一笔近期订单与一笔超出同步范围的订单，并声明还有下一页。
		fake := &standardFallbackTestClient{
			orderRuntimeMTopFake: &orderRuntimeMTopFake{},
			merchantFn: func(context.Context, string, int, int) (*mtop.SoldOrdersPage, error) {
				calls++
				return &mtop.SoldOrdersPage{NextPage: true, Items: []mtop.SoldOrder{
					{OrderID: "recent", CreatedAt: time.Now().UTC().Format(time.DateTime)},
					{OrderID: "older", CreatedAt: time.Now().UTC().Add(-61 * 24 * time.Hour).Format(time.DateTime)},
				}}, nil
			},
		}
		// runtime 是订单运行时。
		runtime := NewOrderRuntime(nil, OrderRuntimeHooks{
			Client:          func() mtop.Client { return fake },
			ClientAvailable: func() bool { return true },
		}, nil, nil)
		// res、err 保存截断后的结果与错误。
		res, err := runtime.FetchSoldOrders(context.Background(), &orderapp.PlatformRuntimeData{ID: "acc-merchant-age", Value: "unb=50005"})
		if err != nil || calls != 1 || len(res.Orders) != 1 || res.Orders[0].OrderID != "recent" || res.SkipMissingCleanup {
			t.Fatalf("应只保留近期订单、停止翻页且仍做范围内清理: calls=%d res=%+v err=%v", calls, res, err)
		}
	})

	t.Run("standard_stops_at_age_cutoff", func(t *testing.T) {
		// calls 记录回退分页调用次数。
		calls := 0
		// fake 返回一笔近期订单与一笔超出时间范围的订单，并声明还有下一页。
		fake := &standardFallbackTestClient{
			orderRuntimeMTopFake: &orderRuntimeMTopFake{},
			merchantFn: func(context.Context, string, int, int) (*mtop.SoldOrdersPage, error) {
				return nil, &mtop.MTopResponseError{API: "订单列表接口", Kind: mtop.MTopErrorSystem, Ret: []string{"PERMISSION_EXCEPTION::无权限访问"}}
			},
			standardFn: func(context.Context, string, int, int) (*mtop.SoldOrdersPage, error) {
				calls++
				return &mtop.SoldOrdersPage{NextPage: true, Items: []mtop.SoldOrder{
					{OrderID: "recent", CreatedAt: time.Now().UTC().Format(time.DateTime)},
					{OrderID: "ancient", CreatedAt: "2016-01-01 00:00:00"},
				}}, nil
			},
		}
		// runtime 是订单运行时。
		runtime := NewOrderRuntime(nil, OrderRuntimeHooks{
			Client:          func() mtop.Client { return fake },
			ClientAvailable: func() bool { return true },
		}, nil, nil)
		// res、err 保存截断后的结果与错误。
		res, err := runtime.FetchSoldOrders(context.Background(), &orderapp.PlatformRuntimeData{ID: "acc-age", Value: "unb=50004"})
		if err != nil || calls != 1 || len(res.Orders) != 1 || res.Orders[0].OrderID != "recent" {
			t.Fatalf("应只保留近期订单并停止翻页: calls=%d res=%+v err=%v", calls, res, err)
		}
	})

	t.Run("standard_page_limit_stops_loop", func(t *testing.T) {
		// calls 记录标准回退分页调用次数，确认受页数上限硬约束。
		calls := 0
		// fake 模拟 merchant 返回无权限、standard 始终返回 nextPage=true。
		fake := &standardFallbackTestClient{
			orderRuntimeMTopFake: &orderRuntimeMTopFake{},
			merchantFn: func(context.Context, string, int, int) (*mtop.SoldOrdersPage, error) {
				return nil, &mtop.MTopResponseError{
					API:  "订单列表接口",
					Kind: mtop.MTopErrorSystem,
					Ret:  []string{"PERMISSION_EXCEPTION::无权限访问"},
				}
			},
			standardFn: func(_ context.Context, _ string, pageNumber, _ int) (*mtop.SoldOrdersPage, error) {
				calls++
				return &mtop.SoldOrdersPage{
					Items:    []mtop.SoldOrder{{OrderID: fmt.Sprintf("ord-%d", pageNumber), OrderStatus: "pending_ship"}},
					NextPage: true,
				}, nil
			},
		}
		// runtime 是订单运行时。
		runtime := NewOrderRuntime(nil, OrderRuntimeHooks{
			Client:          func() mtop.Client { return fake },
			ClientAvailable: func() bool { return true },
		}, nil, nil)
		// res、err 保存达到页数上限后的返回结果与错误。
		res, err := runtime.FetchSoldOrders(context.Background(), &orderapp.PlatformRuntimeData{ID: "acc-limit", Value: "unb=50003"})
		if err != nil || len(res.Orders) != orderRuntimeMaxStandardSoldOrderPages || !res.SkipMissingCleanup {
			t.Fatalf("达到 standard 页数上限应正常结束并标记跳过清理: res=%+v err=%v", res, err)
		}
		if calls != orderRuntimeMaxStandardSoldOrderPages {
			t.Fatalf("分页次数=%d want=%d", calls, orderRuntimeMaxStandardSoldOrderPages)
		}
	})
}

// standardFallbackTestClient 同时实现 merchant 与 standard 已售订单接口，用于边界单测。
type standardFallbackTestClient struct {
	// orderRuntimeMTopFake 嵌入基础客户端占位实现。
	*orderRuntimeMTopFake
	// merchantFn 控制 merchant 接口返回。
	merchantFn func(context.Context, string, int, int) (*mtop.SoldOrdersPage, error)
	// standardFn 控制 standard 接口返回。
	standardFn func(context.Context, string, int, int) (*mtop.SoldOrdersPage, error)
}

// FetchSoldOrdersPage 转发至测试注入的 merchant 回调。
func (c *standardFallbackTestClient) FetchSoldOrdersPage(ctx context.Context, cookies string, pageNumber, pageSize int) (*mtop.SoldOrdersPage, error) {
	return c.merchantFn(ctx, cookies, pageNumber, pageSize)
}

// FetchStandardSoldOrdersPage 转发至测试注入的 standard 回调。
func (c *standardFallbackTestClient) FetchStandardSoldOrdersPage(ctx context.Context, cookies string, pageNumber, pageSize int) (*mtop.SoldOrdersPage, error) {
	return c.standardFn(ctx, cookies, pageNumber, pageSize)
}
