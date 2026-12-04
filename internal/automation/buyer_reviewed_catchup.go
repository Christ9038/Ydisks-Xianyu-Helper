package automation

import (
	"context"
	"strings"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

// defaultBuyerReviewedCatchupSettleWindow 是完成事实写入后等待实时评价卡片的观察窗口。
// 窗口内不抢跑，避免与正常 WebSocket BUYER_RATE_SELLER 路径重复争抢。
const defaultBuyerReviewedCatchupSettleWindow = 2 * time.Minute

// defaultBuyerReviewedCatchupCooldown 是同一订单两次评价赠品兜底尝试的最小间隔。
const defaultBuyerReviewedCatchupCooldown = 10 * time.Minute

// defaultBuyerReviewedCatchupMaxTasks 是单轮评价赠品兜底最多实际触发的任务数。
const defaultBuyerReviewedCatchupMaxTasks = 20

// defaultBuyerReviewedCatchupMaxPlatformChecks 是单轮兜底最多发起的平台买家已评核对次数。
// 只处理缺失本地证据的订单，且每单最多一次订单详情请求；遇风控立即终止本轮平台核对。
const defaultBuyerReviewedCatchupMaxPlatformChecks = 3

// buyerReviewedCatchupPageSize 是评价赠品兜底每次从数据库读取的候选页大小。
const buyerReviewedCatchupPageSize = 50

// buyerReviewedCatchupTaskTimeout 是单次评价赠品兜底任务的执行预算。
const buyerReviewedCatchupTaskTimeout = 90 * time.Second

// scanBuyerReviewedCatchups 扫描尚未触发评价赠品的已完成/系统发货订单并补触发。
// 优先使用本地 ws_messages / chat_messages 证据（零 MTOP）；无本地证据时才按有界预算请求平台订单详情核对买家已评。
func (s *Scheduler) scanBuyerReviewedCatchups(ctx context.Context) {
	if s == nil || s.center == nil || s.center.store == nil || s.center.store.Automation == nil {
		return
	}
	if ctx == nil {
		return
	}
	// afterOrderID 是本轮键集游标。
	afterOrderID := ""
	// remaining 限制单轮实际触发数。
	remaining := defaultBuyerReviewedCatchupMaxTasks
	// platformRemaining 限制单轮平台核对次数，防止兜底扫描扇出 MTOP。
	platformRemaining := defaultBuyerReviewedCatchupMaxPlatformChecks
	// now 是本轮统一时钟，用于结算窗口与冷却判断。
	now := time.Now().UTC()
	for remaining > 0 {
		// orders、listErr 保存本页候选订单及查询错误。
		orders, listErr := s.center.store.Automation.DueBuyerReviewedCatchupOrdersAfter(ctx, afterOrderID, buyerReviewedCatchupPageSize)
		if listErr != nil {
			s.center.logger.Warn("扫描评价赠品兜底候选失败", "err", listErr)
			return
		}
		if len(orders) == 0 {
			return
		}
		// order 是当前遍历的评价赠品兜底候选订单。
		for _, order := range orders {
			if remaining <= 0 {
				return
			}
			if ctx.Err() != nil {
				return
			}
			if !s.buyerReviewedCatchupDue(order, now) {
				continue
			}
			// allowed、allowErr 保存账号是否仍允许自动化。
			allowed, allowErr := s.center.accountAutomationAllowed(ctx, order.CookieID)
			if allowErr != nil {
				s.center.logger.Warn("检查评价赠品兜底账号状态失败", "account", order.CookieID, "err", allowErr)
				continue
			}
			if !allowed {
				continue
			}
			if !s.center.accountSenderReady(order.CookieID) {
				continue
			}
			// hasEvidence、evidenceErr 保存本地买家评价证据核对结果。
			hasEvidence, evidenceErr := s.hasLocalBuyerReviewEvidence(ctx, order)
			if evidenceErr != nil {
				s.center.logger.Warn("核对评价赠品本地证据失败", "account", order.CookieID, "order_id", order.OrderID, "err", evidenceErr)
				continue
			}
			// evidenceSource 记录本次兜底采用的证据来源，写入任务 Raw 便于审计。
			evidenceSource := "buyer_reviewed_local_evidence"
			// taskText 是补触发任务的展示说明，不包含凭证。
			taskText := "本地诊断帧证实买家已评价，补触发评价赠品"
			if !hasEvidence {
				// platformOK、abortPlatform 保存平台核对是否确认已评，以及是否因风控终止本轮平台路径。
				platformOK, abortPlatform := s.confirmBuyerReviewedViaPlatform(ctx, order, &platformRemaining)
				if abortPlatform {
					return
				}
				if !platformOK {
					s.markBuyerReviewedCatchupCooldown(order.OrderID, now)
					continue
				}
				evidenceSource = "buyer_reviewed_platform_detail"
				taskText = "平台订单详情证实买家已评价，补触发评价赠品"
			}
			// taskCtx、cancel 为单次兜底执行提供独立预算。
			taskCtx, cancel := context.WithTimeout(ctx, buyerReviewedCatchupTaskTimeout)
			// task 是由本地订单事实构造的评价赠品补触发任务。
			task := Task{
				Source:      "scheduler",
				AccountID:   order.CookieID,
				OrderRole:   OrderRoleSeller,
				TriggerType: TriggerBuyerReviewed,
				ChatID:      order.ChatID,
				OrderID:     order.OrderID,
				ItemID:      order.ItemID,
				BuyerID:     order.BuyerID,
				SpecName:    order.SpecName,
				SpecValue:   order.SpecValue,
				Quantity:    order.Quantity,
				Amount:      order.Amount,
				OrderStatus: order.OrderStatus,
				IsBargain:   order.IsBargain != 0,
				Text:        taskText,
				Raw: map[string]any{
					"source":   "scheduler",
					"order_id": order.OrderID,
					"catchup":  evidenceSource,
				},
			}
			// handleErr 保存评价赠品兜底执行错误；失败只告警并冷却，不额外扇出平台请求。
			handleErr := s.center.HandleTask(taskCtx, task)
			cancel()
			s.markBuyerReviewedCatchupCooldown(order.OrderID, now)
			remaining--
			if handleErr != nil {
				s.center.logger.Warn("评价赠品兜底执行失败", "account", order.CookieID, "order_id", order.OrderID, "err", handleErr)
				continue
			}
			s.center.logger.Info("评价赠品兜底已触发", "account", order.CookieID, "order_id", order.OrderID, "evidence", evidenceSource)
		}
		if len(orders) < buyerReviewedCatchupPageSize {
			return
		}
		afterOrderID = orders[len(orders)-1].OrderID
	}
}

// confirmBuyerReviewedViaPlatform 在本地无证据时按有界预算请求平台订单详情核对买家已评。
// 返回 (已确认已评, 是否因风控终止本轮平台核对)。platformRemaining 由调用方持有并递减。
func (s *Scheduler) confirmBuyerReviewedViaPlatform(ctx context.Context, order db.Order, platformRemaining *int) (bool, bool) {
	if s == nil || s.center == nil || platformRemaining == nil || *platformRemaining <= 0 {
		return false, false
	}
	// checker 是构造期注入的平台核对器；未装配时保持仅本地证据行为。
	checker := s.center.dependencies.buyerReviewChecker
	if checker == nil {
		return false, false
	}
	*platformRemaining--
	// checkCtx、cancel 为单次平台核对提供独立超时，并标记后台节流。
	checkCtx, cancel := context.WithTimeout(mtop.WithBackgroundPacing(ctx), buyerReviewedCatchupTaskTimeout)
	// status、checkErr 保存平台买家已评核对结果。
	status, checkErr := checker.CheckBuyerReviewStatus(checkCtx, order.CookieID, order.OrderID)
	cancel()
	if checkErr != nil {
		s.center.logger.Warn("评价赠品平台核对失败", "account", order.CookieID, "order_id", order.OrderID, "err", checkErr)
		if mtop.IsRiskVerificationErr(checkErr) {
			s.center.logger.Warn("评价赠品平台核对命中风控，终止本轮平台核对", "account", order.CookieID, "order_id", order.OrderID)
			return false, true
		}
		return false, false
	}
	if !status.Known || !status.Rated {
		return false, false
	}
	return true, false
}

// hasLocalBuyerReviewEvidence 核对订单是否在本地诊断帧或聊天痕迹中留下买家评卖家证据。
func (s *Scheduler) hasLocalBuyerReviewEvidence(ctx context.Context, order db.Order) (bool, error) {
	if s == nil || s.center == nil || s.center.store == nil {
		return false, nil
	}
	if s.center.store.WSMessages != nil {
		// wsHit、wsErr 保存诊断帧中的 BUYER_RATE_SELLER 证据。
		wsHit, wsErr := s.center.store.WSMessages.HasBuyerReviewWSEvidence(ctx, order.CookieID, order.OrderID)
		if wsErr != nil {
			return false, wsErr
		}
		if wsHit {
			return true, nil
		}
	}
	if s.center.store.Chats != nil && strings.TrimSpace(order.ChatID) != "" {
		return s.center.store.Chats.HasBuyerReviewChatEvidence(ctx, order.CookieID, order.ChatID)
	}
	return false, nil
}

// buyerReviewedCatchupDue 判断候选订单是否已过结算窗口且不在冷却中。
func (s *Scheduler) buyerReviewedCatchupDue(order db.Order, now time.Time) bool {
	if s == nil {
		return false
	}
	// completedAt 优先使用完成时间；仅系统发货时回退到更新时间，避免无完成事实的订单立即抢跑。
	completedAt := parseFlexibleTime(order.CompletedAt)
	if completedAt.IsZero() {
		completedAt = parseFlexibleTime(order.UpdatedAt)
	}
	if !completedAt.IsZero() && now.Sub(completedAt) < defaultBuyerReviewedCatchupSettleWindow {
		return false
	}
	s.pendingShipMu.Lock()
	defer s.pendingShipMu.Unlock()
	if s.buyerReviewedCatchupCooldown == nil {
		s.buyerReviewedCatchupCooldown = make(map[string]time.Time)
	}
	// lastAttempt 是该订单最近一次兜底尝试时间。
	lastAttempt, cooling := s.buyerReviewedCatchupCooldown[order.OrderID]
	if cooling && now.Sub(lastAttempt) < defaultBuyerReviewedCatchupCooldown {
		return false
	}
	return true
}

// markBuyerReviewedCatchupCooldown 记录订单本轮已尝试评价赠品兜底，避免分钟级扫描反复重试。
func (s *Scheduler) markBuyerReviewedCatchupCooldown(orderID string, now time.Time) {
	if s == nil || strings.TrimSpace(orderID) == "" {
		return
	}
	s.pendingShipMu.Lock()
	defer s.pendingShipMu.Unlock()
	if s.buyerReviewedCatchupCooldown == nil {
		s.buyerReviewedCatchupCooldown = make(map[string]time.Time)
	}
	s.buyerReviewedCatchupCooldown[orderID] = now
}

// parseFlexibleTime 解析订单时间文本；无法解析时返回零值，由调用方决定是否跳过窗口限制。
func parseFlexibleTime(raw string) time.Time {
	// trimmed 是去除空白后的时间文本。
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}
	}
	// layout 覆盖 SQLite/MySQL/Postgres 常见落库格式。
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		// parsed、err 保存当前布局下的解析结果。
		parsed, err := time.Parse(layout, trimmed)
		if err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}
