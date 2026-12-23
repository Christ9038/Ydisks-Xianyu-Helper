package db

import (
	"context"
	"testing"
	"time"
)

// seedPaidDeliveryRule 用 t 在 store 中为 userID 的 cookieID 创建一条启用的付款发货规则并返回规则 ID。
func seedPaidDeliveryRule(t *testing.T, store *Store, userID int64, cookieID, name string) int64 {
	t.Helper()
	// ruleID、ruleErr 保存真实规则外键和创建错误。
	ruleID, ruleErr := store.Automation.Create(context.Background(), AutomationRuleInput{UserID: userID, CookieID: cookieID, Name: name, TriggerType: "order_paid", Enabled: true})
	if ruleErr != nil {
		t.Fatal(ruleErr)
	}
	return ruleID
}

// deliverPaidRun 用 t 按真实入口为 ruleID 创建付款运行、领取一次外部动作并以成功收口，模拟一次已发卡的发货。
func deliverPaidRun(t *testing.T, store *Store, ruleID int64, cookieID, orderID string) {
	t.Helper()
	// ctx 控制本夹具的同步数据库操作。
	ctx := context.Background()
	// run 是与生产付款事件相同幂等键格式的运行初值。
	run := AutomationRun{RuleID: ruleID, CookieID: cookieID, OrderID: orderID, TriggerType: "order_paid", TriggerKey: "order_paid:" + orderID,
		LeaseExpiresAt: time.Now().UTC().Add(5 * time.Minute).Unix()}
	// runID、started、startErr 保存真实入口授予的运行执行权。
	runID, started, startErr := store.Automation.TryStartRun(ctx, run)
	if startErr != nil || !started {
		t.Fatalf("创建付款运行失败: started=%v err=%v", started, startErr)
	}
	// actionStarted、actionErr 保存外部动作领取结果；领取时必须同时写入独立发货事实。
	actionStarted, actionErr := store.Automation.StartRunAction(ctx, runID, 1, 0, time.Now().UTC().Add(time.Minute).Unix())
	if actionErr != nil || !actionStarted {
		t.Fatalf("领取外部动作失败: started=%v err=%v", actionStarted, actionErr)
	}
	// abortErr 清除动作在途标记，模拟动作完成后的检查点。
	if abortErr := store.Automation.AbortRunAction(ctx, runID, 1, 0); abortErr != nil {
		t.Fatal(abortErr)
	}
	// finishErr 将已发送一次的运行置为成功，使规则满足原有物理删除条件。
	if finishErr := store.Automation.FinishRun(ctx, runID, 1, "success", 1, ""); finishErr != nil {
		t.Fatal(finishErr)
	}
}

// tryPaidRun 用 t 以 ruleID 对 orderID 发起一次自动付款事件，返回是否取得执行权。
func tryPaidRun(t *testing.T, store *Store, ruleID int64, cookieID, orderID string) bool {
	t.Helper()
	// started、err 保存原子创建入口的执行权判断。
	_, started, err := store.Automation.TryStartRun(context.Background(), AutomationRun{RuleID: ruleID, CookieID: cookieID, OrderID: orderID,
		TriggerType: "order_paid", TriggerKey: "order_paid:" + orderID, LeaseExpiresAt: time.Now().UTC().Add(5 * time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return started
}

// TestPaidDeliveryRejectedAcrossRules 用 t 验证另一条规则已为同一订单发过货时，换规则后的同键付款事件不能再次取得执行权。
func TestPaidDeliveryRejectedAcrossRules(t *testing.T) {
	// store、cleanup 提供 SQLite 夹具及测试退出清理职责。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// userID、cookieID 提供规则及运行所需的真实账号外键。
	userID, cookieID := seedAccount(t, store)
	// accountRule、itemRule 分别模拟先发货的账号级规则和之后新建的商品级规则。
	accountRule := seedPaidDeliveryRule(t, store, userID, cookieID, "账号级发货")
	deliverPaidRun(t, store, accountRule, cookieID, "cross-rule-order")
	// itemRule 是之后新建的商品级规则。
	itemRule := seedPaidDeliveryRule(t, store, userID, cookieID, "商品级发货")
	if tryPaidRun(t, store, itemRule, cookieID, "cross-rule-order") {
		t.Fatal("其他规则已发货的订单不应再被新规则发货")
	}
}

// TestPaidDeliveryInertRunDoesNotBlockOtherRule 用 t 验证其他规则留下的零副作用失败运行不会阻止新规则发货。
func TestPaidDeliveryInertRunDoesNotBlockOtherRule(t *testing.T) {
	// store、cleanup 提供 SQLite 夹具及测试退出清理职责。
	store, cleanup := newTestDB(t)
	defer cleanup()
	// ctx 控制本测试的同步数据库操作。
	ctx := context.Background()
	// userID、cookieID 提供规则及运行所需的真实账号外键。
	userID, cookieID := seedAccount(t, store)
	// firstRule 的运行在任何外部动作之前失败。
	firstRule := seedPaidDeliveryRule(t, store, userID, cookieID, "先失败的规则")
	// runID、started、startErr 保存首个规则的执行权。
	runID, started, startErr := store.Automation.TryStartRun(ctx, AutomationRun{RuleID: firstRule, CookieID: cookieID, OrderID: "inert-order",
		TriggerType: "order_paid", TriggerKey: "order_paid:inert-order", LeaseExpiresAt: time.Now().UTC().Add(5 * time.Minute).Unix()})
	if startErr != nil || !started {
		t.Fatalf("创建首个运行失败: started=%v err=%v", started, startErr)
	}
	// finishErr 以零发送失败收口，模拟准备阶段失败且无副作用。
	if finishErr := store.Automation.FinishRun(ctx, runID, 1, "failed", 0, "[no_retry] 准备失败"); finishErr != nil {
		t.Fatal(finishErr)
	}
	// secondRule 是用户随后新建的规则。
	secondRule := seedPaidDeliveryRule(t, store, userID, cookieID, "新规则")
	if !tryPaidRun(t, store, secondRule, cookieID, "inert-order") {
		t.Fatal("零副作用的失败运行不应阻止新规则发货")
	}
}

// TestPaidDeliveryFactSurvivesRuleDelete 用 t 验证规则及其运行被物理删除后，独立发货事实仍阻止自动入口二次发货，人工入口不受限。
func TestPaidDeliveryFactSurvivesRuleDelete(t *testing.T) {
	// target 是可用方言的隔离数据库，子测试负责释放连接及数据。
	for _, target := range allTestTargets(t) {
		// t 管理当前方言的完整发货、删除与重发断言。
		t.Run(target.name, func(t *testing.T) {
			defer target.cleanup()
			// store、ctx 提供真实仓储及同步上下文。
			store, ctx := target.store, context.Background()
			// userID、cookieID 提供规则及运行所需的真实账号外键。
			userID, cookieID := seedAccount(t, store)
			// firstRule 是完成发货后被用户删除的规则。
			firstRule := seedPaidDeliveryRule(t, store, userID, cookieID, "已删除规则")
			deliverPaidRun(t, store, firstRule, cookieID, "deleted-rule-order")
			// deleteErr 必须保留真实 Delete 的物理删除语义。
			if deleteErr := store.Automation.Delete(ctx, userID, firstRule); deleteErr != nil {
				t.Fatal(deleteErr)
			}
			// runs 统计级联删除后剩余的运行，证明旧运行已真实消失。
			var runs int
			if /* readErr 保存剩余运行计数查询错误。 */ readErr := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM automation_runs WHERE order_id=?`, "deleted-rule-order").Scan(&runs); readErr != nil || runs != 0 {
				t.Fatalf("运行应随规则物理删除: count=%d err=%v", runs, readErr)
			}
			// rebuiltRule 是用户重建的同类规则。
			rebuiltRule := seedPaidDeliveryRule(t, store, userID, cookieID, "重建规则")
			if tryPaidRun(t, store, rebuiltRule, cookieID, "deleted-rule-order") {
				t.Fatal("已发货订单在规则删除后不应被自动入口再次发货")
			}
			// manualStarted、manualErr 保存人工完整发货入口的执行权；人工入口由用户明确发起，不受独立事实限制。
			_, manualStarted, manualErr := store.Automation.TryStartRun(ctx, AutomationRun{RuleID: rebuiltRule, CookieID: cookieID, OrderID: "deleted-rule-order",
				TriggerType: "order_paid", TriggerKey: "manual_delivery:deleted-rule-order", LeaseExpiresAt: time.Now().UTC().Add(5 * time.Minute).Unix()})
			if manualErr != nil || !manualStarted {
				t.Fatalf("人工完整发货应可发起: started=%v err=%v", manualStarted, manualErr)
			}
		})
	}
}
