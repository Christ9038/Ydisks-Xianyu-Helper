package automation

import (
	"context"
	"errors"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// sequenceAPICardFetcher 按调用序号依次返回预设的 API 取卡结果与错误，用于离线模拟多张取卡部分失败或 HTTP 422 拒绝场景。
type sequenceAPICardFetcher struct {
	// results 按每次调用顺序存放模拟的 API 取卡结果。
	results []APICardResult
	// errs 按每次调用顺序存放模拟的 API 取卡错误。
	errs []error
	// calls 记录 Fetch 被实际调用的次数，用于断言不发生重复取卡。
	calls int
}

// Fetch 返回当前序号对应的预设 API 取卡结果并递增调用计数，不访问真实网络。
func (f *sequenceAPICardFetcher) Fetch(_ context.Context, _ APICardRequest) (APICardResult, error) {
	// index 是本次调用在预设序列中的零基下标。
	index := f.calls
	f.calls++
	// result 保存本次调用返回的 API 取卡结果。
	var result APICardResult
	// fetchErr 保存本次调用返回的模拟取卡错误。
	var fetchErr error
	if index < len(f.results) {
		result = f.results[index]
	}
	if index < len(f.errs) {
		fetchErr = f.errs[index]
	}
	return result, fetchErr
}

// latestRunByOrder 读取指定订单最近一次自动化运行记录，供回归测试断言终态与游标位置。
func latestRunByOrder(t *testing.T, store *db.Store, orderID string) *db.AutomationRun {
	t.Helper()
	// runID 保存查询到的最新自动化运行主键。
	var runID int64
	// scanErr 保存按订单查询运行主键时的数据库错误。
	if scanErr := store.DB.QueryRowContext(context.Background(), `SELECT id FROM automation_runs WHERE order_id=? ORDER BY id DESC LIMIT 1`, orderID).Scan(&runID); scanErr != nil {
		t.Fatalf("读取订单 %s 运行主键失败: %v", orderID, scanErr)
	}
	// run、getErr 分别保存完整运行记录与读取错误。
	run, getErr := store.Automation.GetRun(context.Background(), runID)
	if getErr != nil {
		t.Fatalf("读取运行 %d 失败: %v", runID, getErr)
	}
	return run
}

// auditEventsForOrder 筛选指定订单的全部自动化审计事件，按写入顺序返回。
func auditEventsForOrder(t *testing.T, store *db.Store, orderID string) []db.AutomationAuditEvent {
	t.Helper()
	// matched 收集属于目标订单的审计事件。
	matched := make([]db.AutomationAuditEvent, 0)
	// event 是时间线中的单条审计记录。
	for _, event := range auditTimeline(t, store) {
		if event.OrderID == orderID {
			matched = append(matched, event)
		}
	}
	return matched
}

// TestTemplatePartialAPIFailureBlocksConfirmShipment 验证模板模式 N=2 第 1 张 API 取卡成功、第 2 张 HTTP 500 失败时，
// 无论模板是否已发出前置问候消息，都不得执行确认发货，订单保持待发货且运行转人工核对。
func TestTemplatePartialAPIFailureBlocksConfirmShipment(t *testing.T) {
	// cases 覆盖单条卡密模板和含前置问候语的两条消息模板。
	cases := []struct {
		// name 是子用例名称。
		name string
		// messages 是发货模板按顺序发送的消息列表。
		messages []string
		// wantSentTexts 是失败前允许发送给买家的非卡密前置消息条数。
		wantSentTexts int
	}{
		{name: "单消息模板部分取卡失败", messages: []string{"您的卡密：\n{{cards.code}}"}, wantSentTexts: 0},
		{name: "含前置问候模板部分取卡失败", messages: []string{"正在为您提取卡密，请稍候", "您的卡密：\n{{cards.code}}"}, wantSentTexts: 1},
	}

	// tc 是当前待验证的模板部分失败用例。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// store、cleanup 保存隔离测试数据库及其清理函数。
			store, cleanup := newAutomationTestStore(t)
			defer cleanup()
			// ctx 是测试内同步执行的根上下文。
			ctx := context.Background()
			// admin、adminErr 保存夹具管理员用户及读取错误。
			admin, adminErr := store.Users.GetByUsername(ctx, "admin")
			if adminErr != nil {
				t.Fatal(adminErr)
			}
			// autoConfirm、autoConsign 开启账号自动发货与自动确认发货，以验证失败保护来自发货完整性门禁。
			autoConfirm, autoConsign := true, true
			// _, settingsErr 保存更新账号开关的数据库错误。
			if _, settingsErr := store.Cookies.UpdateSettings(ctx, "cid", db.AccountSettingsUpdate{UserID: admin.ID, AutoConfirm: &autoConfirm, AutoConsign: &autoConsign}); settingsErr != nil {
				t.Fatal(settingsErr)
			}
			// cardID、cardErr 保存模拟 API 卡密组主键与创建错误。
			cardID, cardErr := store.Cards.Create(ctx, &db.CardFull{Name: "mock-api-n2", Type: "api", APIConfig: `{"url":"https://mock.invalid/order"}`, Enabled: true, UserID: admin.ID})
			if cardErr != nil {
				t.Fatal(cardErr)
			}
			// templateID、templateErr 保存发货模板主键与创建错误。
			templateID, templateErr := store.DeliveryTemplates.Create(ctx, db.DeliveryTemplateInput{UserID: admin.ID, Name: "tpl-n2", Enabled: true, Messages: tc.messages})
			if templateErr != nil {
				t.Fatal(templateErr)
			}
			// _, ruleErr 保存创建付款发货规则时的错误。
			if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
				UserID: admin.ID, CookieID: "cid", ItemID: "item-n2", Name: "rule-n2", TriggerType: TriggerOrderPaid, Enabled: true,
				Actions: []db.AutomationActionInput{
					{ActionType: ActionSendTemplate, DeliveryTemplateID: templateID, ConfigJSON: `{}`, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: cardID, DeliveryCount: 1}}, Enabled: true, SortOrder: 1},
					{ActionType: ActionConfirmShipment, Enabled: true, SortOrder: 2},
				},
			}); ruleErr != nil {
				t.Fatal(ruleErr)
			}
			// orderID 是当前用例的模拟订单号。
			orderID := "order-n2-" + tc.name
			// upsertErr 保存写入待发货订单夹具时的错误。
			if upsertErr := store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{ItemID: "item-n2", BuyerID: "buyer-n2", CookieID: "cid", ChatID: "chat-n2", OrderStatus: "pending_ship", Quantity: "2", Amount: "199.00"}); upsertErr != nil {
				t.Fatal(upsertErr)
			}
			// fetcher 模拟第 1 张取卡成功、第 2 张返回 HTTP 500。
			fetcher := &sequenceAPICardFetcher{
				results: []APICardResult{{Content: "MOCK-CARD-1"}, {Dispatched: true}},
				errs:    []error{nil, errors.New("API 发货请求返回 HTTP 500")},
			}
			// platform 模拟闲鱼确认发货接口并记录调用次数。
			platform := &fakeMTop{consignOk: true, consignRet: []string{"SUCCESS::调用成功"}}
			// sender 模拟在线聊天发送器并记录实际发出的消息正文。
			sender := &testSender{}
			// center 是装配了模拟平台与模拟取卡器的自动化中心。
			center := NewWithDependencies(store, testSenderProvider{sender: sender}, nil, CenterDependencies{MTop: platform, APICardFetcher: fetcher})

			// handleErr 是付款事件处理的返回错误，部分失败必须非空。
			handleErr := center.HandleTask(ctx, Task{Source: "ws", AccountID: "cid", OrderRole: OrderRoleSeller, TriggerType: TriggerOrderPaid, OrderID: orderID, ItemID: "item-n2", BuyerID: "buyer-n2", ChatID: "chat-n2", Quantity: "2", Amount: "199.00"})
			if handleErr == nil {
				t.Fatal("N=2 部分取卡失败必须返回错误")
			}
			if fetcher.calls != 2 || len(sender.texts) != tc.wantSentTexts {
				t.Fatalf("取卡或发送次数异常: fetchCalls=%d texts=%v", fetcher.calls, sender.texts)
			}
			// sentText 是已发送给买家的单条消息，必须不含未取齐的卡密正文。
			for _, sentText := range sender.texts {
				if strings.Contains(sentText, "MOCK-CARD-1") {
					t.Fatalf("部分取卡失败时不得向买家发出卡密: %q", sentText)
				}
			}
			if platform.consignCalls != 0 {
				t.Fatalf("部分取卡失败时不得确认发货: consignCalls=%d", platform.consignCalls)
			}
			// order、orderErr 保存执行后的本地订单事实与读取错误。
			order, orderErr := store.Orders.Get(ctx, orderID)
			if orderErr != nil || order.OrderStatus != "pending_ship" || order.SystemShipped {
				t.Fatalf("订单应保持待发货且未标记系统发货: order=%+v err=%v", order, orderErr)
			}
			// sales、salesErr 保存该订单的 API 卡密台账与读取错误，首张已取卡密应保留为待核对。
			sales, salesErr := store.Cards.ListSaleRecordsByOrder(ctx, admin.ID, orderID)
			if salesErr != nil || len(sales) != 1 || sales[0].Status != db.SaleStatusReserved {
				t.Fatalf("首张已取卡密应保留为 reserved: sales=%+v err=%v", sales, salesErr)
			}
			// run 是执行结束后的运行快照，必须停留在游标 0 并转人工核对。
			run := latestRunByOrder(t, store, orderID)
			if run.Status != "needs_review" || run.ActionCursor != 0 {
				t.Fatalf("运行应转人工核对且游标不推进: status=%s cursor=%d", run.Status, run.ActionCursor)
			}
		})
	}
}

// TestTemplateHTTP422NoRetryAfterGreetingBlocksConfirmShipment 验证 N=1 发货模板先发出前置说明消息后，
// API 返回 HTTP 422（Dispatched=false / no_retry）且 0 张卡密取得时，绝不放行确认发货，订单不标 shipped 且运行进入 needs_review。
func TestTemplateHTTP422NoRetryAfterGreetingBlocksConfirmShipment(t *testing.T) {
	// store、cleanup 保存隔离测试数据库及其清理函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试内同步执行的根上下文。
	ctx := context.Background()
	// admin、adminErr 保存夹具管理员用户及读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// autoConfirm、autoConsign 同时开启，确保拦截不依赖关闭账号级确认开关。
	autoConfirm, autoConsign := true, true
	// _, settingsErr 保存更新账号开关的数据库错误。
	if _, settingsErr := store.Cookies.UpdateSettings(ctx, "cid", db.AccountSettingsUpdate{UserID: admin.ID, AutoConfirm: &autoConfirm, AutoConsign: &autoConsign}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	// cardID、cardErr 保存模拟 API 卡密组主键与创建错误。
	cardID, cardErr := store.Cards.Create(ctx, &db.CardFull{Name: "mock-api-422", Type: "api", APIConfig: `{"url":"https://mock.invalid/order"}`, Enabled: true, UserID: admin.ID})
	if cardErr != nil {
		t.Fatal(cardErr)
	}
	// templateID、templateErr 保存含前置问候语的发货模板主键与创建错误。
	templateID, templateErr := store.DeliveryTemplates.Create(ctx, db.DeliveryTemplateInput{UserID: admin.ID, Name: "tpl-422", Enabled: true, Messages: []string{"感谢购买，正在提取卡密", "您的卡密：{{cards.code}}"}})
	if templateErr != nil {
		t.Fatal(templateErr)
	}
	// _, ruleErr 保存创建付款发货规则时的错误。
	if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", ItemID: "item-422", Name: "rule-422", TriggerType: TriggerOrderPaid, Enabled: true,
		Actions: []db.AutomationActionInput{
			{ActionType: ActionSendTemplate, DeliveryTemplateID: templateID, ConfigJSON: `{}`, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: cardID, DeliveryCount: 1}}, Enabled: true, SortOrder: 1},
			{ActionType: ActionConfirmShipment, Enabled: true, SortOrder: 2},
		},
	}); ruleErr != nil {
		t.Fatal(ruleErr)
	}
	// orderID 是模拟 422 拒绝场景的订单号。
	orderID := "order-n1-422"
	// upsertErr 保存写入待发货订单夹具时的错误。
	if upsertErr := store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{ItemID: "item-422", BuyerID: "buyer-422", CookieID: "cid", ChatID: "chat-422", OrderStatus: "pending_ship", Quantity: "1", Amount: "350.00"}); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// fetcher 模拟 API 返回 HTTP 422 且请求未产生远端出卡副作用（Dispatched=false）。
	fetcher := &sequenceAPICardFetcher{
		results: []APICardResult{{Dispatched: false}},
		errs:    []error{errors.New("API 发货请求返回 HTTP 422")},
	}
	// platform 模拟闲鱼确认发货接口并记录调用次数。
	platform := &fakeMTop{consignOk: true, consignRet: []string{"SUCCESS::调用成功"}}
	// sender 模拟在线聊天发送器并记录实际发出的消息正文。
	sender := &testSender{}
	// center 是装配了模拟平台与模拟取卡器的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: sender}, nil, CenterDependencies{MTop: platform, APICardFetcher: fetcher})

	// handleErr 是付款事件处理的返回错误，应包含人工核对与禁止自动重试标记。
	handleErr := center.HandleTask(ctx, Task{Source: "ws", AccountID: "cid", OrderRole: OrderRoleSeller, TriggerType: TriggerOrderPaid, OrderID: orderID, ItemID: "item-422", BuyerID: "buyer-422", ChatID: "chat-422", Quantity: "1", Amount: "350.00"})
	if !errors.Is(handleErr, errAutomationNeedsReview) || !strings.Contains(handleErr.Error(), db.NoRetryErrorPrefix) {
		t.Fatalf("应返回 needs_review 且保留 no_retry 标记: %v", handleErr)
	}
	if len(sender.texts) != 1 || platform.consignCalls != 0 {
		t.Fatalf("仅前置消息可发出且确认发货必须为 0 次: texts=%v consignCalls=%d", sender.texts, platform.consignCalls)
	}
	// order、orderErr 保存执行后的本地订单事实与读取错误。
	order, orderErr := store.Orders.Get(ctx, orderID)
	if orderErr != nil || order.OrderStatus != "pending_ship" || order.SystemShipped {
		t.Fatalf("0 张取卡不得标记已发货: order=%+v err=%v", order, orderErr)
	}
	// sales、salesErr 保存该订单的卡密台账与读取错误，HTTP 422 不得生成任何取卡记录。
	sales, salesErr := store.Cards.ListSaleRecordsByOrder(ctx, admin.ID, orderID)
	if salesErr != nil || len(sales) != 0 {
		t.Fatalf("HTTP 422 不得产生售出台账: sales=%+v err=%v", sales, salesErr)
	}
	// run 是执行结束后的运行快照，必须进入 needs_review 且游标停留在 0。
	run := latestRunByOrder(t, store, orderID)
	if run.Status != "needs_review" || run.ActionCursor != 0 {
		t.Fatalf("运行应停留在游标 0 并进入人工核对: status=%s cursor=%d", run.Status, run.ActionCursor)
	}
	// event 是该订单的审计记录，绝不能出现确认发货动作。
	for _, event := range auditEventsForOrder(t, store, orderID) {
		if event.ActionType == ActionConfirmShipment {
			t.Fatalf("0 张取卡失败链路不得触发确认发货审计: %+v", event)
		}
	}
}

// TestDirectSendCardPartialDeliveryBlocksConfirmShipment 验证直接 send_card 模式下 N=2 仅发出第 1 张、第 2 张失败时不得确认整单发货。
func TestDirectSendCardPartialDeliveryBlocksConfirmShipment(t *testing.T) {
	// store、cleanup 保存隔离测试数据库及其清理函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试内同步执行的根上下文。
	ctx := context.Background()
	// admin、adminErr 保存夹具管理员用户及读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// autoConfirm、autoConsign 同时开启。
	autoConfirm, autoConsign := true, true
	// _, settingsErr 保存更新账号开关的数据库错误。
	if _, settingsErr := store.Cookies.UpdateSettings(ctx, "cid", db.AccountSettingsUpdate{UserID: admin.ID, AutoConfirm: &autoConfirm, AutoConsign: &autoConsign}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	// cardID、cardErr 保存仅有一份库存的批量卡密组主键与创建错误。
	cardID, cardErr := store.Cards.Create(ctx, &db.CardFull{Name: "direct-partial-data", Type: "data", DataContent: "ONLY-ONE-CODE", Enabled: true, UserID: admin.ID})
	if cardErr != nil {
		t.Fatal(cardErr)
	}
	// _, ruleErr 保存创建直接发卡规则时的错误。
	if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", ItemID: "item-direct", Name: "rule-direct", TriggerType: TriggerOrderPaid, Enabled: true,
		Actions: []db.AutomationActionInput{
			{ActionType: ActionSendCard, CardID: cardID, DeliveryCount: 1, ConfigJSON: `{}`, Enabled: true, SortOrder: 1},
			{ActionType: ActionConfirmShipment, Enabled: true, SortOrder: 2},
		},
	}); ruleErr != nil {
		t.Fatal(ruleErr)
	}
	// orderID 是数量为 2 的模拟订单号。
	orderID := "order-direct-partial"
	// upsertErr 保存写入待发货订单夹具时的错误。
	if upsertErr := store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{ItemID: "item-direct", BuyerID: "buyer-direct", CookieID: "cid", ChatID: "chat-direct", OrderStatus: "pending_ship", Quantity: "2", Amount: "100.00"}); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// platform 模拟闲鱼确认发货接口并记录调用次数。
	platform := &fakeMTop{consignOk: true, consignRet: []string{"SUCCESS::调用成功"}}
	// sender 模拟在线聊天发送器并记录实际发出的卡密正文。
	sender := &testSender{}
	// center 是装配了模拟平台的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: sender}, nil, CenterDependencies{MTop: platform})

	// handleErr 是付款事件处理的返回错误，部分发卡必须转人工核对。
	handleErr := center.HandleTask(ctx, Task{Source: "ws", AccountID: "cid", OrderRole: OrderRoleSeller, TriggerType: TriggerOrderPaid, OrderID: orderID, ItemID: "item-direct", BuyerID: "buyer-direct", ChatID: "chat-direct", Quantity: "2", Amount: "100.00"})
	if !errors.Is(handleErr, errAutomationNeedsReview) || len(sender.texts) != 1 || platform.consignCalls != 0 {
		t.Fatalf("部分发卡不得确认发货: err=%v texts=%v consignCalls=%d", handleErr, sender.texts, platform.consignCalls)
	}
	// order、orderErr 保存执行后的本地订单事实与读取错误。
	order, orderErr := store.Orders.Get(ctx, orderID)
	if orderErr != nil || order.OrderStatus != "pending_ship" || order.SystemShipped {
		t.Fatalf("部分发卡订单应保持待发货: order=%+v err=%v", order, orderErr)
	}
	// run 是执行结束后的运行快照。
	run := latestRunByOrder(t, store, orderID)
	if run.Status != "needs_review" || run.ActionCursor != 0 || run.SentCount != 1 {
		t.Fatalf("部分发卡运行状态异常: status=%s cursor=%d sent=%d", run.Status, run.ActionCursor, run.SentCount)
	}
}

// TestAccountAutoConsignOffSkipsExplicitConfirmShipmentWithAudit 验证账号关闭 auto_consign 时，
// 即使商品规则显式启用 confirm_shipment 动作，也不调用 MTOP、不改本地订单为已发货，且审计记录为 skipped 而非误导性的 action_succeeded。
func TestAccountAutoConsignOffSkipsExplicitConfirmShipmentWithAudit(t *testing.T) {
	// store、cleanup 保存隔离测试数据库及其清理函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是测试内同步执行的根上下文。
	ctx := context.Background()
	// admin、adminErr 保存夹具管理员用户及读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// autoConfirm 开启自动发货，autoConsign 关闭账号级自动确认发货。
	autoConfirm, autoConsign := true, false
	// _, settingsErr 保存更新账号开关的数据库错误。
	if _, settingsErr := store.Cookies.UpdateSettings(ctx, "cid", db.AccountSettingsUpdate{UserID: admin.ID, AutoConfirm: &autoConfirm, AutoConsign: &autoConsign}); settingsErr != nil {
		t.Fatal(settingsErr)
	}
	// cardID、cardErr 保存测试文本卡密组主键与创建错误。
	cardID, cardErr := store.Cards.Create(ctx, &db.CardFull{Name: "auto-consign-off-card", Type: "text", TextContent: "MOCK-TEXT-CODE", Enabled: true, UserID: admin.ID})
	if cardErr != nil {
		t.Fatal(cardErr)
	}
	// templateID、templateErr 保存发货模板主键与创建错误。
	templateID, templateErr := store.DeliveryTemplates.Create(ctx, db.DeliveryTemplateInput{UserID: admin.ID, Name: "tpl-consign-off", Enabled: true, Messages: []string{"您的卡密：{{cards.code}}"}})
	if templateErr != nil {
		t.Fatal(templateErr)
	}
	// _, ruleErr 保存显式启用 confirm_shipment 的商品规则创建错误。
	if _, ruleErr := store.Automation.Create(ctx, db.AutomationRuleInput{
		UserID: admin.ID, CookieID: "cid", ItemID: "item-consign-off", Name: "rule-consign-off", TriggerType: TriggerOrderPaid, Enabled: true,
		Actions: []db.AutomationActionInput{
			{ActionType: ActionSendTemplate, DeliveryTemplateID: templateID, ConfigJSON: `{}`, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: cardID, DeliveryCount: 1}}, Enabled: true, SortOrder: 1},
			{ActionType: ActionConfirmShipment, Enabled: true, SortOrder: 2},
		},
	}); ruleErr != nil {
		t.Fatal(ruleErr)
	}
	// orderID 是被测订单号。
	orderID := "order-consign-off"
	// upsertErr 保存写入待发货订单夹具时的错误。
	if upsertErr := store.Orders.Upsert(ctx, orderID, db.OrderUpsertOpts{ItemID: "item-consign-off", BuyerID: "buyer-off", CookieID: "cid", ChatID: "chat-off", OrderStatus: "pending_ship", Quantity: "1", Amount: "88.00"}); upsertErr != nil {
		t.Fatal(upsertErr)
	}
	// platform 模拟闲鱼确认发货接口并记录调用次数。
	platform := &fakeMTop{consignOk: true, consignRet: []string{"SUCCESS::调用成功"}}
	// sender 模拟在线聊天发送器并记录实际发出的卡密正文。
	sender := &testSender{}
	// center 是装配了模拟平台的自动化中心。
	center := NewWithDependencies(store, testSenderProvider{sender: sender}, nil, CenterDependencies{MTop: platform})

	// handleErr 是付款事件处理的返回错误，应成功完成发卡并跳过确认发货。
	if handleErr := center.HandleTask(ctx, Task{Source: "ws", AccountID: "cid", OrderRole: OrderRoleSeller, TriggerType: TriggerOrderPaid, OrderID: orderID, ItemID: "item-consign-off", BuyerID: "buyer-off", ChatID: "chat-off", Quantity: "1", Amount: "88.00"}); handleErr != nil {
		t.Fatalf("付款自动发货应成功: %v", handleErr)
	}
	if len(sender.texts) != 1 || platform.consignCalls != 0 {
		t.Fatalf("应正常发出卡密且不调用 MTOP 确认发货: texts=%v consignCalls=%d", sender.texts, platform.consignCalls)
	}
	// order、orderErr 保存执行后的本地订单事实与读取错误。
	order, orderErr := store.Orders.Get(ctx, orderID)
	if orderErr != nil || order.OrderStatus != "pending_ship" || order.SystemShipped {
		t.Fatalf("关闭 auto_consign 时本地订单不得标记已发货: order=%+v err=%v", order, orderErr)
	}
	// confirmEvents 收集针对 confirm_shipment 动作写入的审计事件。
	confirmEvents := make([]db.AutomationAuditEvent, 0)
	// event 是当前订单的单条审计事件。
	for _, event := range auditEventsForOrder(t, store, orderID) {
		if event.ActionType == ActionConfirmShipment {
			confirmEvents = append(confirmEvents, event)
		}
	}
	if len(confirmEvents) != 1 || confirmEvents[0].EventType != auditEventSkipped || confirmEvents[0].Status != db.AuditStatusSkipped || confirmEvents[0].Reason != "账号未开启自动确认发货" {
		t.Fatalf("关闭 auto_consign 时确认发货审计必须记为 skipped 而非 action_succeeded: %+v", confirmEvents)
	}
}
