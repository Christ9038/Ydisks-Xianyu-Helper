package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// agentShipFixture 汇总“交付后确认发货”用例共用的中心、存储和替身；账号 cid 默认已开启自动确认发货。
type agentShipFixture struct {
	// t 是当前用例。
	t *testing.T
	// ctx 是全部调用共用的上下文。
	ctx context.Context
	// store 是隔离数据库。
	store *db.Store
	// client 记录确认发货与免拼调用。
	client *fakeMTop
	// notifier 记录人工处理通知。
	notifier *triggerAwareNotificationProbe
	// center 是被测自动化中心。
	center *Center
	// adminID 是账号所属用户。
	adminID int64
}

// newAgentShipFixture 创建夹具；平台默认确认成功，且账号关闭自动发货，使用例只关注确认发货自身的门禁。
func newAgentShipFixture(t *testing.T) *agentShipFixture {
	t.Helper()
	// store、cleanup 是隔离数据库及关闭函数。
	store, cleanup := newAutomationTestStore(t)
	t.Cleanup(cleanup)
	// ctx 是夹具写入使用的上下文。
	ctx := context.Background()
	// admin、adminErr 是账号所属用户及读取错误。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// client、notifier 是平台与通知替身。
	client, notifier := &fakeMTop{consignOk: true, consignRet: []string{"SUCCESS::调用成功"}}, &triggerAwareNotificationProbe{}
	// fixture 是组装完成的夹具。
	fixture := &agentShipFixture{t: t, ctx: ctx, store: store, client: client, notifier: notifier, adminID: admin.ID,
		center: NewWithDependencies(store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{MTop: client, Notifier: notifier})}
	// autoDelivery 是默认关闭的自动发货总开关。
	autoDelivery := false
	fixture.settings(db.AccountSettingsUpdate{AutoConfirm: &autoDelivery})
	return fixture
}

// settings 修改账号 cid 的设置。
func (f *agentShipFixture) settings(update db.AccountSettingsUpdate) {
	f.t.Helper()
	update.UserID = f.adminID
	// updateErr 是账号设置写入错误。
	if _, updateErr := f.store.Cookies.UpdateSettings(f.ctx, "cid", update); updateErr != nil {
		f.t.Fatal(updateErr)
	}
}

// order 写入账号 cid 的一笔订单；status 是订单状态，amount 是成交金额。
func (f *agentShipFixture) order(orderID, status, amount string, bargain bool) {
	f.t.Helper()
	// upsertErr 是订单写入错误。
	if upsertErr := f.store.Orders.Upsert(f.ctx, orderID, db.OrderUpsertOpts{CookieID: "cid", ItemID: "item", BuyerID: "buyer", ChatID: "chat", OrderStatus: status, Quantity: "1", Amount: amount, IsBargain: &bargain}); upsertErr != nil {
		f.t.Fatal(upsertErr)
	}
}

// request 以 API 来源登记一次确认发货。
func (f *agentShipFixture) request(orderID string) error {
	return f.center.RequestShipmentConfirm(f.ctx, ShipmentConfirmRequest{AccountID: "cid", OrderID: orderID, Source: ShipmentSourceAPI})
}

// scan 执行一轮延期任务扫描，等价于调度器的秒级轮询。
func (f *agentShipFixture) scan() {
	f.t.Helper()
	// scanErr 是扫描收口错误。
	if scanErr := NewScheduler(f.center).runDeferredTasks(f.ctx); scanErr != nil {
		f.t.Fatal(scanErr)
	}
}

// task 返回唯一一条确认发货任务的状态、错误文本和快照；没有任务时状态为空串。
func (f *agentShipFixture) task() (status, message, snapshot string) {
	f.t.Helper()
	// rows、queryErr 是任务游标及查询错误。
	rows, queryErr := f.store.DB.QueryContext(f.ctx, `SELECT status,error_message,task_json FROM automation_pending_tasks WHERE trigger_type=?`, TriggerAgentDelivered)
	if queryErr != nil {
		f.t.Fatal(queryErr)
	}
	defer rows.Close()
	// count 统计任务条数，同一订单只允许一条。
	count := 0
	for rows.Next() {
		count++
		// scanErr 是任务行读取错误。
		if scanErr := rows.Scan(&status, &message, &snapshot); scanErr != nil {
			f.t.Fatal(scanErr)
		}
	}
	if count > 1 {
		f.t.Fatalf("同一订单只应有一条确认发货任务，实际 %d", count)
	}
	return status, message, snapshot
}

// due 把等待中的任务改为立即到期，跳过退避等待。
func (f *agentShipFixture) due() {
	execGapSQL(f.t, f.store, `UPDATE automation_pending_tasks SET due_at=0`)
}

// TestRequestShipmentConfirmRejections 逐项验证登记校验：任一条件不满足都返回可区分错误，且不入队、不请求平台。
func TestRequestShipmentConfirmRejections(t *testing.T) {
	// cases 覆盖订单、金额、砍价阶段和账号开关的全部拒绝条件。
	cases := []struct {
		// name 是子测试名称。
		name string
		// prepare 写入不满足条件的夹具，订单号固定为 o1。
		prepare func(*agentShipFixture)
		// want 是期望的拒绝原因。
		want error
	}{
		{"订单不存在", func(*agentShipFixture) {}, ErrShipmentOrderNotFound},
		{"未付款", func(f *agentShipFixture) { f.order("o1", "processing", "9.90", false) }, ErrShipmentNotPending},
		{"退款中", func(f *agentShipFixture) { f.order("o1", "refunding", "9.90", false) }, ErrShipmentNotPending},
		{"已取消", func(f *agentShipFixture) { f.order("o1", "cancelled", "9.90", false) }, ErrShipmentNotPending},
		{"已发货", func(f *agentShipFixture) { f.order("o1", "shipped", "9.90", false) }, ErrShipmentAlreadyShipped},
		{"已完成", func(f *agentShipFixture) { f.order("o1", "completed", "9.90", false) }, ErrShipmentAlreadyShipped},
		{"系统已发货", func(f *agentShipFixture) {
			f.order("o1", "pending_ship", "9.90", false)
			execGapSQL(f.t, f.store, `UPDATE orders SET system_shipped=1`)
		}, ErrShipmentAlreadyShipped},
		{"金额缺失", func(f *agentShipFixture) { f.order("o1", "pending_ship", "", false) }, ErrShipmentAmountInvalid},
		{"零金额", func(f *agentShipFixture) { f.order("o1", "pending_ship", "0.00", false) }, ErrShipmentAmountInvalid},
		{"砍价无阶段", func(f *agentShipFixture) { f.order("o1", "pending_ship", "9.90", true) }, ErrShipmentBargainNotReady},
		{"砍价免拼执行中", func(f *agentShipFixture) {
			f.order("o1", "pending_ship", "9.90", true)
			execGapSQL(f.t, f.store, `INSERT INTO bargain_free_shipping_stages(order_id,cookie_id,status,updated_at) VALUES('o1','cid','running','x')`)
		}, ErrShipmentBargainNotReady},
		{"未开自动确认发货", func(f *agentShipFixture) {
			f.order("o1", "pending_ship", "9.90", false)
			// off 是关闭的开关值。
			off := false
			f.settings(db.AccountSettingsUpdate{AutoConsign: &off})
		}, ErrShipmentConsignDisabled},
		{"账号停用", func(f *agentShipFixture) {
			f.order("o1", "pending_ship", "9.90", false)
			// statusErr 是停用账号的写入错误。
			if statusErr := f.store.Cookies.SetStatus(f.ctx, "cid", false); statusErr != nil {
				f.t.Fatal(statusErr)
			}
		}, ErrShipmentAccountDisabled},
	}
	// tc 是当前拒绝条件。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f 是独立夹具。
			f := newAgentShipFixture(t)
			tc.prepare(f)
			// requestErr 是登记结果。
			if requestErr := f.request("o1"); !errors.Is(requestErr, tc.want) {
				t.Fatalf("err=%v want=%v", requestErr, tc.want)
			}
			// status 必须为空：被拒绝的请求不得入队。
			if status, _, _ := f.task(); status != "" || f.client.consignCalls != 0 || f.client.freeShippingCalls != 0 {
				t.Fatalf("拒绝后不得入队或请求平台: status=%q consign=%d free=%d", status, f.client.consignCalls, f.client.freeShippingCalls)
			}
		})
	}
	// foreign 验证跨账号订单按不存在处理。
	foreign := newAgentShipFixture(t)
	foreign.order("o1", "pending_ship", "9.90", false)
	// saveErr 是第二个账号的写入错误。
	if saveErr := foreign.store.Cookies.Save(foreign.ctx, "other", "unb=9;", foreign.adminID); saveErr != nil {
		t.Fatal(saveErr)
	}
	// foreignErr 是用其他账号登记的结果。
	if foreignErr := foreign.center.RequestShipmentConfirm(foreign.ctx, ShipmentConfirmRequest{AccountID: "other", OrderID: "o1"}); !errors.Is(foreignErr, ErrShipmentOrderNotFound) {
		t.Fatalf("跨账号订单: %v", foreignErr)
	}
	// nilErr 验证未初始化中心安全返回错误。
	if nilErr := (*Center)(nil).RequestShipmentConfirm(foreign.ctx, ShipmentConfirmRequest{}); nilErr == nil {
		t.Fatal("未初始化中心必须报错")
	}
}

// TestShipmentConfirmQueuedOnceAndExecutedOnce 验证重复请求只登记一次、只确认一次，执行后本地订单为已发货且再次请求被拒绝；
// 新建中心（等价于进程重启）仍能继续执行已登记的任务。
func TestShipmentConfirmQueuedOnceAndExecutedOnce(t *testing.T) {
	// f 是独立夹具。
	f := newAgentShipFixture(t)
	f.order("o1", "pending_ship", "9.90", false)
	// attempt 是重复请求序号。
	for attempt := 0; attempt < 3; attempt++ {
		// requestErr 是登记结果，重复请求同样视为成功。
		if requestErr := f.request("o1"); requestErr != nil {
			t.Fatal(requestErr)
		}
	}
	// status、snapshot 是入队任务的状态和快照；登记阶段不得请求平台，快照只含身份字段。
	status, _, snapshot := f.task()
	if status != "pending" || f.client.consignCalls != 0 || strings.Contains(snapshot, "pending_ship") {
		t.Fatalf("登记结果: status=%q calls=%d snapshot=%s", status, f.client.consignCalls, snapshot)
	}
	// 重建中心模拟进程重启。
	f.center = NewWithDependencies(f.store, testSenderProvider{sender: &testSender{}}, nil, CenterDependencies{MTop: f.client, Notifier: f.notifier})
	f.scan()
	f.scan()
	// order、orderErr 是执行后的本地订单。
	order, orderErr := f.store.Orders.Get(f.ctx, "o1")
	if orderErr != nil || order.OrderStatus != "shipped" || !order.SystemShipped || f.client.consignCalls != 1 || f.client.freeShippingCalls != 0 {
		t.Fatalf("应恰好确认一次: order=%+v err=%v calls=%d", order, orderErr, f.client.consignCalls)
	}
	// remaining 是执行后的任务状态，成功后任务应已删除。
	if remaining, _, _ := f.task(); remaining != "" || f.notifier.manualCalls != 0 {
		t.Fatalf("成功后任务应删除且不通知人工: %q %d", remaining, f.notifier.manualCalls)
	}
	// againErr 是发货后的再次请求。
	if againErr := f.request("o1"); !errors.Is(againErr, ErrShipmentAlreadyShipped) {
		t.Fatalf("已发货后再次请求: %v", againErr)
	}
}

// TestShipmentConfirmPaidEventWithoutStatus 验证付款事件只写 paid_at、状态列仍未知时按待发货处理，砍价订单到达待发货阶段后允许确认。
func TestShipmentConfirmPaidEventWithoutStatus(t *testing.T) {
	// f 是独立夹具。
	f := newAgentShipFixture(t)
	f.order("o1", "", "9.90", true)
	// paidErr、readyErr 是付款时间与砍价最终阶段的写入错误。
	paidErr, readyErr := f.store.Automation.MarkOrderEventTime(f.ctx, "o1", "paid_at"), f.store.Automation.MarkBargainReady(f.ctx, "o1", "cid")
	if paidErr != nil || readyErr != nil {
		t.Fatal(paidErr, readyErr)
	}
	// requestErr 是登记结果。
	if requestErr := f.request("o1"); requestErr != nil {
		t.Fatal(requestErr)
	}
	f.scan()
	if f.client.consignCalls != 1 || f.client.freeShippingCalls != 0 {
		t.Fatalf("砍价订单只应普通确认一次: consign=%d free=%d", f.client.consignCalls, f.client.freeShippingCalls)
	}
}

// TestShipmentConfirmRevalidatesAtExecution 验证登记后订单或账号变化时执行阶段重新核对，不再确认发货。
func TestShipmentConfirmRevalidatesAtExecution(t *testing.T) {
	// cases 覆盖登记后发生的变化及是否需要人工通知。
	cases := []struct {
		// name 是子测试名称；change 是登记后执行的夹具语句；notify 表示是否应通知人工。
		name, change string
		notify       bool
	}{
		{"买家退款", `UPDATE orders SET order_status='refunding'`, false},
		{"已在别处发货", `UPDATE orders SET order_status='shipped'`, false},
		{"关闭自动确认发货", `UPDATE cookies SET auto_consign=0`, true},
		{"金额变为零", `UPDATE orders SET amount='0'`, true},
	}
	// tc 是当前变化。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f 是独立夹具。
			f := newAgentShipFixture(t)
			f.order("o1", "pending_ship", "9.90", false)
			// statusErr 保证账号状态行存在，便于停用用例直接更新。
			if statusErr := f.store.Cookies.SetStatus(f.ctx, "cid", true); statusErr != nil {
				t.Fatal(statusErr)
			}
			// requestErr 是登记结果。
			if requestErr := f.request("o1"); requestErr != nil {
				t.Fatal(requestErr)
			}
			execGapSQL(t, f.store, tc.change)
			f.scan()
			// status 是执行后的任务状态，条件不满足时任务应结束而不是反复重试。
			status, _, _ := f.task()
			if f.client.consignCalls != 0 || status != "" || (f.notifier.manualCalls == 1) != tc.notify {
				t.Fatalf("calls=%d status=%q notify=%d", f.client.consignCalls, status, f.notifier.manualCalls)
			}
		})
	}
}

// TestShipmentConfirmWaitsWithoutUsingAttempts 验证账号停用或付款发货仍在执行时只改期、不消耗重试次数，条件恢复后确认一次。
func TestShipmentConfirmWaitsWithoutUsingAttempts(t *testing.T) {
	// cases 是等待条件的开始与结束语句。
	cases := []struct {
		// name 是子测试名称；block、resume 是进入与解除等待的夹具语句。
		name, block, resume string
	}{
		{"账号停用", `UPDATE cookie_status SET enabled=0`, `UPDATE cookie_status SET enabled=1`},
		{"付款发货执行中", `UPDATE automation_runs SET status='running'`, `UPDATE automation_runs SET status='success'`},
	}
	// tc 是当前等待条件。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f 是独立夹具。
			f := newAgentShipFixture(t)
			f.order("o1", "pending_ship", "9.90", false)
			// statusErr 保证账号状态行存在。
			if statusErr := f.store.Cookies.SetStatus(f.ctx, "cid", true); statusErr != nil {
				t.Fatal(statusErr)
			}
			// ruleID 是付款运行所属规则。
			ruleID := catchupRule(t, f.store, f.adminID, "cid", "item", []db.AutomationActionInput{{ActionType: ActionSendCard, CardID: catchupCard(t, f.store, f.adminID), DeliveryCount: 1, Enabled: true}})
			// startErr 是付款运行写入错误。
			if _, _, startErr := f.store.Automation.TryStartRun(f.ctx, db.AutomationRun{RuleID: ruleID, CookieID: "cid", ItemID: "item", OrderID: "o1", BuyerID: "buyer", ChatID: "chat", TriggerType: TriggerOrderPaid, TriggerKey: "order_paid:o1", RawEventJSON: "{}", LeaseExpiresAt: time.Now().Add(time.Hour).Unix()}); startErr != nil {
				t.Fatal(startErr)
			}
			execGapSQL(t, f.store, `UPDATE automation_runs SET status='success'`)
			// requestErr 是登记结果。
			if requestErr := f.request("o1"); requestErr != nil {
				t.Fatal(requestErr)
			}
			execGapSQL(t, f.store, tc.block)
			// 扫描次数超过重试上限，任务仍须保留。
			for range 7 {
				f.due()
				f.scan()
			}
			// attempts 是已消耗的领取次数。
			var attempts int
			// readErr 是次数读取错误。
			if readErr := f.store.DB.QueryRowContext(f.ctx, `SELECT attempt_count FROM automation_pending_tasks`).Scan(&attempts); readErr != nil {
				t.Fatal(readErr)
			}
			// status 是等待期间的任务状态。
			if status, _, _ := f.task(); status != "pending" || attempts != 0 || f.client.consignCalls != 0 || f.notifier.manualCalls != 0 {
				t.Fatalf("status=%q attempts=%d calls=%d notify=%d", status, attempts, f.client.consignCalls, f.notifier.manualCalls)
			}
			execGapSQL(t, f.store, tc.resume)
			f.due()
			f.scan()
			if f.client.consignCalls != 1 {
				t.Fatalf("恢复后应确认一次: %d", f.client.consignCalls)
			}
		})
	}
}

// TestShipmentConfirmUnsentRequestRetries 验证请求在节流排队时被取消（没有发往平台）时改期重试而不转人工；
// 改期写入失败时返回错误并保留待核对标记。
func TestShipmentConfirmUnsentRequestRetries(t *testing.T) {
	// f 是独立夹具。
	f := newAgentShipFixture(t)
	f.client.consignErr = fmt.Errorf("%w: %w", mtop.ErrRequestNotSent, context.Canceled)
	f.order("o1", "pending_ship", "9.90", false)
	// requestErr 是登记结果。
	if requestErr := f.request("o1"); requestErr != nil {
		t.Fatal(requestErr)
	}
	f.scan()
	// status、message 是改期后的任务状态和原因。
	status, message, _ := f.task()
	if status != "pending" || strings.HasPrefix(message, db.ShipmentUnverifiedMarker) || f.notifier.manualCalls != 0 {
		t.Fatalf("status=%q message=%q notify=%d", status, message, f.notifier.manualCalls)
	}
	// stopped、stop 模拟服务停止：上下文已取消时改期仍须写入并清除待核对标记。
	stopped, stop := context.WithCancel(f.ctx)
	stop()
	execGapSQL(t, f.store, `UPDATE automation_pending_tasks SET status='running',attempt_count=1,error_message='`+db.ShipmentUnverifiedMarker+`x'`)
	// saved、saveErr 是取消后的改期结果。
	if saved, saveErr := f.center.postponeShipment(stopped, newShipmentConfirmTask("cid", "o1", ShipmentSourceAPI), "服务停止"); !saved || saveErr != nil {
		t.Fatalf("saved=%v err=%v", saved, saveErr)
	}
	f.client.consignErr = nil
	f.due()
	f.scan()
	// order 是重试后的本地订单。
	if order, _ := f.store.Orders.Get(f.ctx, "o1"); order.OrderStatus != "shipped" || f.client.consignCalls != 2 {
		t.Fatalf("重试后应确认成功: %+v calls=%d", order, f.client.consignCalls)
	}
	// postponed、postponeErr 是任务已不在执行中时的改期结果。
	if postponed, postponeErr := f.center.postponeShipment(f.ctx, newShipmentConfirmTask("cid", "o1", ShipmentSourceAPI), "x"); postponed || !errors.Is(postponeErr, db.ErrDeferredTaskLeaseLost) {
		t.Fatalf("postponed=%v err=%v", postponed, postponeErr)
	}
}

// TestShipmentConfirmPauseThenResume 验证账号暂停时任务改期等待，恢复后继续确认，且暂停期间的订单变化不会被快照覆盖。
func TestShipmentConfirmPauseThenResume(t *testing.T) {
	// f 是独立夹具。
	f := newAgentShipFixture(t)
	f.order("o1", "pending_ship", "9.90", false)
	// requestErr 是登记结果。
	if requestErr := f.request("o1"); requestErr != nil {
		t.Fatal(requestErr)
	}
	// until 是账号暂停截止时间（Unix 秒）。
	until := time.Now().Add(time.Hour).Unix()
	// pauseErr 是暂停写入错误。
	if _, pauseErr := f.store.DB.ExecContext(f.ctx, `UPDATE cookies SET paused_until=? WHERE id='cid'`, until); pauseErr != nil {
		t.Fatal(pauseErr)
	}
	f.scan()
	// status、snapshot 是改期后的任务。
	status, _, snapshot := f.task()
	if status != "pending" || f.client.consignCalls != 0 || strings.Contains(snapshot, "pending_ship") {
		t.Fatalf("暂停时应改期: %q calls=%d %s", status, f.client.consignCalls, snapshot)
	}
	execGapSQL(t, f.store, `UPDATE cookies SET paused_until=0`)
	f.due()
	f.scan()
	if f.client.consignCalls != 1 {
		t.Fatalf("恢复后应确认一次: %d", f.client.consignCalls)
	}
}

// TestShipmentConfirmPlatformResults 验证平台结果分类：明确拒绝与风控可重试，已发货按成功，结果不确定不重放并通知人工。
func TestShipmentConfirmPlatformResults(t *testing.T) {
	t.Run("明确拒绝后退避重试并在用尽后通知", func(t *testing.T) {
		// f 是独立夹具。
		f := newAgentShipFixture(t)
		f.client.consignOk, f.client.consignRet = false, []string{"FAIL_BIZ::暂不可发货"}
		f.order("o1", "pending_ship", "9.90", false)
		// requestErr 是登记结果。
		if requestErr := f.request("o1"); requestErr != nil {
			t.Fatal(requestErr)
		}
		// attempt 是执行次数，队列最多执行 5 次。
		for attempt := 1; attempt <= 5; attempt++ {
			f.due()
			f.scan()
			if f.client.consignCalls != attempt {
				t.Fatalf("第 %d 次扫描后确认次数=%d", attempt, f.client.consignCalls)
			}
		}
		// status、message 是用尽重试后的状态和原因，原因须写明订单号。
		status, message, _ := f.task()
		if status != "dead_letter" || !strings.HasPrefix(message, "订单 o1：") || f.notifier.manualCalls != 1 {
			t.Fatalf("用尽重试应转人工: %q notify=%d", status, f.notifier.manualCalls)
		}
		// 人工处理后重新请求，应从头开始执行。
		f.client.consignOk = true
		// againErr 是死信后的再次登记结果。
		if againErr := f.request("o1"); againErr != nil {
			t.Fatal(againErr)
		}
		f.scan()
		if f.client.consignCalls != 6 {
			t.Fatalf("死信后重新请求应再次执行: %d", f.client.consignCalls)
		}
	})
	t.Run("平台已发货按成功", func(t *testing.T) {
		// f 是独立夹具。
		f := newAgentShipFixture(t)
		f.client.consignOk, f.client.consignRet = false, []string{"ORDER_ALREADY_DELIVERY::订单已发货"}
		f.order("o1", "pending_ship", "9.90", false)
		// requestErr 是登记结果。
		if requestErr := f.request("o1"); requestErr != nil {
			t.Fatal(requestErr)
		}
		f.scan()
		// order 是执行后的本地订单。
		order, _ := f.store.Orders.Get(f.ctx, "o1")
		if order.OrderStatus != "shipped" || f.notifier.manualCalls != 0 {
			t.Fatalf("应按成功收口: %+v", order)
		}
	})
	t.Run("结果不确定不重放", func(t *testing.T) {
		// f 是独立夹具。
		f := newAgentShipFixture(t)
		f.client.consignErr = errors.New("read timeout")
		f.order("o1", "pending_ship", "9.90", false)
		// requestErr 是登记结果。
		if requestErr := f.request("o1"); requestErr != nil {
			t.Fatal(requestErr)
		}
		f.scan()
		f.due()
		f.scan()
		// status 是执行后的任务状态，不确定结果必须转入异常列表。
		status, _, _ := f.task()
		if f.client.consignCalls != 1 || status != "dead_letter" || f.notifier.manualCalls != 1 {
			t.Fatalf("calls=%d status=%q notify=%d", f.client.consignCalls, status, f.notifier.manualCalls)
		}
		// againErr 是核对前重复请求的结果。
		if againErr := f.request("o1"); !errors.Is(againErr, ErrShipmentNeedsReview) {
			t.Fatalf("核对前必须拒绝重复请求: %v", againErr)
		}
	})
	t.Run("风控后阻断账号且保留任务", func(t *testing.T) {
		// f 是独立夹具。
		f := newAgentShipFixture(t)
		f.client.consignErr = &mtop.RiskVerificationError{}
		f.order("o1", "pending_ship", "9.90", false)
		// requestErr 是登记结果。
		if requestErr := f.request("o1"); requestErr != nil {
			t.Fatal(requestErr)
		}
		f.scan()
		f.due()
		f.scan()
		// status 是阻断期间的任务状态。
		status, _, _ := f.task()
		// 唯一的通知是账号级阻断提示，确认发货自身不转人工。
		if f.client.consignCalls != 1 || status != "pending" || strings.HasPrefix(f.notifier.manualKey, "manual-intervention:agent-shipment") {
			t.Fatalf("风控后不得继续请求且任务保留: calls=%d status=%q key=%q", f.client.consignCalls, status, f.notifier.manualKey)
		}
	})
}

// TestShipmentConfirmProofModes 验证三种凭证模式：发货内容模式不携带凭证，固定文字照旧提交。
func TestShipmentConfirmProofModes(t *testing.T) {
	// mode、want 是凭证模式及平台应收到的文本。
	for mode, want := range map[string]string{db.ConsignProofModeDelivery: "", db.ConsignProofModeFixed: "已通过聊天发送", db.ConsignProofModeNone: ""} {
		t.Run(mode, func(t *testing.T) {
			// f 是独立夹具。
			f := newAgentShipFixture(t)
			// proofMode、text 是写入账号的凭证模式与固定文字。
			proofMode, text := mode, "已通过聊天发送"
			f.settings(db.AccountSettingsUpdate{ConsignProofMode: &proofMode, ConsignProofText: &text})
			f.order("o1", "pending_ship", "9.90", false)
			// requestErr 是登记结果。
			if requestErr := f.request("o1"); requestErr != nil {
				t.Fatal(requestErr)
			}
			f.scan()
			if f.client.consignCalls != 1 || f.client.consignTradeTextIn != want || len(f.client.consignPicListIn) != 0 {
				t.Fatalf("calls=%d text=%q pics=%v", f.client.consignCalls, f.client.consignTradeTextIn, f.client.consignPicListIn)
			}
		})
	}
}

// TestShipmentConfirmWaitsForPaidDelivery 验证付款自动发货未结束时不确认：未开始、执行中和失败可重试，待人工核对则通知，成功才确认。
func TestShipmentConfirmWaitsForPaidDelivery(t *testing.T) {
	// cases 覆盖付款运行的各种状态；空状态表示没有运行。
	cases := []struct {
		// name 是子测试名称；runStatus 是付款运行状态。
		name, runStatus string
		// wantCalls 是确认次数；wantTask 是任务状态；wantNotify 是人工通知次数。
		wantCalls  int
		wantTask   string
		wantNotify int
	}{
		{"尚未开始", "", 0, "pending", 0},
		{"用户已终止", "canceled", 1, "", 0},
		{"系统取消待重领", "canceled',error_message='" + db.ObsoleteRunReasonMarker + "退款中", 0, "pending", 0},
		{"执行中", "running", 0, "pending", 0},
		{"失败待恢复", "failed", 0, "pending", 0},
		{"待人工核对", "needs_review", 0, "", 1},
		{"已成功", "success", 1, "", 0},
	}
	// tc 是当前付款运行状态。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// f 是独立夹具，并开启自动发货。
			f := newAgentShipFixture(t)
			// autoDelivery 是开启的自动发货总开关。
			autoDelivery := true
			f.settings(db.AccountSettingsUpdate{AutoConfirm: &autoDelivery})
			// ruleID 是与订单商品和规格匹配的付款规则。
			ruleID := catchupRule(t, f.store, f.adminID, "cid", "item", []db.AutomationActionInput{{ActionType: ActionSendCard, CardID: catchupCard(t, f.store, f.adminID), DeliveryCount: 1, Enabled: true}})
			f.order("o1", "pending_ship", "9.90", false)
			if tc.runStatus != "" {
				// startErr 是付款运行写入错误。
				if _, _, startErr := f.store.Automation.TryStartRun(f.ctx, db.AutomationRun{RuleID: ruleID, CookieID: "cid", ItemID: "item", OrderID: "o1", BuyerID: "buyer", ChatID: "chat", TriggerType: TriggerOrderPaid, TriggerKey: "order_paid:o1", RawEventJSON: "{}", LeaseExpiresAt: time.Now().Add(time.Hour).Unix()}); startErr != nil {
					t.Fatal(startErr)
				}
				execGapSQL(t, f.store, `UPDATE automation_runs SET status='`+tc.runStatus+`'`)
			}
			// requestErr 是登记结果。
			if requestErr := f.request("o1"); requestErr != nil {
				t.Fatal(requestErr)
			}
			f.scan()
			// status 是执行后的任务状态。
			status, _, _ := f.task()
			if f.client.consignCalls != tc.wantCalls || status != tc.wantTask || f.notifier.manualCalls != tc.wantNotify {
				t.Fatalf("calls=%d status=%q notify=%d", f.client.consignCalls, status, f.notifier.manualCalls)
			}
		})
	}
	t.Run("规则规格不匹配时允许", func(t *testing.T) {
		// f 是独立夹具，并开启自动发货。
		f := newAgentShipFixture(t)
		// autoDelivery 是开启的自动发货总开关。
		autoDelivery := true
		f.settings(db.AccountSettingsUpdate{AutoConfirm: &autoDelivery})
		catchupRule(t, f.store, f.adminID, "cid", "item", []db.AutomationActionInput{catchupCardAction(catchupCard(t, f.store, f.adminID))})
		f.order("o1", "pending_ship", "9.90", false)
		// requestErr 是登记结果。
		if requestErr := f.request("o1"); requestErr != nil {
			t.Fatal(requestErr)
		}
		f.scan()
		if f.client.consignCalls != 1 {
			t.Fatalf("没有适用动作时应允许确认: %d", f.client.consignCalls)
		}
	})
}

// TestRequestAgentShipmentConfirmSelectsOrder 验证 Agent 请求的订单选择：零笔只记录，一笔确认，多笔或订单号不符通知人工。
func TestRequestAgentShipmentConfirmSelectsOrder(t *testing.T) {
	// f 是独立夹具。
	f := newAgentShipFixture(t)
	// call 以固定会话身份提出请求，orderID 是 Agent 指定的订单号。
	call := func(orderID string) error {
		return f.center.RequestAgentShipmentConfirm(f.ctx, AgentShipmentRequest{AccountID: "cid", ChatID: "chat", BuyerID: "buyer@goofish", ItemID: "item", OrderID: orderID})
	}
	// noneErr 是没有候选订单时的结果，不通知人工。
	if noneErr := call(""); !errors.Is(noneErr, ErrShipmentNotPending) || f.notifier.manualCalls != 0 {
		t.Fatalf("零笔: %v notify=%d", noneErr, f.notifier.manualCalls)
	}
	f.order("o1", "pending_ship", "9.90", false)
	f.order("done", "completed", "9.90", false)
	// wrongErr 是订单号不在候选中的结果。
	if wrongErr := call("done"); !errors.Is(wrongErr, ErrShipmentAmbiguous) || f.notifier.manualCalls != 1 || strings.Contains(f.notifier.manualReason, "done") {
		t.Fatalf("订单号不符: %v notify=%d reason=%q", wrongErr, f.notifier.manualCalls, f.notifier.manualReason)
	}
	f.order("o2", "pending_ship", "9.90", false)
	// ambiguousErr 是多笔候选且未指定订单号的结果。
	if ambiguousErr := call(""); !errors.Is(ambiguousErr, ErrShipmentAmbiguous) || f.notifier.manualCalls != 2 {
		t.Fatalf("多笔: %v notify=%d", ambiguousErr, f.notifier.manualCalls)
	}
	// explicitErr 是指定其中一笔的结果。
	if explicitErr := call(" o2 "); explicitErr != nil {
		t.Fatal(explicitErr)
	}
	f.scan()
	if f.client.consignCalls != 1 || f.client.consignOrderIn != "o2" {
		t.Fatalf("应只确认 o2: calls=%d order=%q", f.client.consignCalls, f.client.consignOrderIn)
	}
	// singleErr 是只剩一笔候选时未指定订单号的结果。
	if singleErr := call(""); singleErr != nil {
		t.Fatal(singleErr)
	}
	f.scan()
	if f.client.consignCalls != 2 || f.client.consignOrderIn != "o1" {
		t.Fatalf("唯一候选应确认 o1: calls=%d order=%q", f.client.consignCalls, f.client.consignOrderIn)
	}
	// 金额无法确认的订单会一直停在待发货，必须通知人工。
	f.order("o3", "pending_ship", "", false)
	// amountErr 是金额缺失订单的结果。
	if amountErr := call(""); !errors.Is(amountErr, ErrShipmentAmountInvalid) || f.notifier.manualCalls != 3 {
		t.Fatalf("金额缺失: %v notify=%d", amountErr, f.notifier.manualCalls)
	}
	// nilErr 验证未初始化中心安全返回错误。
	if nilErr := (*Center)(nil).RequestAgentShipmentConfirm(f.ctx, AgentShipmentRequest{}); nilErr == nil {
		t.Fatal("未初始化中心必须报错")
	}
}

// TestShipmentConfirmStorageErrors 验证存储读取失败时返回错误且不请求平台，任务保留等待重试。
func TestShipmentConfirmStorageErrors(t *testing.T) {
	// statements 是逐项破坏依赖表结构的夹具语句。
	statements := map[string]string{
		"开关不可读":   `ALTER TABLE cookies DROP COLUMN auto_consign`,
		"砍价阶段不可读": `DROP TABLE bargain_free_shipping_stages`,
		"队列不可写":   `DROP TABLE automation_pending_tasks`,
	}
	// name、statement 是当前故障及夹具语句。
	for name, statement := range statements {
		t.Run(name, func(t *testing.T) {
			// f 是独立夹具。
			f := newAgentShipFixture(t)
			f.order("o1", "pending_ship", "9.90", name == "砍价阶段不可读")
			execGapSQL(t, f.store, statement)
			// requestErr 必须是内部错误，而不是业务拒绝。
			if requestErr := f.request("o1"); requestErr == nil || isShipmentRejection(requestErr) || f.client.consignCalls != 0 {
				t.Fatalf("err=%v calls=%d", requestErr, f.client.consignCalls)
			}
		})
	}
}

// TestManualDeliveryPlanConfirmsDespiteDeferredRule 验证规则停用确认动作时，自动流程不确认，人工完整发货仍确认。
func TestManualDeliveryPlanConfirmsDespiteDeferredRule(t *testing.T) {
	// actions 是选择了“交付后再确认发货”的规则动作。
	actions := []db.AutomationAction{{ActionType: ActionSendCard, CardID: 1, ConfigJSON: "{}", Enabled: true}, {ActionType: ActionConfirmShipment, Enabled: false}}
	// automatic、manual 分别是自动事件与人工完整发货的动作计划。
	automatic, manual := (actionPlanner{}).plan(Task{TriggerType: TriggerOrderPaid}, actions), (actionPlanner{}).plan(Task{TriggerType: TriggerOrderPaid, ForceConfirmShipment: true}, actions)
	if len(automatic) != 1 || len(manual) != 2 || manual[1].ActionType != ActionConfirmShipment || !manual[1].Enabled || actions[1].Enabled {
		t.Fatalf("automatic=%+v manual=%+v", automatic, manual)
	}
}

// TestManualFullDeliveryConfirmsDespiteDeferredRule 验证规则选择“交付后再确认发货”时，人工完整发货的首次发货与原样补发都会确认一次。
func TestManualFullDeliveryConfirmsDespiteDeferredRule(t *testing.T) {
	// replay 为 true 时先写入待人工核对且留有内容快照的付款运行，使人工操作走原样补发。
	for _, replay := range []bool{false, true} {
		// ctx、store、center、sender、client、order、cleanup 是人工发货夹具。
		ctx, store, center, sender, client, order, cleanup := newManualDeliveryFixture(t, "deferred-rule-order")
		execGapSQL(t, store, `UPDATE automation_rule_actions SET enabled=0 WHERE action_type='confirm_shipment'`)
		// wantText 是买家应收到的内容。
		wantText := "MANUAL-CARD"
		if replay {
			wantText = "SNAPSHOT-CARD"
			// ruleID 是夹具中的付款规则主键。
			var ruleID int64
			// ruleErr 是规则读取错误。
			if ruleErr := store.DB.QueryRowContext(ctx, `SELECT id FROM automation_rules WHERE item_id=?`, order.ItemID).Scan(&ruleID); ruleErr != nil {
				t.Fatal(ruleErr)
			}
			// lease 是运行租约截止秒数。
			lease := time.Now().Add(time.Minute).Unix()
			// runID、started、startErr 是付款运行创建结果。
			runID, started, startErr := store.Automation.TryStartRun(ctx, db.AutomationRun{RuleID: ruleID, CookieID: order.CookieID, ItemID: order.ItemID, OrderID: order.OrderID, TriggerType: TriggerOrderPaid, TriggerKey: "order_paid:" + order.OrderID, LeaseExpiresAt: lease})
			if startErr != nil || !started {
				t.Fatalf("started=%v err=%v", started, startErr)
			}
			// 计划取自已停用确认动作的规则，因此不含确认发货。
			saveManualReplayTestPlan(t, ctx, store, runID, 1)
			// claimed、claimErr 是首个动作的领取结果。
			if claimed, claimErr := store.Automation.StartRunAction(ctx, runID, 1, 0, lease); claimErr != nil || !claimed {
				t.Fatalf("claimed=%v err=%v", claimed, claimErr)
			}
			// proof 是已准备但送达结果不确定的内容。
			proof := db.AutomationDeliveryProof{TradeText: wantText, Messages: []db.AutomationDeliveryMessage{{Kind: "text", Content: wantText}}, ExpectedUnits: 1, PreparedUnits: 1}
			// quarantineErr 是转入人工核对的写入错误。
			if quarantineErr := store.Automation.QuarantineRunResultWithProof(ctx, runID, 1, 1, "消息回显超时", &proof); quarantineErr != nil {
				t.Fatal(quarantineErr)
			}
		}
		// sent、deliveryErr 是人工完整发货结果。
		sent, deliveryErr := center.ManualFullDelivery(ctx, order)
		if deliveryErr != nil || sent == 0 || len(sender.texts) != 1 || sender.texts[0] != wantText || client.consignCalls != 1 {
			t.Fatalf("replay=%v sent=%d texts=%v consign=%d err=%v", replay, sent, sender.texts, client.consignCalls, deliveryErr)
		}
		cleanup()
	}
}

// TestShipmentConfirmAfterRuleRecreated 验证引导发出后规则被删除重建时，独立发货事实允许确认；没有事实时仍等待。
func TestShipmentConfirmAfterRuleRecreated(t *testing.T) {
	// recorded 表示是否留有发货事实。
	for _, recorded := range []bool{true, false} {
		// f 是独立夹具，并开启自动发货。
		f := newAgentShipFixture(t)
		// autoDelivery 是开启的自动发货总开关。
		autoDelivery := true
		f.settings(db.AccountSettingsUpdate{AutoConfirm: &autoDelivery})
		catchupRule(t, f.store, f.adminID, "cid", "item", []db.AutomationActionInput{{ActionType: ActionSendCard, CardID: catchupCard(t, f.store, f.adminID), DeliveryCount: 1, Enabled: true}})
		f.order("o1", "pending_ship", "9.90", false)
		if recorded {
			execGapSQL(t, f.store, `INSERT INTO order_paid_deliveries(order_id,cookie_id) VALUES('o1','cid')`)
		}
		// requestErr 是登记结果。
		if requestErr := f.request("o1"); requestErr != nil {
			t.Fatal(requestErr)
		}
		f.scan()
		if (f.client.consignCalls == 1) != recorded {
			t.Fatalf("recorded=%v calls=%d", recorded, f.client.consignCalls)
		}
	}
}

// TestShipmentConfirmInterruptedRequestNotReplayed 验证服务在等待平台结果时中断后，重启只转人工、不再请求平台；
// 本地已记录发货时直接结束，用户选择重新入队后才允许再次请求。
func TestShipmentConfirmInterruptedRequestNotReplayed(t *testing.T) {
	// interrupted 返回一条已发出请求但租约过期的任务；attempts 是已领取次数。
	interrupted := func(attempts string) *agentShipFixture {
		// f 是独立夹具。
		f := newAgentShipFixture(t)
		f.order("o1", "pending_ship", "9.90", false)
		// requestErr 是登记结果。
		if requestErr := f.request("o1"); requestErr != nil {
			t.Fatal(requestErr)
		}
		execGapSQL(t, f.store, `UPDATE automation_pending_tasks SET status='running',lease_expires_at=1,attempt_count=`+attempts)
		// beginErr 是首次标记结果；againErr 是重复标记结果，必须被拒绝。
		if beginErr := f.store.Automation.BeginShipmentRequest(f.ctx, "cid:agent_delivered:o1", "o1"); beginErr != nil {
			t.Fatal(beginErr)
		}
		// againErr 是重复标记结果。
		if againErr := f.store.Automation.BeginShipmentRequest(f.ctx, "cid:agent_delivered:o1", "o1"); !errors.Is(againErr, db.ErrDeferredTaskLeaseLost) {
			t.Fatalf("已标记的任务不得再次请求: %v", againErr)
		}
		return f
	}
	// attempts 覆盖普通中断与最后一次执行中断。
	for _, attempts := range []string{"1", "5"} {
		// f 是中断后的夹具。
		f := interrupted(attempts)
		f.scan()
		// status、message 是重启扫描后的任务状态与原因。
		status, message, _ := f.task()
		if f.client.consignCalls != 0 || status != "dead_letter" || !strings.HasPrefix(message, db.ShipmentUnverifiedMarker+"订单 o1：") || f.notifier.manualCalls != 1 {
			t.Fatalf("attempts=%s calls=%d status=%q message=%q notify=%d", attempts, f.client.consignCalls, status, message, f.notifier.manualCalls)
		}
		// requestErr 是核对前再次登记的结果。
		if requestErr := f.request("o1"); !errors.Is(requestErr, ErrShipmentNeedsReview) {
			t.Fatalf("核对前必须拒绝: %v", requestErr)
		}
		// taskID 是待处理任务主键。
		var taskID int64
		// readErr 是主键读取错误。
		if readErr := f.store.DB.QueryRowContext(f.ctx, `SELECT id FROM automation_pending_tasks`).Scan(&taskID); readErr != nil {
			t.Fatal(readErr)
		}
		// resolveErr 是用户选择重新入队的结果。
		if resolveErr := f.store.Automation.ResolveDeferredIssue(f.ctx, f.adminID, taskID, true); resolveErr != nil {
			t.Fatal(resolveErr)
		}
		f.scan()
		if f.client.consignCalls != 1 {
			t.Fatalf("人工重新入队后应请求一次: %d", f.client.consignCalls)
		}
	}
	// shipped 是上次请求其实已成功并写回本地的情况。
	shipped := interrupted("1")
	shipped.order("o1", "shipped", "9.90", false)
	shipped.scan()
	// status 是收口后的任务状态。
	if status, _, _ := shipped.task(); status != "" || shipped.client.consignCalls != 0 || shipped.notifier.manualCalls != 0 {
		t.Fatalf("已发货应直接结束: %q", status)
	}
	// broken 是标记不可读的夹具，不得请求平台。
	broken := newAgentShipFixture(t)
	execGapSQL(t, broken.store, `DROP TABLE automation_pending_tasks`)
	// brokenErr 是执行错误。
	if _, brokenErr := broken.center.handleAgentDelivered(broken.ctx, newShipmentConfirmTask("cid", "o1", ShipmentSourceAPI)); brokenErr == nil {
		t.Fatal("标记不可读必须报错")
	}
	broken.center.parkUnverifiedShipment(broken.ctx, newShipmentConfirmTask("cid", "o1", ShipmentSourceAPI), "写入失败也要通知")
	if broken.notifier.manualCalls != 1 || broken.client.consignCalls != 0 {
		t.Fatalf("notify=%d calls=%d", broken.notifier.manualCalls, broken.client.consignCalls)
	}
}

// TestPlatformFlowGuideThenAgentConfirms 端到端覆盖：付款 → 发送引导模板且不确认 → 外部交付 → 恰好一次普通确认发货。
func TestPlatformFlowGuideThenAgentConfirms(t *testing.T) {
	// flow 是独立的平台流程环境。
	flow := newPlatformFlow(t)
	// itemID 是需要先收集信息的虚拟商品。
	itemID := flow.addItem("定制文案", false)
	flow.addTextCard(31, "请发送您的需求")
	// ruleErr 是规则创建错误；确认动作显式停用，表示交付后再确认。
	if _, ruleErr := flow.store.Automation.Create(flow.ctx, db.AutomationRuleInput{UserID: flow.adminID, CookieID: platformAccountID, ItemID: itemID, Name: "引导", TriggerType: TriggerOrderPaid, Enabled: true, Actions: []db.AutomationActionInput{
		{ActionType: ActionSendCard, CardID: 31, DeliveryCount: 1, Enabled: true, SortOrder: 1},
		{ActionType: ActionConfirmShipment, Enabled: false, SortOrder: 2},
	}}); ruleErr != nil {
		t.Fatal(ruleErr)
	}
	// orderID 是买家已付款的平台订单号。
	orderID := flow.placePaidOrder(mtopsim.OrderInput{ItemID: itemID})
	flow.mustDeliver(flow.gateway.PaidEvent(orderID), TriggerOrderPaid)
	if len(flow.sender.messages) != 1 || flow.gateway.CallCount(mtopsim.APIConsign) != 0 {
		t.Fatalf("付款后只应发引导: %v %v", flow.sender.texts(), flow.gateway.CallSequence())
	}
	// request 是 Agent 交付后的确认请求。
	request := AgentShipmentRequest{AccountID: platformAccountID, ChatID: flow.gateway.Order(orderID).ChatID, BuyerID: platformBuyerID, ItemID: itemID}
	// requestErr 是登记结果。
	if requestErr := flow.center.RequestAgentShipmentConfirm(flow.ctx, request); requestErr != nil {
		t.Fatal(requestErr)
	}
	// pass 是扫描轮次，多轮扫描也只能确认一次。
	for pass := 0; pass < 2; pass++ {
		// scanErr 是扫描错误。
		if scanErr := NewScheduler(flow.center).runDeferredTasks(flow.ctx); scanErr != nil {
			t.Fatal(scanErr)
		}
	}
	// order 是平台侧订单事实。
	if order := flow.gateway.Order(orderID); order.Status != mtopsim.OrderShipped || order.ConsignCount != 1 {
		t.Fatalf("平台订单应恰好确认一次: %+v", order)
	}
}
