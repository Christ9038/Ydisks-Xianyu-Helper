package automation

import (
	"context"
	"errors"
	"strings"
	"xianyu-go/internal/orderspec"
)

// normalize 复用创建和更新规则的输入校验，仅由调用方决定可保留的停用模板集合。
func (s *RuleService) normalize(ctx context.Context, userID int64, draft RuleDraft, allowedDisabledTemplateIDs map[int64]int64) (RuleInput, error) {
	if s == nil || s.repository == nil || s.ownership == nil || userID <= 0 {
		return RuleInput{}, ErrInvalidInput
	}
	draft.CookieID = strings.TrimSpace(draft.CookieID)
	draft.ItemID = strings.TrimSpace(draft.ItemID)
	draft.Name = strings.TrimSpace(draft.Name)
	draft.TriggerType = strings.TrimSpace(draft.TriggerType)
	if draft.TriggerType != TriggerOrderCreated && draft.TriggerType != TriggerOrderPaid && draft.TriggerType != TriggerBuyerReviewed && draft.TriggerType != TriggerReviewMissingTimeout {
		return RuleInput{}, errors.New("不支持的触发类型")
	}
	// owned 表示账号是否归当前用户所有；err 表示归属查询失败。
	owned, err := true, error(nil)
	if draft.CookieID != "" {
		owned, err = s.ownership.OwnsAccount(ctx, userID, draft.CookieID)
	}
	if err != nil {
		return RuleInput{}, err
	}
	if !owned {
		return RuleInput{}, errors.New("账号不存在或不属于当前用户")
	}
	if draft.ItemID != "" {
		if draft.CookieID == "" {
			return RuleInput{}, errors.New("指定商品必须携带商品实际所属账号")
		}
		owned, err = s.ownership.OwnsItem(ctx, userID, draft.CookieID, draft.ItemID)
		if err != nil {
			return RuleInput{}, err
		}
		if !owned {
			return RuleInput{}, errors.New("商品不属于当前用户")
		}
	}
	if draft.Priority <= 0 {
		draft.Priority = 100
	}
	if draft.ConfigJSON == "" {
		draft.ConfigJSON = "{}"
	}
	if !isJSONObject(draft.ConfigJSON) {
		return RuleInput{}, errors.New("规则配置必须是 JSON 对象")
	}
	// productCondition、conditionErr 保存名称条件及严格配置校验结果，旧配置零值不改变匹配范围。
	productCondition, conditionErr := orderspec.ParseProductMatch(draft.ConfigJSON)
	if conditionErr != nil {
		return RuleInput{}, conditionErr
	}
	if productCondition.Mode != "" && draft.ItemID != "" {
		return RuleInput{}, errors.New("名称匹配不能同时指定商品")
	}
	if len(draft.Actions) == 0 {
		return RuleInput{}, errors.New("至少需要一个自动化动作")
	}
	if draft.Name == "" {
		draft.Name = defaultRuleName(draft.TriggerType, draft.ItemID)
	}
	// actions 是规范化后的动作列表；flags 汇总启用动作类型，供触发类型组合校验使用。
	actions, flags, actionsErr := s.normalizeDraftActions(ctx, userID, draft.TriggerType, draft.Actions, allowedDisabledTemplateIDs)
	if actionsErr != nil {
		return RuleInput{}, actionsErr
	}
	// specErr 保存多 SKU 规格契约校验错误。
	if specErr := normalizeRuleSKUConfigs(ctx, s.ownership, userID, draft.CookieID, draft.ItemID, actions, productCondition); specErr != nil {
		return RuleInput{}, specErr
	}
	// combinationErr 表示触发类型与启用动作组合不满足业务约束。
	if combinationErr := validateTriggerActionCombination(draft.TriggerType, flags); combinationErr != nil {
		return RuleInput{}, combinationErr
	}
	// 跨账号改价规则在执行时仍经过既有 AI 议价优先门禁；不能用空账号查询或推断账号设置。
	if draft.Enabled && flags.hasAdjustPrice && draft.CookieID != "" {
		// aiEnabled 表示账号是否已经采用 AI 议价；aiErr 是非敏感设置读取错误。
		aiEnabled, aiErr := s.ownership.AIReplyEnabled(ctx, draft.CookieID)
		if aiErr != nil {
			return RuleInput{}, aiErr
		}
		if aiEnabled {
			return RuleInput{}, ErrPricingModeConflict
		}
	}
	return RuleInput{UserID: userID, CookieID: draft.CookieID, ItemID: draft.ItemID, Name: draft.Name,
		TriggerType: draft.TriggerType, Enabled: draft.Enabled, Priority: draft.Priority,
		ConfigJSON: draft.ConfigJSON, SKUMigrationStatus: "ready", Actions: actions}, nil
}
