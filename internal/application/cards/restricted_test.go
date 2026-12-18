package cards

import (
	"context"
	"errors"
	"testing"
)

// TestValidateRestrictedUpdate 覆盖受限身份更新的全部放行与拒绝分支，以及浏览器会话不受限。
func TestValidateRestrictedUpdate(t *testing.T) {
	// complete 是字段齐全的受限文本写入。
	complete := Draft{Restricted: true, Type: "text", EnabledSet: true}
	// cases 列出现有类型、请求与期望错误种类。
	cases := []struct {
		// existing 是现有卡密组类型。
		existing string
		// draft 是更新请求。
		draft Draft
		// forbidden、invalid 表示期望的错误种类。
		forbidden, invalid bool
	}{
		{existing: "data", draft: Draft{Type: "text"}},
		{existing: "text", draft: complete},
		{existing: "api", draft: complete, forbidden: true},
		{existing: "text", draft: Draft{Restricted: true, Type: "api", EnabledSet: true}, forbidden: true},
		{existing: "text", draft: Draft{Restricted: true, Type: "text"}, invalid: true},
		{existing: "text", draft: Draft{Restricted: true, Type: "text", EnabledSet: true, APIConfig: "{}"}, forbidden: true},
		{existing: "data", draft: complete, forbidden: true},
		{existing: "data", draft: Draft{Restricted: true, Type: "data", EnabledSet: true}},
		{existing: "data", draft: Draft{Restricted: true, Type: "data", EnabledSet: true, DataContentSet: true}, invalid: true},
		{existing: "data", draft: Draft{Restricted: true, Type: "data", EnabledSet: true, DataContentSet: true, ExpectedDataContentSet: true}},
	}
	// index、item 是当前用例。
	for index, item := range cases {
		// err 是校验结果。
		err := validateRestrictedUpdate(Card{Type: item.existing}, item.draft)
		// restricted、validation 用于识别错误种类。
		var restricted *RestrictedError
		// validation 用于识别字段校验错误。
		var validation *ValidationError
		if errors.As(err, &restricted) != item.forbidden || errors.As(err, &validation) != item.invalid || (err != nil) != (item.forbidden || item.invalid) {
			t.Errorf("case %d: err=%v", index, err)
		}
	}
}

// TestDeleteRestricted 覆盖受限删除的身份、归属、API 卡、引用冲突和成功分支。
func TestDeleteRestricted(t *testing.T) {
	// inUse 是仓储返回的引用冲突。
	inUse := &InUseError{ActiveRules: 1}
	// repository 是可观测的持久化替身。
	repository := &cardRepositoryStub{card: Card{ID: 3, UserID: 7, Type: "text"}, deleteErr: inUse}
	// service 是被测应用服务。
	service := NewService(repository)
	// ctx 是本测试使用的非取消上下文。
	ctx := context.Background()
	// err 是当前分支的删除结果。
	if err := service.DeleteRestricted(ctx, 0, 3); !errors.Is(err, ErrInvalidUser) {
		t.Fatalf("无效用户 err=%v", err)
	}
	// err 是当前分支的调用结果。
	if err := service.DeleteRestricted(ctx, 8, 3); !errors.Is(err, ErrForbidden) || repository.deletedCardID != 0 {
		t.Fatalf("越权 err=%v deleted=%d", err, repository.deletedCardID)
	}
	// err 是当前分支的调用结果。
	if err := service.DeleteRestricted(ctx, 7, 3); !errors.Is(err, inUse) {
		t.Fatalf("引用冲突 err=%v", err)
	}
	repository.deleteErr, repository.card.Type, repository.deletedCardID = nil, "api", 0
	// restricted 用于识别受限身份拒绝。
	var restricted *RestrictedError
	// err 是当前分支的调用结果。
	if err := service.DeleteRestricted(ctx, 7, 3); !errors.As(err, &restricted) || repository.deletedCardID != 0 {
		t.Fatalf("API 卡 err=%v deleted=%d", err, repository.deletedCardID)
	}
	repository.card.Type = "text"
	// err 是当前分支的调用结果。
	if err := service.DeleteRestricted(ctx, 7, 3); err != nil || repository.deletedCardID != 3 {
		t.Fatalf("成功删除 err=%v deleted=%d", err, repository.deletedCardID)
	}
}

// TestRestrictedUpdateKeepsOmittedFields 验证受限更新省略说明与延迟时沿用现有值，显式提交时覆盖。
func TestRestrictedUpdateKeepsOmittedFields(t *testing.T) {
	// repository 保存带延时发货与说明的现有卡密组。
	repository := &cardRepositoryStub{card: Card{ID: 3, UserID: 7, Type: "text", Description: "说明", DelaySeconds: 600}}
	// service 是被测应用服务。
	service := NewService(repository)
	// draft 是省略说明与延迟的受限更新。
	draft := Draft{Restricted: true, Name: "n", Type: "text", TextContent: "新链接", Enabled: true, EnabledSet: true}
	// err 是更新结果。
	if err := service.Update(context.Background(), 7, 3, draft); err != nil || repository.updatedCard.Description != "说明" || repository.updatedCard.DelaySeconds != 600 {
		t.Fatalf("沿用现有值 err=%v card=%+v", err, repository.updatedCard)
	}
	draft.DescriptionSet, draft.DelaySecondsSet = true, true
	// err 是当前分支的调用结果。
	if err := service.Update(context.Background(), 7, 3, draft); err != nil || repository.updatedCard.Description != "" || repository.updatedCard.DelaySeconds != 0 {
		t.Fatalf("显式清空 err=%v card=%+v", err, repository.updatedCard)
	}
}
