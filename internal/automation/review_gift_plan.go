package automation

import (
	"context"
	"encoding/json"
	"strings"

	"xianyu-go/internal/db"
	"xianyu-go/internal/orderspec"
)

const (
	// reasonGiftOrderSpecMissing 是规则按规格配置赠品、而订单没有规格信息时的跳过原因。
	reasonGiftOrderSpecMissing = "订单没有规格信息，无法确定对应的赠品，请先同步该订单，再在订单详情中补发评价赠品"
	// reasonGiftSpecMismatch 是订单规格在规则中没有对应赠品时的跳过原因。
	reasonGiftSpecMismatch = "规则中没有与订单规格对应的赠品，请补充该规格的赠品，再在订单详情中补发评价赠品"
)

// planReviewGift 返回评价赠品规则对 task 实际要执行的动作：发卡与模板动作只保留规格匹配的，其他启用动作原样保留。
// 不匹配的动作不能进入冻结计划，否则运行会逐个等待它们的延时，其卡密组停用时还会让匹配的赠品发不出去。
func planReviewGift(task Task, actions []db.AutomationAction) []db.AutomationAction {
	// out 是按规则顺序保留的动作。
	out := make([]db.AutomationAction, 0, len(actions))
	// action 是当前规则动作。
	for _, action := range actions {
		if action.Enabled && (!isDeliveryAction(action) || actionMatchesOrderSpec(task, action)) {
			out = append(out, action)
		}
	}
	return out
}

// reviewGiftMismatchReason 返回评价赠品规则没有适用于 task 订单规格的赠品时的原因；有匹配赠品、规则只发文本或非评价任务时返回空串。
// task 必须已合并本地订单规格；AllowAllItems 在这里按 rule 重新计算，调用方无需预先设置。
func reviewGiftMismatchReason(task Task, rule db.AutomationRule) string {
	if task.TriggerType != TriggerBuyerReviewed {
		return ""
	}
	task.AllowAllItems = ruleAllowsAllItems(rule, task.TriggerType)
	// configured 表示规则至少有一个启用的发卡或模板动作。
	configured := false
	// action 是当前规则动作。
	for _, action := range rule.Actions {
		if !action.Enabled || !isDeliveryAction(action) {
			continue
		}
		if actionMatchesOrderSpec(task, action) {
			return ""
		}
		configured = true
	}
	switch {
	case !configured:
		return ""
	case strings.TrimSpace(task.SpecName) == "" && strings.TrimSpace(task.SpecValue) == "":
		return reasonGiftOrderSpecMissing
	default:
		return reasonGiftSpecMismatch
	}
}

// giftCoversAllSpecs 判断评价赠品规则是否对全部商品、全部规格发同一份赠品：未限定商品和名称，且没有任何启用动作填写规格。
// 这类规则无从得知各商品的规格，编辑器也不要求填写，因此留空表示不区分规格；配置无法解析时不扩大范围。
func giftCoversAllSpecs(rule db.AutomationRule) bool {
	if rule.TriggerType != TriggerBuyerReviewed || rule.ItemID != "" {
		return false
	}
	// condition、conditionErr 是规则的商品名称条件及解析错误。
	condition, conditionErr := orderspec.ParseProductMatch(rule.ConfigJSON)
	if conditionErr != nil || condition.Mode != "" {
		return false
	}
	// action 是当前规则动作。
	for _, action := range rule.Actions {
		if !action.Enabled || !isDeliveryAction(action) {
			continue
		}
		// spec 是动作配置中的规格列。
		var spec struct {
			// Name 是规格名称。
			Name string `json:"spec_name"`
			// Value 是规格值。
			Value string `json:"spec_value"`
		}
		if json.Unmarshal([]byte(action.ConfigJSON), &spec) != nil || strings.TrimSpace(spec.Name) != "" || strings.TrimSpace(spec.Value) != "" {
			return false
		}
	}
	return true
}

// skipUnmatchedReviewGift 在没有适用赠品时记录原因并返回 true；此时不占用买家每日名额，也不创建运行，之后仍可人工补发。
func (r automationRunCoordinator) skipUnmatchedReviewGift(ctx context.Context, task Task, rule db.AutomationRule) bool {
	// reason 是跳过原因，为空表示可以继续。
	reason := reviewGiftMismatchReason(task, rule)
	if reason == "" {
		return false
	}
	logReviewGift(ctx, r.logger, task, "评价赠品未执行", "stage", "plan", "reason", "no_matching_spec", "rule_id", rule.ID,
		"order_has_spec", reason == reasonGiftSpecMismatch)
	r.audit.skipped(ctx, task, reason)
	return true
}
