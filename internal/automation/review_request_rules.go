package automation

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/db"
)

// reviewRequestRuleDue 封装review请求规则Due业务协调。
func reviewRequestRuleDue(order db.Order, rule db.AutomationRule) bool {
	if db.NormalizeOrderStatus(strings.TrimSpace(order.OrderStatus)) == "cancelled" {
		return false
	}
	// cfg 用于本次流程后续判断的cfg
	cfg := parseReviewRuleConfig(rule.ConfigJSON)
	if cfg.MaxAttempts > 0 && order.ReviewRequestCount >= cfg.MaxAttempts {
		return false
	}
	// baseRaw 用于本次流程后续判断的base原始
	baseRaw := firstNonEmpty(order.ShippedAt, order.UpdatedAt, order.CreatedAt)
	if cfg.Basis == reviewBasisCompleted {
		// 以买家确认收货时间为计时起点；尚未确认收货的订单不求评价。
		if strings.TrimSpace(order.CompletedAt) == "" {
			return false
		}
		baseRaw = order.CompletedAt
	} else if !order.SystemShipped && strings.TrimSpace(order.CompletedAt) != "" {
		// 查询为支持“确认收货后”规则放宽了发货条件；按发货计时的规则仍只处理系统发货订单。
		return false
	}
	// shippedAt 是订单发货时间基点，回溯窗口始终以它为准，与是否已求评过无关。
	shippedAt := parseDBTime(baseRaw)
	// 规则停用期间积压的旧订单在重新启用时不得被补发：发货已超出回溯窗口的订单一律跳过。
	if !shippedAt.IsZero() && time.Since(shippedAt) > time.Duration(cfg.effectiveLookbackHours())*time.Hour {
		return false
	}
	// waitHours 用于本次流程后续判断的waitHours
	waitHours := cfg.AfterShippedHours
	if order.ReviewRequestCount > 0 && strings.TrimSpace(order.LastReviewRequestAt) != "" {
		baseRaw = order.LastReviewRequestAt
		waitHours = cfg.RepeatIntervalHours
	}
	// base 用于本次流程后续判断的base
	base := parseDBTime(baseRaw)
	if base.IsZero() {
		return false
	}
	return time.Since(base) >= time.Duration(waitHours)*time.Hour
}

// reviewRuleConfig 用于本次流程后续判断的review规则配置
type reviewRuleConfig struct {
	AfterShippedHours   int
	RepeatIntervalHours int
	MaxAttempts         int
	// MaxLookbackHours 是回溯窗口小时数：发货时间早于该窗口的订单不再求评价；0 表示使用默认值。
	MaxLookbackHours int
	// Basis 是首次等待的计时起点：shipped（默认，发货时间）或 completed（买家确认收货时间）。
	Basis string
}

// reviewBasisCompleted 表示求评价按买家确认收货时间计时。
const reviewBasisCompleted = "completed"

// effectiveLookbackHours 返回实际生效的回溯窗口小时数。
//
// 未显式配置时取「走完全部求评流程所需时长 + 24 小时」，让正常流程不受影响，
// 同时过滤规则停用期间积压的历史订单；显式配置不大于首次等待时长时上调到首次等待时长加 24 小时，
// 避免规则永远无法触发。
func (c reviewRuleConfig) effectiveLookbackHours() int {
	// minHours 是正常走完全部求评次数所需的最短时长。
	minHours := c.AfterShippedHours + (c.MaxAttempts-1)*c.RepeatIntervalHours
	if c.MaxLookbackHours <= 0 {
		return minHours + 24
	}
	if c.MaxLookbackHours <= c.AfterShippedHours {
		// 回溯窗口不大于首次等待时长时，订单到期的同一刻就已超出窗口，规则永远不会触发；至少保留 24 小时的发送机会。
		return c.AfterShippedHours + 24
	}
	return c.MaxLookbackHours
}

// parseReviewRuleConfig 封装parseReview规则配置业务协调。
func parseReviewRuleConfig(raw string) reviewRuleConfig {
	// cfg 用于本次流程后续判断的cfg
	cfg := reviewRuleConfig{AfterShippedHours: 72, RepeatIntervalHours: 24, MaxAttempts: 1}
	if strings.TrimSpace(raw) == "" {
		return cfg
	}
	// m 用于本次流程后续判断的m
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return cfg
	}
	// basis 是规则配置的计时起点字符串，缺省或非法按发货计时。
	if basis, _ := m["basis"].(string); strings.TrimSpace(basis) == reviewBasisCompleted {
		cfg.Basis = reviewBasisCompleted
	}
	// 首次等待小时允许显式为 0（计时起点后立即发送，可用作发货后提醒收货）；字段缺失、负数、小数或非数字保持默认 72。
	if // v、ok 分别是显式配置的首次等待小时数及其是否为合法非负整数。
	v, ok := nonNegativeIntField(m, "after_shipped_hours"); ok {
		cfg.AfterShippedHours = v
	}
	// 兼容旧字段 first_delay_hours：保持其历史语义，只有大于 0 时才覆盖，显式 0 不得把既有规则改成立即发送。
	if // v、ok 分别是旧字段的首次等待小时数及其是否为合法非负整数。
	v, ok := nonNegativeIntField(m, "first_delay_hours"); ok && v > 0 {
		cfg.AfterShippedHours = v
	}
	if // v 用于本次流程后续判断的v
	v := intFromAny(m["repeat_interval_hours"]); v > 0 {
		cfg.RepeatIntervalHours = v
	}
	if // v 用于本次流程后续判断的v
	v := intFromAny(m["max_attempts"]); v > 0 {
		cfg.MaxAttempts = v
	}
	if // v 是显式配置的回溯窗口小时数，非正值保持默认
	v := intFromAny(m["max_lookback_hours"]); v > 0 {
		cfg.MaxLookbackHours = v
	}
	return cfg
}

// nonNegativeIntField 读取规则配置 m 中 key 对应的小时数；仅当字段存在且为可解析的非负整数（JSON 整数或整数字符串）时
// 返回该值和 true，用于区分“显式填 0”与“未配置”。字段缺失、负数、小数、空串或无法解析时返回 0 和 false，调用方保留默认值；
// 小数不得截断，否则 0.5 会被误当作 0（立即发送）。
func nonNegativeIntField(m map[string]any, key string) (int, bool) {
	// raw、present 分别是配置中该字段的原始 JSON 值以及字段是否出现。
	raw, present := m[key]
	if !present {
		return 0, false
	}
	switch // x 是字段原始值的具体类型分支。
	x := raw.(type) {
	case float64:
		if x < 0 || x != math.Trunc(x) {
			return 0, false
		}
		return int(x), true
	case int:
		if x < 0 {
			return 0, false
		}
		return x, true
	case string:
		// n、err 分别是数字字符串解析出的小时数和解析错误。
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil || n < 0 {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// intFromAny 封装intFromAny业务协调。
func intFromAny(v any) int {
	switch // x 用于本次流程后续判断的x
	x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		// n 用于本次流程后续判断的n
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

// parseDBTime 封装parseDB时间业务协调。
func parseDBTime(s string) time.Time {
	// layout 表示当前遍历过程中的layout
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999Z07:00", // Postgres TEXT(CURRENT_TIMESTAMP)
		"2006-01-02 15:04:05.999999999Z07",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05Z07",
		"2006-01-02 15:04:05", // SQLite/MySQL 历史值；按既有 UTC 约定解释
	} {
		if // t、err 用于本次流程后续判断的t、err
		t, err := time.ParseInLocation(layout, strings.TrimSpace(s), time.UTC); err == nil {
			return t
		}
	}
	return time.Time{}
}
