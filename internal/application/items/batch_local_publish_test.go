package items

import (
	"context"
	"errors"
	"testing"

	automationapp "xianyu-go/internal/application/automation"
)

// batchCompletionRepositoryFake 保存批次收口测试所需的状态和调用记录。
type batchCompletionRepositoryFake struct {
	// batch 保存当前用户可见的批次状态。
	batch BatchInfo
	// marked 保存成功检查点写入次数。
	marked int
	// markErr 模拟成功检查点写入失败。
	markErr error
	// getErr 模拟批次租约复核查询失败。
	getErr error
	// markSuccess 控制成功检查点是否匹配到当前租约；为空时默认成功。
	markSuccess *bool
}

// GetBatch 返回测试预置的批次状态。
func (repository *batchCompletionRepositoryFake) GetBatch(context.Context, int64, string) (BatchInfo, error) {
	if repository.getErr != nil {
		return BatchInfo{}, repository.getErr
	}
	return repository.batch, nil
}

// MarkClaimedRowSuccess 记录成功检查点写入并返回预置错误。
func (repository *batchCompletionRepositoryFake) MarkClaimedRowSuccess(_ context.Context, _ int64, _ string, _, _, _ string) (bool, error) {
	repository.marked++
	if repository.markErr != nil {
		return false, repository.markErr
	}
	if repository.markSuccess != nil {
		return *repository.markSuccess, nil
	}
	return true, nil
}

// batchPublishedItemRepositoryFake 保存本地商品写入测试结果。
type batchPublishedItemRepositoryFake struct {
	// item 保存最近一次写入的商品模型。
	item BatchPublishedItem
	// err 模拟本地商品写入失败。
	err error
}

// UpsertPublishedItem 记录商品写入并返回预置错误。
func (repository *batchPublishedItemRepositoryFake) UpsertPublishedItem(_ context.Context, item BatchPublishedItem) error {
	repository.item = item
	return repository.err
}

// batchPublishRuleRepositoryFake 保存自动化规则写入测试结果。
type batchPublishRuleRepositoryFake struct {
	// inputs 保存幂等规则写入请求。
	inputs []automationapp.RuleInput
	// err 模拟规则写入失败。
	err error
}

// EnsurePublishRule 记录规则请求并返回预置错误。
func (repository *batchPublishRuleRepositoryFake) EnsurePublishRule(_ context.Context, input automationapp.RuleInput) error {
	repository.inputs = append(repository.inputs, input)
	return repository.err
}

// batchItemGroupAssignerFake 记录模板发布归组请求并可模拟失败。
type batchItemGroupAssignerFake struct {
	// obsolete 表示重试时商品已手动归组；missing 表示重试时分组已删除。
	obsolete, missing bool
	// stateErr、dropErr 模拟重试时查询状态与清除目标的错误。
	stateErr, dropErr error
	// drops 保存清除目标分组的调用次数。
	drops int
	// cookieID、itemID、groupID 保存最近一次归组的目标账号、商品与分组。
	cookieID string
	itemID   string
	groupID  string
	// userID 保存最近一次归组使用的用户标识。
	userID int64
	// calls 保存归组调用次数。
	calls int
	// err 模拟归组失败，例如分组在预检后被删除。
	err error
}

// ItemGroupAssignmentState 返回测试预设的重试归组状态。
func (assigner *batchItemGroupAssignerFake) ItemGroupAssignmentState(context.Context, int64, string, string, string) (bool, bool, error) {
	return !assigner.obsolete && !assigner.missing, assigner.missing, assigner.stateErr
}

// DropItemGroupTarget 记录清除目标分组的请求并返回预置错误。
func (assigner *batchItemGroupAssignerFake) DropItemGroupTarget(context.Context, BatchRow, string) error {
	assigner.drops++
	return assigner.dropErr
}

// AssignItemGroup 记录归组目标并返回预置错误。
func (assigner *batchItemGroupAssignerFake) AssignItemGroup(_ context.Context, userID int64, cookieID, itemID, groupID string) error {
	assigner.userID = userID
	assigner.cookieID, assigner.itemID, assigner.groupID = cookieID, itemID, groupID
	assigner.calls++
	return assigner.err
}

// TestBatchLocalPublishServiceCompletesLocalState 验证远端成功后的本地商品、规则和检查点收口顺序。
func TestBatchLocalPublishServiceCompletesLocalState(t *testing.T) {
	// completionRepository 保存租约状态和成功检查点记录。
	completionRepository := &batchCompletionRepositoryFake{batch: BatchInfo{Status: "running", WorkerToken: "worker"}}
	// itemRepository 保存本地商品写入结果。
	itemRepository := &batchPublishedItemRepositoryFake{}
	// ruleRepository 保存自动化规则写入结果。
	ruleRepository := &batchPublishRuleRepositoryFake{}
	// service 是待验证的批量本地收口服务。
	service, err := NewBatchLocalPublishService(completionRepository, itemRepository, ruleRepository, &batchItemGroupAssignerFake{})
	if err != nil {
		t.Fatal(err)
	}
	// row 保存导入的商品和自动化配置。
	row := BatchRow{ID: 7, BatchID: "batch-1", CookieID: "cookie-1", Title: "导入标题", Description: "商品描述", Quantity: 2, AutomationJSON: `{"paid_delivery":{"enabled":true,"actions":[{"card_id":11,"delivery_count":2,"delay_seconds":3}]},"review_request":{"enabled":true,"after_shipped_hours":24,"message":"请评价","max_attempts":2,"delay_seconds":5}}`}
	// result 保存平台返回的非敏感商品结果。
	result := &BatchPublishResult{ItemID: "item-1", ItemURL: "https://example/item-1", Title: "平台标题", PriceText: "12.00", CategoryID: "cat-1", RawData: map[string]any{"ok": true}}
	// completeErr 保存本地收口结果。
	completeErr := service.Complete(context.Background(), 9, row, "worker", result)
	if completeErr != nil {
		t.Fatalf("本地收口失败: %v", completeErr)
	}
	if completionRepository.marked != 1 || itemRepository.item.ItemID != "item-1" || !itemRepository.item.MultiQuantityDelivery {
		t.Fatalf("本地商品或检查点状态异常: marked=%d item=%+v", completionRepository.marked, itemRepository.item)
	}
	if len(ruleRepository.inputs) != 2 || ruleRepository.inputs[0].Actions[1].ActionType != automationapp.ActionConfirmShipment || ruleRepository.inputs[1].TriggerType != automationapp.TriggerReviewMissingTimeout {
		t.Fatalf("自动化规则转换异常: %+v", ruleRepository.inputs)
	}
}

// TestBatchLocalPublishServiceRejectsLeaseLoss 验证租约丢失时不写入本地商品或成功检查点。
func TestBatchLocalPublishServiceRejectsLeaseLoss(t *testing.T) {
	// completionRepository 返回已转移到其他 worker 的批次租约。
	completionRepository := &batchCompletionRepositoryFake{batch: BatchInfo{Status: "running", WorkerToken: "other"}}
	// itemRepository 保存本地商品写入调用次数的替身。
	itemRepository := &batchPublishedItemRepositoryFake{}
	// ruleRepository 保存规则写入调用次数的替身。
	ruleRepository := &batchPublishRuleRepositoryFake{}
	// service 是待验证的批量本地收口服务。
	service, err := NewBatchLocalPublishService(completionRepository, itemRepository, ruleRepository, &batchItemGroupAssignerFake{})
	if err != nil {
		t.Fatal(err)
	}
	// completeErr 保存租约丢失后的错误。
	completeErr := service.Complete(context.Background(), 9, BatchRow{BatchID: "batch-1", AutomationJSON: `{}`}, "worker", &BatchPublishResult{ItemID: "item-1"})
	if !errors.Is(completeErr, context.Canceled) || itemRepository.item.ItemID != "" || completionRepository.marked != 0 {
		t.Fatalf("租约丢失处理异常: err=%v item=%+v marked=%d", completeErr, itemRepository.item, completionRepository.marked)
	}
}

// TestBatchLocalPublishServiceClassifiesPostWriteFailure 验证商品或规则写入失败会标记为不可自动重试的后置错误。
func TestBatchLocalPublishServiceClassifiesPostWriteFailure(t *testing.T) {
	// completionRepository 保存可用的当前 worker 租约。
	completionRepository := &batchCompletionRepositoryFake{batch: BatchInfo{Status: "running", WorkerToken: "worker"}}
	// itemRepository 模拟数据库商品写入故障。
	itemRepository := &batchPublishedItemRepositoryFake{err: errors.New("商品数据库不可用")}
	// ruleRepository 保存未被调用的规则写入替身。
	ruleRepository := &batchPublishRuleRepositoryFake{}
	// service 是待验证的批量本地收口服务。
	service, err := NewBatchLocalPublishService(completionRepository, itemRepository, ruleRepository, &batchItemGroupAssignerFake{})
	if err != nil {
		t.Fatal(err)
	}
	// completeErr 保存本地写入失败后的错误。
	completeErr := service.Complete(context.Background(), 9, BatchRow{BatchID: "batch-1", AutomationJSON: `{}`}, "worker", &BatchPublishResult{ItemID: "item-1"})
	// postErr 保存后置本地收口错误的类型化视图。
	var postErr *PostPublishError
	if !errors.As(completeErr, &postErr) || completionRepository.marked != 0 || len(ruleRepository.inputs) != 0 {
		t.Fatalf("后置错误分类异常: err=%v marked=%d rules=%d", completeErr, completionRepository.marked, len(ruleRepository.inputs))
	}
}

// TestBatchLocalPublishAssignsTemplateItemGroup 验证模板绑定分组的行在成功检查点之前归组，
// 未绑定行不归组，归组失败按后置错误处理且不写成功检查点。
func TestBatchLocalPublishAssignsTemplateItemGroup(t *testing.T) {
	// completionRepository 保存租约状态和成功检查点记录。
	completionRepository := &batchCompletionRepositoryFake{batch: BatchInfo{Status: "running", WorkerToken: "worker"}}
	// assigner 记录归组请求。
	assigner := &batchItemGroupAssignerFake{}
	// service 是待验证的批量本地收口服务。
	service, err := NewBatchLocalPublishService(completionRepository, &batchPublishedItemRepositoryFake{}, &batchPublishRuleRepositoryFake{}, assigner)
	if err != nil {
		t.Fatal(err)
	}
	// row 是绑定了分组的模板发布行。
	row := BatchRow{ID: 7, BatchID: "batch-1", CookieID: "cookie-1", Title: "模板商品", Quantity: 1, AutomationJSON: `{}`, ItemGroupID: "group-1"}
	// result 保存平台返回的非敏感商品结果。
	result := &BatchPublishResult{ItemID: "item-9", Title: "模板商品", PriceText: "9.90"}
	// completeErr 保存绑定分组行的收口结果，期望归组后成功。
	if completeErr := service.Complete(context.Background(), 1, row, "worker", result); completeErr != nil {
		t.Fatalf("绑定分组行收口应成功: %v", completeErr)
	}
	if assigner.userID != 1 || assigner.calls != 1 || assigner.cookieID != "cookie-1" || assigner.itemID != "item-9" || assigner.groupID != "group-1" {
		t.Fatalf("归组目标异常: %+v", assigner)
	}
	if completionRepository.marked != 1 {
		t.Fatalf("成功检查点应写入一次: %d", completionRepository.marked)
	}
	// row 改为未绑定分组，收口不应再归组。
	row.ItemGroupID = ""
	// completeErr 保存未绑定行的收口结果。
	if completeErr := service.Complete(context.Background(), 1, row, "worker", result); completeErr != nil {
		t.Fatalf("未绑定行收口应成功: %v", completeErr)
	}
	if assigner.calls != 1 {
		t.Fatalf("未绑定行不应归组: calls=%d", assigner.calls)
	}
	// assigner 改为模拟分组已被删除，绑定行应得到后置错误且不写成功检查点。
	assigner.err = errors.New("商品分组不存在")
	row.ItemGroupID = "group-gone"
	// completeErr 保存归组失败的收口结果。
	completeErr := service.Complete(context.Background(), 1, row, "worker", result)
	// postErr 保存后置错误类型断言结果。
	var postErr *PostPublishError
	if !errors.As(completeErr, &postErr) {
		t.Fatalf("归组失败应为后置错误: %v", completeErr)
	}
	if completionRepository.marked != 2 {
		t.Fatalf("归组失败不应写成功检查点: marked=%d", completionRepository.marked)
	}
	// 重试行已带远端商品标识：分组已删除或商品已手动归组时不再归组，直接收口成功。
	assigner.obsolete = true
	row.ItemID = "item-9"
	// callsBefore 是重试前的归组调用次数。
	callsBefore := assigner.calls
	// retryErr 是无需归组的重试收口结果。
	if retryErr := service.Complete(context.Background(), 1, row, "worker", result); retryErr != nil || assigner.calls != callsBefore {
		t.Fatalf("无需归组的重试应直接成功: err=%v calls=%d", retryErr, assigner.calls)
	}
	// 重试时仍需归组则照常调用。
	assigner.obsolete, assigner.err = false, nil
	// pendingErr 是仍需归组的重试收口结果。
	if pendingErr := service.Complete(context.Background(), 1, row, "worker", result); pendingErr != nil || assigner.calls != callsBefore+1 {
		t.Fatalf("仍需归组的重试应归组: err=%v calls=%d", pendingErr, assigner.calls)
	}
	// 分组已删除的重试提示一次并清除目标；查询与清除失败同样报错且不标记成功。
	markedBefore := completionRepository.marked
	// failing 是逐个设置的失败场景。
	for _, failing := range []func(){
		func() { assigner.missing = true },
		func() { assigner.missing, assigner.dropErr = true, errors.New("清除失败") },
		func() { assigner.missing, assigner.dropErr, assigner.stateErr = false, nil, errors.New("查询失败") },
	} {
		failing()
		// failedErr 是当前场景的收口结果。
		failedErr := service.Complete(context.Background(), 1, row, "worker", result)
		if !errors.As(failedErr, &postErr) {
			t.Fatalf("应为后置错误: %v", failedErr)
		}
	}
	if completionRepository.marked != markedBefore || assigner.drops != 2 || assigner.calls != callsBefore+1 {
		t.Fatalf("失败场景不应归组或标记成功: marked=%d drops=%d calls=%d", completionRepository.marked, assigner.drops, assigner.calls)
	}
}
