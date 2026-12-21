package automation

import (
	"context"
	"testing"
)

// TestRuleProductMatchingValidation 验证可选账号、商品归属与完整规格校验。
func TestRuleProductMatchingValidation(t *testing.T) {
	// service 使用明确拒绝账号归属的替身，未选账号时不执行虚假的空账号检查。
	service := NewRuleService(&ruleRepositoryFake{}, &ruleOwnershipFake{accountOwnedSet: true, accountOwned: false})
	// draft 是无需平台商品上下文的单规格名称规则。
	draft := RuleDraft{TriggerType: TriggerOrderPaid, Enabled: true, ConfigJSON: `{"product_match_mode":"name","product_name":"会员","product_spec":"single"}`, Actions: []ActionDraft{{ActionType: ActionSendCard, CardID: 1, ConfigJSON: `{}`}}}
	if /* err 是可选账号规则校验结果。 */ _, err := service.Normalize(context.Background(), 1, draft); err != nil {
		t.Fatal(err)
	}
	draft.CookieID = "foreign"
	if /* err 是外部账号拒绝结果。 */ _, err := service.Normalize(context.Background(), 1, draft); err == nil {
		t.Fatal("不能接受外部账号")
	}
	draft.CookieID = ""
	draft.ItemID = "unscoped-item"
	if /* err 是具体商品丢失账号时的拒绝结果。 */ _, err := service.Normalize(context.Background(), 1, draft); err == nil {
		t.Fatal("具体商品不能丢失实际账号")
	}
	draft.ItemID = ""
	draft.ConfigJSON = `{"product_match_mode":"name","product_name":"会员","product_spec":"multi"}`
	if /* err 是不完整多规格动作拒绝结果。 */ _, err := service.Normalize(context.Background(), 1, draft); err == nil {
		t.Fatal("多规格动作必须填写完整规格")
	}
	draft.Actions[0].ConfigJSON = `{"spec_name":"版本","spec_value":"年度"}`
	if /* err 是完整单维 SKU 校验结果。 */ _, err := service.Normalize(context.Background(), 1, draft); err != nil {
		t.Fatal(err)
	}
}
