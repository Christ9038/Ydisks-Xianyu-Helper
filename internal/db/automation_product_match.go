package db

import (
	"context"
	"database/sql"
	"errors"
	"xianyu-go/internal/orderspec"
)

// Match 查询某事件可触发的规则。商品级规则存在时只返回商品级规则；
// 没有商品级规则时才回退到账号级规则；付款发货还要求账号级规则显式确认适用于全部商品。
// ctx 控制查询取消，cookieID、itemID 和 triggerType 限定范围；返回最高优先级的安全候选和数据库错误。
func (a *AutomationRules) Match(ctx context.Context, cookieID, itemID, triggerType string) ([]AutomationRule, error) {
	// out、err 保存按账号和商品隔离的候选及查询错误。
	out, err := a.matchScope(ctx, cookieID, itemID, itemID, triggerType)
	if err != nil || len(out) > 0 || itemID == "" {
		return highestPriorityRule(confirmedDeliveryRules(out, triggerType)), err
	}
	out, err = a.matchScope(ctx, cookieID, "", itemID, triggerType)
	return highestPriorityRule(confirmedDeliveryRules(out, triggerType)), err
}

// highestPriorityRule 封装highest优先级规则业务协调。
func highestPriorityRule(rules []AutomationRule) []AutomationRule {
	if len(rules) <= 1 {
		return rules
	}
	return rules[:1]
}

// matchScope 封装matchScope业务协调。
func (a *AutomationRules) matchScope(ctx context.Context, cookieID, itemID, eventItemID, triggerType string) ([]AutomationRule, error) {
	// rows、err 用于本次流程后续判断的rows、err
	rows, err := a.DB.QueryContext(ctx, `
SELECT r.id,r.user_id,COALESCE(r.cookie_id,''),r.item_id,COALESCE(i.item_title,''),r.name,r.trigger_type,r.enabled,
       r.priority,r.config_json,r.sku_migration_status,r.created_at,r.updated_at
  FROM automation_rules r
  LEFT JOIN item_info i ON i.cookie_id=r.cookie_id AND i.item_id=r.item_id AND i.deleted_at IS NULL
 WHERE r.deleted_at IS NULL
   AND r.enabled=1
	AND (r.cookie_id=? OR r.cookie_id IS NULL)
	AND EXISTS (SELECT 1 FROM cookies owner WHERE owner.id=? AND owner.user_id=r.user_id)
	AND r.trigger_type=?
	AND r.item_id=?
	AND r.sku_migration_status='ready'
	ORDER BY r.priority ASC, r.id ASC`, cookieID, cookieID, triggerType, itemID)
	if err != nil {
		return nil, err
	}
	// out 保存游标关闭后再加载动作的规则基础字段。
	out := []AutomationRule{}
	for rows.Next() {
		// r 用于本次流程后续判断的r
		var r AutomationRule
		// enabled 用于本次流程后续判断的启用状态
		var enabled int
		if // err 用于本次流程后续判断的err
		err := rows.Scan(&r.ID, &r.UserID, &r.CookieID, &r.ItemID, &r.ItemTitle, &r.Name, &r.TriggerType,
			&enabled, &r.Priority, &r.ConfigJSON, &r.SKUMigrationStatus, &r.CreatedAt, &r.UpdatedAt); err != nil {
			_ = rows.Close()
			return nil, err
		}
		r.Enabled = enabled != 0
		out = append(out, r)
	}
	// rowsErr 保存规则匹配游标遍历错误。
	rowsErr := rows.Err()
	// closeErr 保存规则匹配游标关闭错误。
	closeErr := rows.Close()
	if rowsErr != nil {
		return nil, rowsErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	// matchedNames 保存名称匹配候选；名称规则与具体商品一样优先于全商品兜底。
	matchedNames := []AutomationRule{}
	// generic 保存旧的全商品规则，保持原有优先级顺序。
	generic := []AutomationRule{}
	// candidate 是待核对名称条件的候选，解析失败时不能扩大范围。
	for _, candidate := range out {
		// condition、conditionErr 保存明确的商品条件及解析错误。
		condition, conditionErr := orderspec.ParseProductMatch(candidate.ConfigJSON)
		if conditionErr != nil {
			continue
		}
		if condition.Mode == "" {
			generic = append(generic, candidate)
			continue
		}
		// title、multi 保存当前事件双键商品事实；缺失或读取失败不猜测匹配；标题为 NULL 时按空标题处理，只是不命中名称规则，不影响通用规则。
		var title string
		// multi 是该实际账号商品的权威多规格标记。
		var multi bool
		// factErr 是本地商品读取错误，不能用规则中的名称作为商品事实。
		factErr := a.DB.QueryRowContext(ctx, `SELECT COALESCE(item_title,''),COALESCE(is_multi_spec,0) FROM item_info WHERE cookie_id=? AND item_id=? AND deleted_at IS NULL`, cookieID, eventItemID).Scan(&title, &multi)
		if errors.Is(factErr, sql.ErrNoRows) {
			continue
		}
		if factErr != nil {
			return nil, factErr
		}
		if condition.MatchesTitle(title, multi) {
			matchedNames = append(matchedNames, candidate)
		}
	}
	if len(matchedNames) > 0 {
		out = matchedNames
	} else {
		out = generic
	}
	for /* index 表示当前待加载动作的规则位置。 */ index := range out {
		// acts、err 保存当前匹配规则的动作列表及加载错误。
		acts, err := a.Actions(ctx, out[index].ID)
		if err != nil {
			return nil, err
		}
		out[index].Actions = acts
	}
	return out, nil
}
