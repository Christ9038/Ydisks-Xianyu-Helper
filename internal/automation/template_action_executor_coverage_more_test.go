package automation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// TestSendTemplateHandlesEmptyAndUnavailableActions 验证模板动作的规格门禁、空消息和卡券可用性校验。
func TestSendTemplateHandlesEmptyAndUnavailableActions(t *testing.T) {
	// store、cleanup 保存模板动作测试使用的数据库和清理函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本测试共用的非取消上下文。
	ctx := context.Background()
	// sender 是不会产生外部副作用的模拟发送器。
	sender := &testSender{}
	// executor 是绑定测试存储和模拟发送器的模板执行器。
	executor := automationActionExecutor{store: store, senders: testSenderProvider{sender: sender}}
	// task 是不带规格限制的普通订单任务。
	task := Task{AccountID: "cid"}
	// mismatchTask 是携带不同规格的订单任务，用于验证动作规格门禁。
	mismatchTask := Task{AccountID: "cid", SpecName: "套餐", SpecValue: "标准"}
	// mismatchResult、mismatchErr 保存规格不匹配时的执行结果。
	mismatchResult, mismatchErr := executor.sendTemplate(ctx, mismatchTask, db.AutomationAction{ConfigJSON: `{"spec_name":"套餐","spec_value":"高级"}`, TemplateMessages: []string{"不会发送"}})
	if mismatchErr != nil || mismatchResult.sent != 0 || len(sender.texts) != 0 {
		t.Fatalf("规格不匹配不应发送：result=%+v err=%v texts=%v", mismatchResult, mismatchErr, sender.texts)
	}
	// emptyResult、emptyErr 保存缺少模板消息时的执行结果。
	emptyResult, emptyErr := executor.sendTemplate(ctx, Task{AccountID: "cid"}, db.AutomationAction{ConfigJSON: "{}"})
	if emptyErr == nil || emptyResult.sent != 0 {
		t.Fatalf("缺少模板消息应失败：result=%+v err=%v", emptyResult, emptyErr)
	}
	// blankResult、blankErr 保存模板消息全部为空白时的执行结果。
	blankResult, blankErr := executor.sendTemplate(ctx, Task{AccountID: "cid"}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{" ", "\n"}})
	if !errors.Is(blankErr, ErrMessageNotSent) || blankResult.sent != 0 || len(blankResult.proof.skippedTemplateMessages) != 2 {
		t.Fatalf("空白模板消息应阻止后续动作：result=%+v err=%v", blankResult, blankErr)
	}
	// missingNicknameResult、missingNicknameErr 保存合法订单变量为空时的零消息结果。
	missingNicknameResult, missingNicknameErr := executor.sendTemplate(ctx, Task{AccountID: "cid"}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"{{buyer_nickname}}"}})
	if !errors.Is(missingNicknameErr, ErrMessageNotSent) || missingNicknameResult.sent != 0 || len(missingNicknameResult.proof.skippedTemplateMessages) != 1 || len(sender.texts) != 0 {
		t.Fatalf("缺失买家昵称应阻止后续动作：result=%+v err=%v texts=%v", missingNicknameResult, missingNicknameErr, sender.texts)
	}
	// admin、adminErr 保存创建测试卡券所需的管理员用户。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("GetByUsername error: %v", adminErr)
	}
	// disabledID、disabledErr 保存禁用卡券组的创建结果。
	disabledID, disabledErr := store.Cards.Create(ctx, &db.CardFull{Name: "disabled", Type: "text", TextContent: "disabled", UserID: admin.ID})
	if disabledErr != nil {
		t.Fatalf("create disabled card error: %v", disabledErr)
	}
	// disabledResult、disabledRunErr 保存禁用卡券绑定的执行结果。
	disabledResult, disabledRunErr := executor.sendTemplate(ctx, task, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"x"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: disabledID}}})
	if disabledRunErr == nil || disabledResult.sent != 0 {
		t.Fatalf("禁用卡券绑定应失败：result=%+v err=%v", disabledResult, disabledRunErr)
	}
	// wrongTypeID、wrongTypeErr 保存不支持模板发货类型的卡券组创建结果。
	wrongTypeID, wrongTypeErr := store.Cards.Create(ctx, &db.CardFull{Name: "wrong-type", Type: "api", APIConfig: "{}", Enabled: true, UserID: admin.ID})
	if wrongTypeErr != nil {
		t.Fatalf("create wrong type card error: %v", wrongTypeErr)
	}
	// wrongTypeResult、wrongTypeRunErr 保存不支持类型卡券绑定的执行结果。
	wrongTypeResult, wrongTypeRunErr := executor.sendTemplate(ctx, task, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"x"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: wrongTypeID}}})
	if wrongTypeRunErr == nil || wrongTypeResult.sent != 0 {
		t.Fatalf("不支持类型卡券绑定应失败：result=%+v err=%v", wrongTypeResult, wrongTypeRunErr)
	}
	// missingResult、missingErr 保存不存在卡券绑定的执行结果。
	missingResult, missingErr := executor.sendTemplate(ctx, task, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"x"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: 999999}}})
	if missingErr == nil || missingResult.sent != 0 {
		t.Fatalf("不存在卡券绑定应失败：result=%+v err=%v", missingResult, missingErr)
	}
}

// TestSendTemplateRestoresReservedBatchData 验证批量卡密消费失败或首条消息确定未发送时会恢复库存。
func TestSendTemplateRestoresReservedBatchData(t *testing.T) {
	// store、cleanup 保存批量库存测试使用的数据库和清理函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本测试共用的非取消上下文。
	ctx := context.Background()
	// admin、adminErr 保存创建批量卡券所需的管理员用户。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatalf("GetByUsername error: %v", adminErr)
	}
	// cardID、cardErr 保存只有一条库存数据的批量卡券组。
	cardID, cardErr := store.Cards.Create(ctx, &db.CardFull{Name: "batch-template", Type: "data", DataContent: "唯一卡密", Enabled: true, UserID: admin.ID})
	if cardErr != nil {
		t.Fatalf("create batch card error: %v", cardErr)
	}
	// consumeExecutor 是用于覆盖第二次消费失败并自动回滚的执行器。
	consumeExecutor := automationActionExecutor{store: store, senders: testSenderProvider{sender: &testSender{}}}
	// consumeResult、consumeErr 保存请求两份但库存只有一份时的执行结果。
	consumeResult, consumeErr := consumeExecutor.sendTemplate(ctx, Task{AccountID: "cid", Quantity: "1"}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"{{cards.code}}"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: cardID, DeliveryCount: 2}}})
	if consumeErr == nil || consumeResult.sent != 0 {
		t.Fatalf("库存不足应失败：result=%+v err=%v", consumeResult, consumeErr)
	}
	// restoredAfterConsume、restoreConsumeErr 保存消费失败回滚后重新取出的卡密。
	restoredAfterConsume, restoreConsumeErr := store.Cards.ConsumeBatchData(ctx, cardID)
	if restoreConsumeErr != nil || restoredAfterConsume != "唯一卡密" {
		t.Fatalf("消费失败后库存未恢复：content=%q err=%v", restoredAfterConsume, restoreConsumeErr)
	}
	// restoreID、restoreIDErr 保存第二组批量卡券的创建结果。
	restoreID, restoreIDErr := store.Cards.Create(ctx, &db.CardFull{Name: "batch-send", Type: "data", DataContent: "待恢复", Enabled: true, UserID: admin.ID})
	if restoreIDErr != nil {
		t.Fatalf("create restore card error: %v", restoreIDErr)
	}
	// notSentExecutor 是首条消息确定未发送时使用的执行器。
	notSentExecutor := automationActionExecutor{store: store, senders: testSenderProvider{sender: &testSender{err: fmt.Errorf("%w: offline", ErrMessageNotSent)}}}
	// notSentResult、notSentErr 保存首条消息确定未发送的执行结果。
	notSentResult, notSentErr := notSentExecutor.sendTemplate(ctx, Task{AccountID: "cid"}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"{{cards.code}}"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: restoreID}}})
	if !errors.Is(notSentErr, ErrMessageNotSent) || notSentResult.sent != 0 {
		t.Fatalf("首条消息未发送错误未保留：result=%+v err=%v", notSentResult, notSentErr)
	}
	// restoredAfterSend、restoreSendErr 保存首条消息未发送后的库存内容。
	restoredAfterSend, restoreSendErr := store.Cards.ConsumeBatchData(ctx, restoreID)
	if restoreSendErr != nil || restoredAfterSend != "待恢复" {
		t.Fatalf("首条消息未发送后库存未恢复：content=%q err=%v", restoredAfterSend, restoreSendErr)
	}
	// zeroOutputID、zeroOutputErr 保存零消息模板使用的批量卡券库存。
	zeroOutputID, zeroOutputErr := store.Cards.Create(ctx, &db.CardFull{Name: "zero-output", Type: "data", DataContent: "零消息待恢复", Enabled: true, UserID: admin.ID})
	if zeroOutputErr != nil {
		t.Fatalf("create zero-output card error: %v", zeroOutputErr)
	}
	// triggerErr 保存仅阻止恢复更新的数据库触发器创建错误，用来模拟历史脏数据导致的恢复失败。
	if _, triggerErr := store.DB.ExecContext(ctx, `CREATE TRIGGER fail_zero_output_restore
		BEFORE UPDATE OF data_content ON cards
		WHEN OLD.data_content='' AND NEW.data_content LIKE '零消息待恢复%'
		BEGIN SELECT RAISE(FAIL, 'forced restore failure'); END`); triggerErr != nil {
		t.Fatal(triggerErr)
	}
	// uncertainZeroExecutor 是用于验证零消息库存恢复失败分类的模板执行器。
	uncertainZeroExecutor := automationActionExecutor{store: store, senders: testSenderProvider{sender: &testSender{err: fmt.Errorf("%w: offline", ErrMessageNotSent)}}}
	// uncertainZeroResult、uncertainZeroErr 保存零消息且库存恢复失败后的人工核对结果。
	uncertainZeroResult, uncertainZeroErr := uncertainZeroExecutor.sendTemplate(ctx, Task{AccountID: "cid"}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"{{cards.code}}"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "code", CardID: zeroOutputID}}})
	// uncertainZero 保存零消息恢复失败时应返回的人工核对错误包装。
	var uncertainZero *uncertainActionError
	if uncertainZeroResult.sent != 0 || !errors.As(uncertainZeroErr, &uncertainZero) || !errors.Is(uncertainZeroErr, ErrMessageNotSent) {
		t.Fatalf("零消息恢复失败应进入人工核对：result=%+v err=%v", uncertainZeroResult, uncertainZeroErr)
	}
	// dropErr 保存一次性恢复故障触发器清理错误。
	if _, dropErr := store.DB.ExecContext(ctx, `DROP TRIGGER fail_zero_output_restore`); dropErr != nil {
		t.Fatal(dropErr)
	}
	// firstBindingID、firstBindingErr 保存后续绑定失败场景中先被预留的批量卡密组。
	firstBindingID, firstBindingErr := store.Cards.Create(ctx, &db.CardFull{Name: "first-binding", Type: "data", DataContent: "先行预留", Enabled: true, UserID: admin.ID})
	if firstBindingErr != nil {
		t.Fatal(firstBindingErr)
	}
	// missingBindingResult、missingBindingErr 保存后续绑定不存在时的执行结果。
	missingBindingResult, missingBindingErr := consumeExecutor.sendTemplate(ctx, Task{AccountID: "cid"}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"{{cards.first}}"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "first", CardID: firstBindingID}, {VariableKey: "missing", CardID: 999999}}})
	if missingBindingResult.sent != 0 || missingBindingErr == nil {
		t.Fatalf("后续绑定不存在应失败：result=%+v err=%v", missingBindingResult, missingBindingErr)
	}
	// restoredAfterBinding、restoreBindingErr 保存后续绑定失败后的库存恢复结果。
	restoredAfterBinding, restoreBindingErr := store.Cards.ConsumeBatchData(ctx, firstBindingID)
	if restoreBindingErr != nil || restoredAfterBinding != "先行预留" {
		t.Fatalf("后续绑定失败后库存未恢复：content=%q err=%v", restoredAfterBinding, restoreBindingErr)
	}
	// disabledBindingID、disabledBindingErr 保存后续停用绑定使用的卡密组。
	disabledBindingID, disabledBindingErr := store.Cards.Create(ctx, &db.CardFull{Name: "disabled-binding", Type: "text", TextContent: "停用", Enabled: false, UserID: admin.ID})
	if disabledBindingErr != nil {
		t.Fatal(disabledBindingErr)
	}
	// disabledFirstID、disabledFirstErr 保存停用绑定场景中先被预留的批量卡密组。
	disabledFirstID, disabledFirstErr := store.Cards.Create(ctx, &db.CardFull{Name: "disabled-first", Type: "data", DataContent: "停用前预留", Enabled: true, UserID: admin.ID})
	if disabledFirstErr != nil {
		t.Fatal(disabledFirstErr)
	}
	// disabledBindingResult、disabledBindingRunErr 保存先预留后遇到停用绑定的执行结果。
	disabledBindingResult, disabledBindingRunErr := consumeExecutor.sendTemplate(ctx, Task{AccountID: "cid"}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"{{cards.first}}"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "first", CardID: disabledFirstID}, {VariableKey: "disabled", CardID: disabledBindingID}}})
	if disabledBindingResult.sent != 0 || disabledBindingRunErr == nil {
		t.Fatalf("后续停用绑定应失败：result=%+v err=%v", disabledBindingResult, disabledBindingRunErr)
	}
	// restoredAfterDisabled、restoreDisabledErr 保存停用绑定失败后的库存恢复结果。
	restoredAfterDisabled, restoreDisabledErr := store.Cards.ConsumeBatchData(ctx, disabledFirstID)
	if restoreDisabledErr != nil || restoredAfterDisabled != "停用前预留" {
		t.Fatalf("停用绑定失败后库存未恢复：content=%q err=%v", restoredAfterDisabled, restoreDisabledErr)
	}
}

// TestSendTemplateClassifiesPartialSendFailure 验证模板前序消息成功而后续消息失败时返回结果未知。
func TestSendTemplateClassifiesPartialSendFailure(t *testing.T) {
	// store、cleanup 保存部分发送测试使用的数据库和清理函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本测试共用的非取消上下文。
	ctx := context.Background()
	// sender 保存第一条成功、第二条失败的模拟发送器。
	sender := &testSender{err: errors.New("网络连接中断"), failAfter: 1}
	// executor 是绑定失败发送器的模板执行器。
	executor := automationActionExecutor{store: store, senders: testSenderProvider{sender: sender}}
	// result、runErr 保存部分发送的统计、凭证和错误。
	result, runErr := executor.sendTemplate(ctx, Task{AccountID: "cid", ChatID: "chat", BuyerID: "buyer"}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: []string{"第一条", "第二条"}})
	// uncertain 保存用于表示远端发送结果未知的错误包装。
	var uncertain *uncertainActionError
	if result.sent != 1 || len(sender.texts) != 1 || !errors.As(runErr, &uncertain) || !errors.Is(runErr, sender.err) || result.proof.tradeText != "第一条" || result.reviewProof.tradeText != "第二条" {
		t.Fatalf("部分发送分类错误：result=%+v texts=%v err=%v", result, sender.texts, runErr)
	}
}

// TestSendTemplatePreservesProofWhenLaterCardLoadFails 验证前序模板消息已发送后，后续取卡失败不会丢失累计凭证。
func TestSendTemplatePreservesProofWhenLaterCardLoadFails(t *testing.T) {
	// store、cleanup 保存模板后续取卡失败测试使用的数据库和清理函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// ctx 是本测试共用的非取消上下文。
	ctx := context.Background()
	// admin、adminErr 保存创建模板卡密组所需的管理员用户。
	admin, adminErr := store.Users.GetByUsername(ctx, "admin")
	if adminErr != nil {
		t.Fatal(adminErr)
	}
	// firstID、firstErr 保存第一条消息会消费的有效批量卡密组。
	firstID, firstErr := store.Cards.Create(ctx, &db.CardFull{Name: "first-template-proof", Type: "data", DataContent: "FIRST", Enabled: true, UserID: admin.ID})
	if firstErr != nil {
		t.Fatal(firstErr)
	}
	// secondID、secondErr 保存第二条消息会读取但没有库存的批量卡密组。
	secondID, secondErr := store.Cards.Create(ctx, &db.CardFull{Name: "second-template-proof", Type: "data", DataContent: "", Enabled: true, UserID: admin.ID})
	if secondErr != nil {
		t.Fatal(secondErr)
	}
	// sender 保存第一条模板消息的实际发送结果。
	sender := &testSender{}
	// executor 是绑定测试库存和发送器的模板执行器。
	executor := automationActionExecutor{store: store, senders: testSenderProvider{sender: sender}}
	// action 保存第一条成功、第二条取卡失败的模板动作。
	action := db.AutomationAction{ActionType: ActionSendTemplate, ConfigJSON: "{}", TemplateMessages: []string{"第一条 {{cards.first}}", "第二条 {{cards.second}}"}, TemplateBindings: []db.DeliveryTemplateBinding{{VariableKey: "first", CardID: firstID}, {VariableKey: "second", CardID: secondID}}}
	// result、runErr 保存模板执行累计结果和后续取卡失败原因。
	result, runErr := executor.sendTemplate(ctx, Task{AccountID: "cid", OrderID: "template-proof-order", ChatID: "chat", BuyerID: "buyer"}, action)
	if runErr == nil || result.sent != 1 || result.proof.preparedUnits != 1 || len(result.proof.messages) != 1 || result.proof.messages[0].Content != "第一条 FIRST" {
		t.Fatalf("后续取卡失败丢失前序凭证: result=%+v err=%v messages=%v", result, runErr, sender.texts)
	}
}

// TestSendTemplateLooksUpNicknameOnlyWhenNeeded 验证仅在模板用到昵称且本地没有时查询一次，失败或空结果照常发货，等待时间有上限。
func TestSendTemplateLooksUpNicknameOnlyWhenNeeded(t *testing.T) {
	// store、cleanup 是隔离数据库及释放函数。
	store, cleanup := newAutomationTestStore(t)
	defer cleanup()
	// testCase 是一种昵称来源组合。
	for name, testCase := range map[string]struct {
		// local、remote 是本地与查询到的昵称；want 是期望发送内容。
		local, remote, want string
		// messages 是模板消息。
		messages []string
		// err 是查询错误。
		err error
		// calls 是期望查询次数。
		calls int
	}{
		"本地已有":   {local: "甲", remote: "乙", messages: []string{"{{buyer_nickname}}好"}, want: "甲好"},
		"模板未用":   {remote: "乙", messages: []string{"你好"}, want: "你好"},
		"两条只查一次": {remote: " 乙 ", messages: []string{"{{buyer_nickname}}好", "{{buyer_nickname}}再见"}, want: "乙好|乙再见", calls: 1},
		"查询失败":   {err: context.DeadlineExceeded, messages: []string{"{{buyer_nickname}}你好"}, want: "你好", calls: 1},
	} {
		t.Run(name, func(t *testing.T) {
			// sender 记录发送内容；calls 是查询次数。
			sender, calls := &testSender{}, 0
			// executor 是带昵称查询的模板执行器。
			executor := automationActionExecutor{store: store, senders: testSenderProvider{sender: sender}, logger: slog.New(slog.DiscardHandler), buyerNickname: func(ctx context.Context, accountID, chatID string) (string, error) {
				calls++
				// deadline、limited 是等待期限及其是否存在。
				if deadline, limited := ctx.Deadline(); !limited || time.Until(deadline) > buyerNicknameTimeout || accountID != "cid" || chatID != "chat" {
					t.Errorf("查询参数或期限错误")
				}
				return testCase.remote, testCase.err
			}}
			// err 保存发货错误。
			if _, err := executor.sendTemplate(context.Background(), Task{AccountID: "cid", ChatID: "chat", BuyerID: "buyer", BuyerNickname: testCase.local}, db.AutomationAction{ConfigJSON: "{}", TemplateMessages: testCase.messages}); err != nil {
				t.Fatal(err)
			}
			if strings.Join(sender.texts, "|") != testCase.want || calls != testCase.calls {
				t.Fatalf("texts=%v calls=%d", sender.texts, calls)
			}
		})
	}
}
