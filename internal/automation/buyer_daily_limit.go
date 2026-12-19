package automation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"xianyu-go/internal/db"
)

// reasonBuyerDailyLimit 是同一买家当天名额已被其他订单占用时记录的跳过原因。
const reasonBuyerDailyLimit = "同一买家今日已发送过评价赠品"

// buyerDailyClaimRetention 是占位记录的保留时长，只有当天记录参与判断，多留几天便于排查。
const buyerDailyClaimRetention = 7 * 24 * time.Hour

// buyerDailyClaimDayLayout 是占位日期的文本格式。
const buyerDailyClaimDayLayout = "2006-01-02"

// ruleBuyerDailyOnce 判断评价赠品或求评价规则是否开启“同一买家每天只发一次”。
func ruleBuyerDailyOnce(rule db.AutomationRule) bool {
	if rule.TriggerType != TriggerBuyerReviewed && rule.TriggerType != TriggerReviewMissingTimeout {
		return false
	}
	// config 是规则配置中的每日限制开关。
	var config struct {
		// BuyerDailyOnce 表示同一买家每个北京时间自然日只发一次。
		BuyerDailyOnce bool `json:"buyer_daily_once"`
	}
	return json.Unmarshal([]byte(rule.ConfigJSON), &config) == nil && config.BuyerDailyOnce
}

// buyerDailyClaimFor 返回 task 在 rule 下需要占用的当日名额；limited 为 false 表示不受限制。
// 人工补发是用户的明确操作，缺少买家或订单标识时无法判定归属，这两类都不限制。
func buyerDailyClaimFor(task Task, rule db.AutomationRule) (claim db.BuyerDailyClaim, limited bool) {
	if !ruleBuyerDailyOnce(rule) || task.Source == "manual" || strings.TrimSpace(task.BuyerID) == "" || task.OrderID == "" {
		return db.BuyerDailyClaim{}, false
	}
	return db.BuyerDailyClaim{CookieID: task.AccountID, BuyerID: strings.TrimSpace(task.BuyerID), TriggerType: rule.TriggerType,
		Day: beijingNow().Format(buyerDailyClaimDayLayout), OrderID: task.OrderID}, true
}

// claimBuyerDaily 在创建运行前占用当日名额；返回 false 表示同一买家今天已由其他订单发送，应跳过本次。
// 该事件此前已收口的运行不再占位，避免次日的重复推送白白消耗买家当天名额。读取失败返回错误，不得放行。
func (r automationRunCoordinator) claimBuyerDaily(ctx context.Context, task Task, rule db.AutomationRule, triggerKey string) (bool, error) {
	// claim、limited 是本次需要占用的名额及是否受限。
	claim, limited := buyerDailyClaimFor(task, rule)
	if !limited {
		return true, nil
	}
	// settled、readErr 是同一事件的既有运行及读取错误；不存在时按首次事件处理。
	settled, readErr := r.store.Automation.GetRunByRuleAndTrigger(ctx, rule.ID, triggerKey)
	if readErr == nil && settled != nil && settled.Status != "failed" {
		return true, nil
	}
	// claimed、err 是占位结果及错误。
	claimed, err := r.store.Automation.ClaimBuyerDaily(ctx, claim)
	if err != nil {
		return false, fmt.Errorf("占用买家每日发送名额: %w", err)
	}
	if !claimed && task.TriggerType == TriggerBuyerReviewed {
		logReviewGiftBlocked(ctx, r.logger, task, "buyer_daily_limit", "already_sent_today")
		r.audit.skipped(ctx, task, reasonBuyerDailyLimit)
	}
	return claimed, nil
}

// reviewRequestBuyerTaken 判断求评价任务的买家当天名额是否已被其他订单占用；占用时本轮静默跳过，次日再发。
func (s *Scheduler) reviewRequestBuyerTaken(ctx context.Context, task Task, rule db.AutomationRule) bool {
	// claim、limited 是本次需要占用的名额及是否受限。
	claim, limited := buyerDailyClaimFor(task, rule)
	if !limited {
		return false
	}
	// taken、err 是名额占用情况及读取错误；读取失败时本轮不发送。
	taken, err := s.center.store.Automation.HasBuyerDailyClaimByOther(ctx, claim)
	if err != nil {
		s.center.logger.Warn("查询买家每日发送名额失败", "account", task.AccountID, "order_id", task.OrderID, "err", err)
		return true
	}
	if taken {
		s.center.logger.Debug("同一买家今日已求过评价，顺延到次日", "account", task.AccountID, "order_id", task.OrderID, "rule_id", rule.ID)
	}
	return taken
}

// pruneBuyerDailyClaims 清理超过保留期的买家每日占位记录；失败只记录日志。
func (s *Scheduler) pruneBuyerDailyClaims(ctx context.Context) {
	// before 是保留下限日期。
	before := beijingNow().Add(-buyerDailyClaimRetention).Format(buyerDailyClaimDayLayout)
	// err 是清理错误。
	if _, err := s.center.store.Automation.PruneBuyerDailyClaims(ctx, before); err != nil {
		s.center.logger.Warn("清理过期买家每日发送记录失败", "err", err)
	}
}
