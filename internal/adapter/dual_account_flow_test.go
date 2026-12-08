package adapter

import (
	"context"
	"strings"
	"testing"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// 本文件是“同一管理端同时登录买家号与卖家号并互相交易”的功能测试：
// mtopsim 推进订单阶段并生成系统消息，两个账号各收到自己的一份；事件识别、自动化中心、订单详情查询器和
// 已售订单同步服务均按生产装配连接，MTOP 请求经真实协议客户端发往进程内模拟器，账号、订单与凭证全部虚构。

const (
	// dualSellerID 是卖家的平台账号标识，同时作为本地账号主键（与扫码登录一致）。
	dualSellerID = "2200000000001"
	// dualBuyerID 是买家的平台账号标识，同时作为本地账号主键。
	dualBuyerID = "3300000000002"
)

// dualSenderProvider 为两个账号分别提供消息记录器，便于证明买家账号从不对外发送。
type dualSenderProvider map[string]*reviewSender

// Sender 返回 accountID 对应的记录器，未知账号视为离线。
func (p dualSenderProvider) Sender(accountID string) (automation.MessageSender, bool) {
	// sender、exists 是账号记录器及其是否存在。
	sender, exists := p[accountID]
	return sender, exists
}

// dualFlow 持有一套双账号端到端环境；资源由测试清理，全部调用在测试协程内同步执行。
type dualFlow struct {
	// t 接收辅助方法的失败断言。
	t *testing.T
	// ctx 是全部调用共用的上下文。
	ctx context.Context
	// gateway 是进程内平台模拟器。
	gateway *mtopsim.Gateway
	// store 是隔离的 SQLite 存储。
	store *db.Store
	// userID 是两个账号共同所属的管理用户。
	userID int64
	// center 是按生产适配器装配订单详情查询的自动化中心。
	center *automation.Center
	// sync 是生产装配的已售订单同步服务。
	sync *orderapp.RefreshService
	// senders 按账号记录对外发送的消息。
	senders dualSenderProvider
}

// newDualFlow 创建两个启用且打开全部自动化开关的账号，买家号同样开启发货与免拼以覆盖最不利配置。
func newDualFlow(t *testing.T) *dualFlow {
	t.Helper()
	// 发货凭证持久化走真实加密路径，使用测试专用密钥。
	t.Setenv("XIANYU_DATA_KEY", "dual-account-test-key")
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAdapterTestStore(t)
	t.Cleanup(cleanup)
	// ctx 是夹具上下文。
	ctx := context.Background()
	// admin、adminErr 是管理用户。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// deleteErr 移除通用夹具账号，使“全部账号”同步只包含本场景的两个账号。
	if deleteErr := store.Cookies.Delete(ctx, "cid"); deleteErr != nil {
		t.Fatal(deleteErr)
	}
	// gateway 是本用例独立的平台状态。
	gateway := mtopsim.New()
	// on 是开启状态的开关值。
	on := true
	// senders 保存两个账号的消息记录器。
	senders := dualSenderProvider{}
	// accountID 依次创建卖家与买家账号。
	for _, accountID := range []string{dualSellerID, dualBuyerID} {
		// err 保存账号凭证写入错误。
		if err := store.Cookies.Save(ctx, accountID, gateway.AddAccount(accountID, "账号"+accountID), admin.ID); err != nil {
			t.Fatal(err)
		}
		// err 保存账号启用错误。
		if err := store.Cookies.SetStatus(ctx, accountID, true); err != nil {
			t.Fatal(err)
		}
		// err 保存自动化开关写入错误。
		if _, err := store.Cookies.UpdateSettings(ctx, accountID, db.AccountSettingsUpdate{UserID: admin.ID, AutoConfirm: &on, AutoConsign: &on, AutoBargain: &on}); err != nil {
			t.Fatal(err)
		}
		senders[accountID] = &reviewSender{}
	}
	// client 是连接模拟器的真实 MTOP 客户端。
	client := gateway.Client()
	// production 是生产适配器；仅把详情客户端指向模拟器并取消测试中不需要的请求间隔。
	production := newAdapter(store, nil, nil, newOrderDetailCoordinator(0, 0, nil))
	production.orderMTop = client
	// center 使用生产适配器查询订单详情。
	center := automation.NewWithDependencies(store, senders, nil, automation.CenterDependencies{MTop: client, AccountTaskClient: client, OrderDetailFetcher: production})
	// runtime 是生产订单平台运行时。
	runtime := NewOrderRuntime(store, OrderRuntimeHooks{Client: func() mtop.Client { return client }}, nil, nil)
	return &dualFlow{t: t, ctx: ctx, gateway: gateway, store: store, userID: admin.ID, center: center,
		sync: orderapp.NewRefreshService(NewOrderRepository(store), runtime, 2), senders: senders}
}

// exec 执行一条夹具 SQL。
func (f *dualFlow) exec(query string, args ...any) {
	f.t.Helper()
	// err 保存夹具写入错误。
	if _, err := f.store.DB.ExecContext(f.ctx, query, args...); err != nil {
		f.t.Fatal(err)
	}
}

// count 返回计数查询结果。
func (f *dualFlow) count(query string, args ...any) int {
	f.t.Helper()
	// total 是计数结果。
	var total int
	// err 保存查询错误。
	if err := f.store.DB.QueryRowContext(f.ctx, query, args...).Scan(&total); err != nil {
		f.t.Fatal(err)
	}
	return total
}

// rule 为账号创建一条启用规则；itemID 为空时是账号级全商品规则。
func (f *dualFlow) rule(accountID, itemID, trigger string, actions ...db.AutomationActionInput) {
	f.t.Helper()
	// index 补全动作顺序。
	for index := range actions {
		actions[index].Enabled, actions[index].SortOrder = true, index+1
	}
	// config 是账号级付款规则的全商品授权。
	config := "{}"
	if itemID == "" {
		config = `{"allow_all_items":true}`
	}
	// err 保存规则创建错误。
	if _, err := f.store.Automation.Create(f.ctx, db.AutomationRuleInput{UserID: f.userID, CookieID: accountID, ItemID: itemID,
		Name: accountID + trigger, TriggerType: trigger, Enabled: true, Priority: 100, ConfigJSON: config, Actions: actions}); err != nil {
		f.t.Fatal(err)
	}
}

// sellerItem 在平台和本地为卖家建立商品、卡密和付款发货规则，并给买家号配置不应被触发的账号级规则。
func (f *dualFlow) sellerItem(multiSpec bool, actions ...db.AutomationActionInput) string {
	f.t.Helper()
	// itemID 是平台分配的商品号。
	itemID := f.gateway.AddItem(dualSellerID, "会员月卡", "9.90", multiSpec)
	// flag 是本地多规格标记。
	flag := 0
	if multiSpec {
		flag = 1
	}
	f.exec(`INSERT INTO item_info (cookie_id,item_id,item_title,is_multi_spec) VALUES (?,?,?,?)`, dualSellerID, itemID, "会员月卡", flag)
	f.exec(`INSERT INTO cards (id,name,type,text_content,enabled,user_id) VALUES (31,'卖家卡密','text','SELLER-CARD',1,?)`, f.userID)
	f.exec(`INSERT INTO cards (id,name,type,text_content,enabled,user_id) VALUES (32,'另一规格','text','OTHER-SPEC',1,?)`, f.userID)
	if len(actions) == 0 {
		actions = []db.AutomationActionInput{{ActionType: automation.ActionSendCard, CardID: 31, DeliveryCount: 1}}
	}
	f.rule(dualSellerID, itemID, automation.TriggerOrderPaid, actions...)
	f.rule(dualBuyerID, "", automation.TriggerOrderPaid, db.AutomationActionInput{ActionType: automation.ActionSendText, MessageTemplate: "买家号不应发货"})
	f.rule(dualBuyerID, "", automation.TriggerBuyerReviewed, db.AutomationActionInput{ActionType: automation.ActionSendText, MessageTemplate: "买家号不应回赠"})
	return itemID
}

// order 模拟买家账号拍下卖家商品。
func (f *dualFlow) order(itemID string, input mtopsim.OrderInput) string {
	input.ItemID, input.BuyerID, input.BuyerNick, input.Amount = itemID, dualBuyerID, "买家号", "9.90"
	return f.gateway.PlaceOrder(input)
}

// buyerCopy 把卖家报文改写为买家账号收到的无角色副本：去掉角色声明，会话对方与发送者改为卖家；keepItem 决定是否保留商品号。
func buyerCopy(raw map[string]any, itemID string, keepItem bool) map[string]any {
	// replacer 改写内嵌链接与内嵌 JSON 中的角色、对方和商品字段。
	pairs := []string{"role=seller", "from=card", "peerUserId=" + dualBuyerID, "peerUserId=" + dualSellerID}
	if !keepItem {
		pairs = append(pairs, "itemId="+itemID+"&", "")
	}
	// replacer 是本次改写规则。
	replacer := strings.NewReplacer(pairs...)
	// rewrite 递归复制报文节点。
	var rewrite func(any) any
	rewrite = func(node any) any {
		// value 是按类型断言后的当前报文节点。
		switch value := node.(type) {
		case map[string]any:
			// copied 是复制后的对象，不修改卖家原报文。
			copied := map[string]any{}
			// key、child 是当前字段。
			for key, child := range value {
				if key == "bizTag" {
					continue
				}
				if key == "senderUserId" {
					copied[key] = dualSellerID
					continue
				}
				copied[key] = rewrite(child)
			}
			return copied
		case string:
			return replacer.Replace(value)
		default:
			return value
		}
	}
	return rewrite(raw).(map[string]any)
}

// deliver 按生产入口把 raw 作为 accountID 收到的系统消息处理；无法识别时返回空触发类型。
func (f *dualFlow) deliver(accountID string, raw map[string]any) string {
	f.t.Helper()
	// cookie、cookieErr 是接收账号当前凭证。
	cookie, cookieErr := f.store.Cookies.GetValue(f.ctx, accountID)
	if cookieErr != nil {
		f.t.Fatal(cookieErr)
	}
	// task 是识别出的自动化任务。
	task := automation.ExtractTaskFromWS(accountID, cookie, raw)
	if task == nil {
		return ""
	}
	// err 保存自动化处理错误；本场景中任何账号都不应报错。
	if err := f.center.HandleTask(f.ctx, *task); err != nil {
		f.t.Fatalf("账号 %s 处理 %s 失败: %v", accountID, task.TriggerType, err)
	}
	return task.TriggerType
}

// both 先让买家账号收到带与不带商品号的两种副本（最不利时序），再让卖家账号收到原报文，并核对卖家识别结果与订单归属。
func (f *dualFlow) both(raw map[string]any, itemID, orderID, wantTrigger string) {
	f.t.Helper()
	// keepItem 遍历两种买家副本。
	for _, keepItem := range []bool{true, false} {
		f.deliver(dualBuyerID, buyerCopy(raw, itemID, keepItem))
		f.assertNotBuyerOwned(orderID)
	}
	// trigger 是卖家账号识别出的触发类型。
	if trigger := f.deliver(dualSellerID, raw); trigger != wantTrigger {
		f.t.Fatalf("卖家消息应识别为 %s，实际 %q", wantTrigger, trigger)
	}
	f.assertNotBuyerOwned(orderID)
}

// assertNotBuyerOwned 核对订单从未归到买家账号，且买家账号没有任何运行、发送或平台请求。
func (f *dualFlow) assertNotBuyerOwned(orderID string) {
	f.t.Helper()
	if f.count(`SELECT COUNT(*) FROM orders WHERE order_id=? AND cookie_id=?`, orderID, dualBuyerID) != 0 {
		f.t.Fatal("订单被写到了买家账号")
	}
	if f.count(`SELECT COUNT(*) FROM automation_runs WHERE cookie_id=?`, dualBuyerID) != 0 || len(f.senders[dualBuyerID].texts()) != 0 {
		f.t.Fatalf("买家账号执行了自动化: %v", f.senders[dualBuyerID].texts())
	}
	// call 是平台收到的一次请求。
	for _, call := range f.gateway.Calls() {
		if call.UserID == dualBuyerID {
			f.t.Fatalf("交易事件使用买家账号请求了平台: %s", call.API)
		}
	}
}

// refresh 同步指定账号（空串为全部账号）的已售订单，要求没有任何失败项。
func (f *dualFlow) refresh(accountID string) orderapp.RefreshResult {
	f.t.Helper()
	// result、err 保存同步结果。
	result, err := f.sync.Refresh(f.ctx, f.userID, accountID, "all")
	if err != nil || result.PartialFailure || result.Summary.Failed != 0 {
		f.t.Fatalf("同步账号 %q 出现失败: %+v results=%+v err=%v", accountID, result.Summary, result.Results, err)
	}
	return result
}

// assertDeliveredOnce 核对卖家恰好发出一次 card 并确认发货一次，本地订单归卖家。
func (f *dualFlow) assertDeliveredOnce(orderID, card string) {
	f.t.Helper()
	// texts 是卖家发出的消息。
	texts := f.senders[dualSellerID].texts()
	if len(texts) != 1 || texts[0] != card {
		f.t.Fatalf("卖家应恰好发卡一次: %v", texts)
	}
	// platform 是平台订单事实。
	platform := f.gateway.Order(orderID)
	if platform.ConsignCount != 1 || f.gateway.CallCount(mtopsim.APIConsign) != 1 {
		f.t.Fatalf("应恰好确认发货一次: %+v calls=%v", platform, f.gateway.CallSequence())
	}
	// order、err 是本地订单事实。
	order, err := f.store.Orders.Get(f.ctx, orderID)
	if err != nil || order.CookieID != dualSellerID || order.BuyerID != dualBuyerID || !order.SystemShipped {
		f.t.Fatalf("本地订单应归卖家且已发货: %+v err=%v", order, err)
	}
}

// finishAndSync 推进确认收货与评价，随后分别同步卖家、买家和全部账号，并重放付款消息证明不重复发货。
func (f *dualFlow) finishAndSync(itemID, orderID, card string, paid map[string]any) {
	f.t.Helper()
	f.gateway.ConfirmReceipt(orderID)
	f.both(f.gateway.CompletedEvent(orderID), itemID, orderID, automation.TriggerOrderCompleted)
	f.gateway.BuyerRate(orderID)
	f.both(f.gateway.BuyerReviewedEvent(orderID), itemID, orderID, automation.TriggerBuyerReviewed)
	// accountID 依次同步卖家、买家和全部账号，两轮证明幂等。
	for _, accountID := range []string{dualSellerID, dualBuyerID, "", dualSellerID} {
		f.refresh(accountID)
	}
	f.deliver(dualSellerID, paid)
	f.assertDeliveredOnce(orderID, card)
	// order、err 是同步后的最终事实。
	order, err := f.store.Orders.Get(f.ctx, orderID)
	if err != nil || order.OrderStatus != "completed" || order.CompletedAt == "" || order.BuyerReviewedAt == "" {
		f.t.Fatalf("卖家订单应记录完成与评价: %+v err=%v", order, err)
	}
	if f.count(`SELECT COUNT(*) FROM orders`) != 1 || len(f.senders[dualBuyerID].texts()) != 0 {
		f.t.Fatal("订单重复或买家账号对外发送")
	}
}

// TestDualAccountTradingRegularDelivery 覆盖常规发货：拍下、付款、确认收货、评价各阶段买卖双方都收到消息。
func TestDualAccountTradingRegularDelivery(t *testing.T) {
	// f 是双账号环境。
	f := newDualFlow(t)
	// itemID、orderID 是卖家商品与买家订单。
	itemID := f.sellerItem(false)
	// orderID 是本场景在平台上创建的订单号。
	orderID := f.order(itemID, mtopsim.OrderInput{})
	f.both(f.gateway.CreatedEvent(orderID), itemID, orderID, automation.TriggerOrderCreated)
	f.gateway.PayOrder(orderID)
	// paid 是付款消息，后续用于重放。
	paid := f.gateway.PaidEvent(orderID)
	f.deliver(dualBuyerID, f.gateway.PaidEventBuyerCopy(orderID))
	f.both(paid, itemID, orderID, automation.TriggerOrderPaid)
	f.assertDeliveredOnce(orderID, "SELLER-CARD")
	f.finishAndSync(itemID, orderID, "SELLER-CARD", paid)
}

// TestDualAccountTradingMultiSpecDelivery 覆盖多规格发货：只发完整匹配订单规格组合的卡密。
func TestDualAccountTradingMultiSpecDelivery(t *testing.T) {
	// f 是双账号环境。
	f := newDualFlow(t)
	// itemID 是带两个规格维度的商品。
	itemID := f.sellerItem(true,
		db.AutomationActionInput{ActionType: automation.ActionSendCard, CardID: 31, DeliveryCount: 1, ConfigJSON: `{"spec_name":"颜色；时长","spec_value":"红色；月卡"}`},
		db.AutomationActionInput{ActionType: automation.ActionSendCard, CardID: 32, DeliveryCount: 1, ConfigJSON: `{"spec_name":"颜色；时长","spec_value":"蓝色；年卡"}`})
	// orderID 购买“红色；月卡”。
	orderID := f.order(itemID, mtopsim.OrderInput{Specs: []mtopsim.Spec{{Name: "颜色", Value: "红色"}, {Name: "时长", Value: "月卡"}}})
	f.gateway.PayOrder(orderID)
	// paid 是付款消息。
	paid := f.gateway.PaidEvent(orderID)
	f.both(paid, itemID, orderID, automation.TriggerOrderPaid)
	f.assertDeliveredOnce(orderID, "SELLER-CARD")
	f.finishAndSync(itemID, orderID, "SELLER-CARD", paid)
}

// TestDualAccountTradingBargainDelivery 覆盖两条小刀分支：开启免拼时“待刀成”只免拼不发卡；关闭时不处理该阶段；
// 两者都在“成功小刀”后先发卡再确认发货。
func TestDualAccountTradingBargainDelivery(t *testing.T) {
	// autoFree 遍历卖家自动免拼开关。
	for name, autoFree := range map[string]bool{"自动免拼": true, "普通小刀": false} {
		// t 隔离当前开关场景。
		t.Run(name, func(t *testing.T) {
			// f 是双账号环境。
			f := newDualFlow(t)
			// enabled 是本场景的卖家开关值。
			enabled := autoFree
			// err 保存开关写入错误。
			if _, err := f.store.Cookies.UpdateSettings(f.ctx, dualSellerID, db.AccountSettingsUpdate{UserID: f.userID, AutoBargain: &enabled}); err != nil {
				t.Fatal(err)
			}
			// itemID、orderID 是卖家商品与砍价订单。
			itemID := f.sellerItem(false)
			// orderID 是本场景在平台上创建的订单号。
			orderID := f.order(itemID, mtopsim.OrderInput{Bargain: true})
			f.gateway.PayOrder(orderID)
			f.both(f.gateway.BargainPendingEvent(orderID), itemID, orderID, automation.TriggerBargainPending)
			// wantFree 是应发生的免拼次数。
			wantFree := 0
			if autoFree {
				wantFree = 1
			}
			if f.gateway.CallCount(mtopsim.APIFreeShipping) != wantFree || len(f.senders[dualSellerID].texts()) != 0 || f.gateway.CallCount(mtopsim.APIConsign) != 0 {
				t.Fatalf("待刀成阶段行为错误: %v %v", f.gateway.CallSequence(), f.senders[dualSellerID].texts())
			}
			if !autoFree {
				f.gateway.FormBargain(orderID)
			}
			// ready 是成功小刀消息。
			ready := f.gateway.BargainReadyEvent(orderID)
			f.both(ready, itemID, orderID, automation.TriggerOrderPaid)
			f.assertDeliveredOnce(orderID, "SELLER-CARD")
			if f.gateway.CallCount(mtopsim.APIFreeShipping) != wantFree {
				t.Fatalf("免拼次数错误: %v", f.gateway.CallSequence())
			}
			f.finishAndSync(itemID, orderID, "SELLER-CARD", ready)
		})
	}
}

// TestDualAccountLostPaidMessageRecoveredBySync 覆盖卖家丢失付款消息：买家副本不占订单，卖家同步建单后迟到付款消息发货一次。
func TestDualAccountLostPaidMessageRecoveredBySync(t *testing.T) {
	// f 是双账号环境。
	f := newDualFlow(t)
	// itemID、orderID 是卖家商品与订单。
	itemID := f.sellerItem(false)
	// orderID 是本场景在平台上创建的订单号。
	orderID := f.order(itemID, mtopsim.OrderInput{})
	f.gateway.PayOrder(orderID)
	// paid 是卖家暂未收到的付款消息。
	paid := f.gateway.PaidEvent(orderID)
	f.deliver(dualBuyerID, buyerCopy(paid, itemID, true))
	f.deliver(dualBuyerID, buyerCopy(f.gateway.BuyerReviewedEvent(orderID), itemID, true))
	f.assertNotBuyerOwned(orderID)
	f.refresh(dualSellerID)
	f.deliver(dualSellerID, paid)
	f.deliver(dualSellerID, paid)
	f.assertDeliveredOnce(orderID, "SELLER-CARD")
}

// pollute 按旧版本行为在买家账号下写入订单副本及其运行记录：售后回赠运行成功、付款运行失败待重试。
func (f *dualFlow) pollute(orderID, status string) {
	f.t.Helper()
	// err 保存旧副本订单写入错误。
	if err := f.store.Orders.Upsert(f.ctx, orderID, db.OrderUpsertOpts{CookieID: dualBuyerID, BuyerID: dualSellerID, OrderStatus: status, ChatID: "buyer-side-chat"}); err != nil {
		f.t.Fatal(err)
	}
	// trigger、runStatus 构造两类买家账号历史运行。
	for trigger, runStatus := range map[string]string{automation.TriggerBuyerReviewed: "success", automation.TriggerOrderPaid: "failed"} {
		f.exec(`INSERT INTO automation_runs(rule_id,cookie_id,order_id,trigger_type,trigger_key,status)
			SELECT id,cookie_id,?,trigger_type,?,? FROM automation_rules WHERE cookie_id=? AND trigger_type=?`, orderID, "legacy-"+trigger, runStatus, dualBuyerID, trigger)
		f.exec(`INSERT INTO order_automation_guards(order_id,cookie_id) SELECT ?,? WHERE NOT EXISTS (SELECT 1 FROM order_automation_guards WHERE order_id=?)`, orderID, dualBuyerID, orderID)
	}
}

// TestDualAccountLegacyCopyReclaimed 覆盖线上已有的错绑数据：卖家同步收回订单；待发货订单随后只发货一次，已完成订单不再发货。
func TestDualAccountLegacyCopyReclaimed(t *testing.T) {
	// completed 遍历待发货与已完成两种历史订单。
	for name, completed := range map[string]bool{"待发货": false, "已完成": true} {
		// t 隔离当前历史状态。
		t.Run(name, func(t *testing.T) {
			// f 是双账号环境。
			f := newDualFlow(t)
			// itemID、orderID 是卖家商品与订单。
			itemID := f.sellerItem(false)
			// orderID 是本场景在平台上创建的订单号。
			orderID := f.order(itemID, mtopsim.OrderInput{})
			f.gateway.PayOrder(orderID)
			// status 是旧副本记录的订单状态。
			status := "unknown"
			if completed {
				f.gateway.ConfirmReceipt(orderID)
				status = "completed"
			}
			f.pollute(orderID, status)
			// paid 是卖家付款消息。
			paid := f.gateway.PaidEvent(orderID)
			// 收回之前卖家无法对挂在买家名下的订单发货。
			f.deliver(dualSellerID, paid)
			if len(f.senders[dualSellerID].texts()) != 0 || f.gateway.CallCount(mtopsim.APIConsign) != 0 {
				t.Fatal("收回前不应发货")
			}
			// result 是首次收回结果。
			if result := f.refresh(dualSellerID); result.Summary.Reassigned != 1 {
				t.Fatalf("应收回一笔订单: %+v", result.Summary)
			}
			if f.count(`SELECT COUNT(*) FROM orders WHERE order_id=? AND cookie_id=? AND buyer_id=? AND item_id=?`, orderID, dualSellerID, dualBuyerID, itemID) != 1 {
				t.Fatal("订单事实未按卖家修正")
			}
			if f.count(`SELECT COUNT(*) FROM automation_runs WHERE cookie_id=? AND status IN ('running','failed')`, dualBuyerID) != 0 {
				t.Fatal("买家账号残留可重试运行")
			}
			// result 是重复同步结果。
			if result := f.refresh(""); result.Summary.Reassigned != 0 {
				t.Fatalf("重复同步不应再次迁移: %+v", result.Summary)
			}
			f.deliver(dualSellerID, paid)
			f.deliver(dualSellerID, paid)
			if completed {
				if len(f.senders[dualSellerID].texts()) != 0 || f.gateway.CallCount(mtopsim.APIConsign) != 0 {
					t.Fatalf("已完成订单不得补发: %v", f.senders[dualSellerID].texts())
				}
			} else {
				f.assertDeliveredOnce(orderID, "SELLER-CARD")
			}
			if len(f.senders[dualBuyerID].texts()) != 0 {
				t.Fatal("买家账号对外发送")
			}
		})
	}
}

// TestDualAccountProtectedCopyStaysBlocked 覆盖保护边界：副本已记录系统发货时同步仍报告失败且不发货。
func TestDualAccountProtectedCopyStaysBlocked(t *testing.T) {
	// f 是双账号环境。
	f := newDualFlow(t)
	// itemID、orderID 是卖家商品与订单。
	itemID := f.sellerItem(false)
	// orderID 是本场景在平台上创建的订单号。
	orderID := f.order(itemID, mtopsim.OrderInput{})
	f.gateway.PayOrder(orderID)
	f.pollute(orderID, "unknown")
	f.exec(`UPDATE orders SET system_shipped=1 WHERE order_id=?`, orderID)
	// result、err 保存同步结果。
	result, err := f.sync.Refresh(f.ctx, f.userID, dualSellerID, "all")
	if err != nil || !result.PartialFailure || result.Summary.Failed != 1 || result.Summary.Reassigned != 0 {
		t.Fatalf("系统发货痕迹应阻止迁移: %+v err=%v", result.Summary, err)
	}
	f.deliver(dualSellerID, f.gateway.PaidEvent(orderID))
	if len(f.senders[dualSellerID].texts()) != 0 || f.gateway.CallCount(mtopsim.APIConsign) != 0 {
		t.Fatal("受保护订单不得发货")
	}
}
