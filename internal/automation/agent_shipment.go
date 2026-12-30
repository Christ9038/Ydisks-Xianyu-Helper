package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/mtop"
)

const (
	// ShipmentSourceAgent 表示确认发货请求来自自建 Agent 协议的 confirm_shipment 标记。
	ShipmentSourceAgent = "agent"
	// ShipmentSourceAPI 表示确认发货请求来自受限 API 或命令行。
	ShipmentSourceAPI = "api"
	// agentShipmentActionLabel 是人工处理通知中展示的处理环节名称。
	agentShipmentActionLabel = "交付后确认发货"
)

var (
	// ErrShipmentOrderNotFound 表示订单不存在、已删除或不属于请求账号。
	ErrShipmentOrderNotFound = errors.New("订单不存在或不属于该账号")
	// ErrShipmentAlreadyShipped 表示订单已经发货或已完成，不需要再次确认。
	ErrShipmentAlreadyShipped = errors.New("订单已发货或已完成，无需再次确认")
	// ErrShipmentNotPending 表示订单当前不是已付款待发货，例如未付款、退款中或已取消。
	ErrShipmentNotPending = errors.New("订单当前不是已付款待发货状态")
	// ErrShipmentAmountInvalid 表示订单成交金额缺失或不是正数。
	ErrShipmentAmountInvalid = errors.New("订单成交金额缺失或不是正数，不能自动确认发货")
	// ErrShipmentBargainNotReady 表示砍价订单还没有到达“成功小刀，待发货”阶段。
	ErrShipmentBargainNotReady = errors.New("砍价订单尚未到达待发货阶段，不能确认发货")
	// ErrShipmentConsignDisabled 表示账号没有开启“自动确认发货”。
	ErrShipmentConsignDisabled = errors.New("账号未开启自动确认发货")
	// ErrShipmentAccountDisabled 表示账号已停用。
	ErrShipmentAccountDisabled = errors.New("账号已停用，不能确认发货")
	// ErrShipmentNeedsReview 表示上次确认发货的平台结果还没有人工核对，不能再次请求。
	ErrShipmentNeedsReview = errors.New("上次确认发货的结果无法确定，请先在自动化异常中核对")
	// errPaidDeliveryRunning 表示付款自动发货仍在执行（可能在等待配置的延迟），确认发货应改期且不消耗重试次数。
	errPaidDeliveryRunning = errors.New("该订单的付款自动发货仍在执行，稍后再确认发货")
	// ErrShipmentAmbiguous 表示同一买家在同一商品下有多笔待发货订单，或 Agent 指定的订单号不在其中，无法确定目标订单。
	ErrShipmentAmbiguous = errors.New("无法确定要确认发货的订单")
)

// ShipmentConfirmRequest 描述一次“内容已由外部交付，请确认发货”的请求。
type ShipmentConfirmRequest struct {
	// AccountID 是订单所属账号标识。
	AccountID string
	// OrderID 是要确认发货的平台订单号。
	OrderID string
	// Source 是请求来源，取 ShipmentSource* 常量，仅用于审计。
	Source string
}

// AgentShipmentRequest 描述自建 Agent 在一轮回复送达后提出的确认发货请求。
type AgentShipmentRequest struct {
	// AccountID 是处理会话的账号标识。
	AccountID string
	// ChatID、BuyerID、ItemID 是本轮会话的会话、买家与商品标识，共同限定可确认的订单范围。
	ChatID, BuyerID, ItemID string
	// OrderID 是 Agent 可选指定的订单号；为空时只有恰好一笔候选订单才会确认。
	OrderID string
}

// RequestShipmentConfirm 校验订单后登记一次确认发货，由延期任务扫描在约一秒内执行；登记本身不请求平台。
// 同一订单已有未完成的请求时直接返回成功，不会重复确认。返回的 ErrShipment* 错误说明拒绝原因。
func (c *Center) RequestShipmentConfirm(ctx context.Context, request ShipmentConfirmRequest) error {
	if c == nil || c.store == nil || c.store.Automation == nil || c.store.Orders == nil || c.store.Cookies == nil {
		return errors.New("自动化中心未初始化")
	}
	// task 是只含身份字段的任务：订单状态等事实在执行时重新读取，不写入快照。
	task := newShipmentConfirmTask(request.AccountID, request.OrderID, request.Source)
	// enabled、enabledErr 保存账号启用状态及读取错误；停用账号的任务不会执行，必须在登记时拒绝。
	enabled, enabledErr := c.store.Cookies.Status(ctx, task.AccountID)
	if enabledErr != nil {
		return fmt.Errorf("读取账号启用状态: %w", enabledErr)
	}
	if !enabled {
		c.audit.skipped(ctx, task, ErrShipmentAccountDisabled.Error())
		return ErrShipmentAccountDisabled
	}
	// checked、checkErr 是合并订单事实后的任务及拒绝原因。
	checked, checkErr := c.checkShipmentConfirm(ctx, task)
	if checkErr != nil {
		if isShipmentRejection(checkErr) {
			c.audit.skipped(ctx, checked, checkErr.Error())
		}
		return checkErr
	}
	// raw、marshalErr 是最小任务快照及序列化错误。
	raw, marshalErr := json.Marshal(task)
	if marshalErr != nil {
		return fmt.Errorf("序列化确认发货任务: %w", marshalErr)
	}
	// queued、deferErr 表示本次是否新写入任务及写入错误。
	queued, deferErr := c.store.Automation.DeferTaskOnce(ctx, db.DeferredAutomationTask{
		TaskKey: shipmentTaskKey(task), CookieID: task.AccountID,
		TriggerType: task.TriggerType, TaskJSON: string(raw), DueAt: time.Now().UTC().Unix(),
	}, task.OrderID)
	if errors.Is(deferErr, db.ErrForbidden) {
		return ErrShipmentOrderNotFound
	}
	if errors.Is(deferErr, db.ErrShipmentUnverified) {
		c.audit.skipped(ctx, checked, ErrShipmentNeedsReview.Error())
		return ErrShipmentNeedsReview
	}
	if deferErr != nil {
		return fmt.Errorf("登记确认发货任务: %w", deferErr)
	}
	if !queued {
		c.logger.InfoContext(ctx, "确认发货请求已在处理中，忽略重复请求", "account", task.AccountID, "order_id", task.OrderID, "source", request.Source)
		return nil
	}
	c.logger.InfoContext(ctx, "已登记交付后确认发货", "account", task.AccountID, "order_id", task.OrderID, "source", request.Source)
	c.audit.queued(ctx, checked, 0, 0, "内容已由外部交付，等待确认发货")
	return nil
}

// RequestAgentShipmentConfirm 把 Agent 的确认标记对应到唯一一笔待发货订单后登记确认发货。
// 没有候选订单时只记录；多笔候选、订单号不符，或金额与砍价阶段不满足时发送人工处理通知，绝不猜测订单。
func (c *Center) RequestAgentShipmentConfirm(ctx context.Context, request AgentShipmentRequest) error {
	if c == nil || c.store == nil || c.store.Orders == nil {
		return errors.New("自动化中心未初始化")
	}
	// scope 是尚未确定订单时用于审计和通知的任务上下文。
	scope := newShipmentConfirmTask(request.AccountID, "", ShipmentSourceAgent)
	scope.ChatID, scope.BuyerID, scope.ItemID = request.ChatID, request.BuyerID, request.ItemID
	// candidates、findErr 是该买家在该商品下的待发货订单号及查询错误。
	candidates, findErr := c.store.Orders.AwaitingShipmentForBuyer(ctx, request.AccountID, request.ChatID, request.BuyerID, request.ItemID)
	if findErr != nil {
		return fmt.Errorf("查询买家待发货订单: %w", findErr)
	}
	if len(candidates) == 0 {
		c.audit.skipped(ctx, scope, "Agent 请求确认发货，但该买家在该商品下没有待发货订单")
		return ErrShipmentNotPending
	}
	// orderID 是最终确认的订单号；为空表示无法确定。
	orderID, reason := selectAgentShipmentOrder(candidates, request.OrderID)
	if orderID == "" {
		c.reportShipmentManual(ctx, scope, reason, "agent-shipment-select:"+request.AccountID+":"+candidates[0])
		return ErrShipmentAmbiguous
	}
	// requestErr 是登记结果；会让订单停在待发货且用户无从得知的拒绝原因需要通知人工。
	requestErr := c.RequestShipmentConfirm(ctx, ShipmentConfirmRequest{AccountID: request.AccountID, OrderID: orderID, Source: ShipmentSourceAgent})
	if errors.Is(requestErr, ErrShipmentAmountInvalid) || errors.Is(requestErr, ErrShipmentBargainNotReady) {
		scope.OrderID = orderID
		c.notifyShipmentManual(ctx, scope, requestErr.Error(), shipmentManualKey(scope))
	}
	return requestErr
}

// selectAgentShipmentOrder 从候选订单中选出唯一目标；无法确定时返回空订单号和给用户的原因。
// 原因不包含 Agent 传入的原始订单号，避免把外部输入写进通知。
func selectAgentShipmentOrder(candidates []string, requested string) (orderID, reason string) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		if len(candidates) == 1 {
			return candidates[0], ""
		}
		return "", fmt.Sprintf("Agent 请求确认发货，但该买家在该商品下有 %d 笔待发货订单且未指定订单号，请人工核对后发货", len(candidates))
	}
	// candidate 是当前核对的待发货订单号。
	for _, candidate := range candidates {
		if candidate == requested {
			return candidate, ""
		}
	}
	return "", "Agent 指定的订单号不是该买家在该商品下的待发货订单，请人工核对后发货"
}

// newShipmentConfirmTask 构造只含身份字段的确认发货任务，不携带凭证、订单状态和交付内容。
func newShipmentConfirmTask(accountID, orderID, source string) Task {
	return Task{Source: source, AccountID: strings.TrimSpace(accountID), OrderRole: OrderRoleSeller, TriggerType: TriggerAgentDelivered, OrderID: strings.TrimSpace(orderID)}
}

// shipmentRecheckInterval 是确认发货因账号停用、付款发货仍在执行或请求未发出而改期后的检查间隔；检查只读本地数据库。
const shipmentRecheckInterval = 2 * time.Minute

// shipmentTaskKey 返回确认发货任务在延期队列中的唯一键，同一账号的同一订单只有一条。
func shipmentTaskKey(task Task) string {
	return task.AccountID + ":" + buildTriggerKey(task)
}

// isShipmentRejection 判断错误是否为订单或账号条件不满足；false 表示读取失败等可重试的内部错误。
func isShipmentRejection(err error) bool {
	// rejection 是当前核对的拒绝原因。
	for _, rejection := range []error{ErrShipmentOrderNotFound, ErrShipmentAlreadyShipped, ErrShipmentNotPending, ErrShipmentAmountInvalid, ErrShipmentBargainNotReady, ErrShipmentConsignDisabled, ErrShipmentNeedsReview} {
		if errors.Is(err, rejection) {
			return true
		}
	}
	return false
}

// checkShipmentConfirm 核对订单归属、待发货状态、金额、砍价阶段和账号开关，登记与执行时各调用一次。
// 只读本地数据，不请求平台，也绝不调用免拼接口；返回合并了最新订单事实的任务。
func (c *Center) checkShipmentConfirm(ctx context.Context, task Task) (Task, error) {
	if task.AccountID == "" || task.OrderID == "" {
		return task, ErrShipmentOrderNotFound
	}
	// order、orderErr 是最新订单事实及读取错误。
	order, orderErr := c.store.Orders.Get(ctx, task.OrderID)
	if errors.Is(orderErr, db.ErrNotFound) {
		return task, ErrShipmentOrderNotFound
	}
	if orderErr != nil {
		return task, fmt.Errorf("读取确认发货订单: %w", orderErr)
	}
	if order.CookieID != task.AccountID {
		return task, ErrShipmentOrderNotFound
	}
	task = mergeOrderIntoTask(task, order)
	// status 是归一后的订单状态，用于把“已发货”与其他不可发货状态区分开。
	status := db.NormalizeOrderStatus(strings.TrimSpace(order.OrderStatus))
	if status == "shipped" || status == "completed" || (order.SystemShipped && status != "refunding" && status != "cancelled") {
		return task, ErrShipmentAlreadyShipped
	}
	if !db.OrderAwaitingShipment(order) {
		return task, ErrShipmentNotPending
	}
	if paidAmountBlockedReason(order.Amount) != "" {
		return task, ErrShipmentAmountInvalid
	}
	if order.IsBargain != 0 {
		// stage、stageErr 是砍价阶段事实；只有平台已推进到可发货阶段才允许确认。
		stage, stageErr := c.store.Automation.BargainStage(ctx, task.OrderID, task.AccountID)
		if stageErr != nil {
			return task, fmt.Errorf("读取砍价阶段: %w", stageErr)
		}
		if stage != "ready" && stage != "succeeded" {
			return task, ErrShipmentBargainNotReady
		}
	}
	// consign、consignErr 是账号“自动确认发货”开关及读取错误。
	consign, consignErr := c.store.Cookies.GetAutoConsign(ctx, task.AccountID)
	if consignErr != nil {
		return task, fmt.Errorf("读取自动确认发货设置: %w", consignErr)
	}
	if !consign {
		return task, ErrShipmentConsignDisabled
	}
	return task, nil
}

// handleAgentDelivered 执行一次已登记的确认发货；deferredAgain 为 true 表示任务状态已在此保存（账号暂停或停用、付款发货仍在执行时改期，或结果待核对转人工），
// 调用方不得再改写任务。
// 返回错误表示可由延期队列退避重试；返回 (false, nil) 表示任务结束，包括已转人工处理的情况。
func (c *Center) handleAgentDelivered(ctx context.Context, task Task) (deferredAgain bool, resultErr error) {
	// identity 丢弃快照中除身份以外的字段，保证以下判断全部基于最新订单事实。
	identity := newShipmentConfirmTask(task.AccountID, task.OrderID, task.Source)
	identity.Raw = task.Raw
	defer func() {
		if resultErr != nil {
			// 错误文本会显示在异常列表中，必须能看出是哪笔订单。
			resultErr = fmt.Errorf("订单 %s：%w", identity.OrderID, resultErr)
		}
	}()
	// unverified、unverifiedErr 表示上次执行是否在请求平台途中中断及读取错误；必须先于暂停改期判断，改期会覆盖标记。
	unverified, unverifiedErr := c.store.Automation.ShipmentUnverified(ctx, shipmentTaskKey(identity))
	if unverifiedErr != nil {
		return false, fmt.Errorf("读取确认发货核对标记: %w", unverifiedErr)
	}
	if unverified {
		// checked、checkErr 是最新订单事实；本地已记录发货说明上次请求成功，直接结束任务。
		checked, checkErr := c.checkShipmentConfirm(ctx, identity)
		if errors.Is(checkErr, ErrShipmentAlreadyShipped) {
			c.audit.skipped(ctx, checked, checkErr.Error())
			return false, nil
		}
		c.parkUnverifiedShipment(ctx, checked, "上次确认发货在等待平台结果时中断，无法确定是否成功，请核对闲鱼订单状态")
		return true, nil
	}
	// paused、until、pausedErr 是账号暂停状态、恢复时间和读取错误。
	paused, until, pausedErr := c.store.Cookies.IsPaused(ctx, identity.AccountID)
	if pausedErr != nil {
		return false, pausedErr
	}
	if paused {
		// deferErr 保存改期写入错误。
		if deferErr := c.deferTask(ctx, identity, until); deferErr != nil {
			return false, deferErr
		}
		c.audit.queued(ctx, identity, 0, 0, "账号已暂停，恢复后继续确认发货")
		return true, nil
	}
	// checked、checkErr 是合并最新订单事实后的任务及拒绝原因。
	checked, checkErr := c.checkShipmentConfirm(ctx, identity)
	if checkErr != nil {
		if !isShipmentRejection(checkErr) {
			return false, checkErr
		}
		c.audit.skipped(ctx, checked, checkErr.Error())
		if errors.Is(checkErr, ErrShipmentAmountInvalid) || errors.Is(checkErr, ErrShipmentBargainNotReady) || errors.Is(checkErr, ErrShipmentConsignDisabled) {
			c.notifyShipmentManual(ctx, checked, checkErr.Error(), shipmentManualKey(checked))
		}
		return false, nil
	}
	// enabled、enabledErr 是账号启用状态及读取错误；订单已不需要确认的情况已在上面结束，这里只剩仍需确认的任务。
	enabled, enabledErr := c.store.Cookies.Status(ctx, identity.AccountID)
	if enabledErr != nil {
		return false, enabledErr
	}
	if !enabled {
		return c.postponeShipment(ctx, checked, "账号已停用，启用后继续确认发货")
	}
	// reviewReason、deliveryErr 是付款自动发货需要人工核对的原因，以及应当稍后重试的原因。
	reviewReason, deliveryErr := c.paidDeliverySettled(ctx, checked)
	if errors.Is(deliveryErr, errPaidDeliveryRunning) {
		return c.postponeShipment(ctx, checked, errPaidDeliveryRunning.Error())
	}
	if deliveryErr != nil {
		return false, deliveryErr
	}
	if reviewReason != "" {
		c.reportShipmentManual(ctx, checked, reviewReason, shipmentManualKey(checked))
		return false, nil
	}
	return c.executeAgentShipment(ctx, checked)
}

// executeAgentShipment 调用普通确认发货接口并收口结果。凭证为空：Agent 正文可能含密钥，不进入任务快照，
// 因此“发货内容”模式不携带凭证，“固定文字”与“不携带”模式不受影响。
// 请求前先持久化“结果待核对”标记；parked 为 true 表示结果不确定，任务已转人工，调用方不得再改写。
func (c *Center) executeAgentShipment(ctx context.Context, task Task) (parked bool, resultErr error) {
	// beginErr 是标记写入错误；没有标记就不能请求平台。
	if beginErr := c.store.Automation.BeginShipmentRequest(ctx, shipmentTaskKey(task), task.OrderID); beginErr != nil {
		return false, fmt.Errorf("标记确认发货请求: %w", beginErr)
	}
	// result、confirmErr 是确认发货结果及错误；result.skippedReason 表示执行前开关刚被关闭。
	result, confirmErr := c.actions.confirmShipmentResultWithProof(ctx, task, shipmentDeliveryProof{})
	if confirmErr == nil {
		if result.skippedReason != "" {
			c.audit.skipped(ctx, task, result.skippedReason)
			c.notifyShipmentManual(ctx, task, result.skippedReason, shipmentManualKey(task))
			return false, nil
		}
		c.logger.InfoContext(ctx, "交付后确认发货成功", "account", task.AccountID, "order_id", task.OrderID)
		c.audit.record(ctx, task, auditEvent{eventType: auditEventActionSucceeded, status: db.AuditStatusSuccess, actionType: ActionConfirmShipment, summary: agentShipmentActionLabel})
		return false, nil
	}
	// uncertain 识别平台可能已执行的结果；风控、登录失效与 Token 耗尽由平台在执行前拦截，不属于此类。
	var uncertain *uncertainActionError
	// unsent 表示请求在节流排队时被取消，确定没有到达平台。
	unsent := errors.Is(confirmErr, mtop.ErrRequestNotSent)
	// undecided 表示平台可能已经执行确认发货。
	undecided := errors.As(confirmErr, &uncertain) && !unsent && !isPlatformBlockErr(confirmErr)
	if unsent || (ctx.Err() != nil && !undecided) {
		// 服务停止时调度器无法再保存结果，待核对标记会残留并误转人工；没有执行的请求在此改期，重启后自动继续。
		postponed, postponeErr := c.postponeShipment(ctx, task, "确认发货请求没有执行，稍后自动重试")
		return postponed, errors.Join(confirmErr, postponeErr)
	}
	if undecided {
		c.parkUnverifiedShipment(ctx, task, "确认发货结果无法确定，已停止自动重试，请核对闲鱼订单状态："+confirmErr.Error())
		return true, nil
	}
	c.audit.record(ctx, task, auditEvent{eventType: auditEventActionFailed, status: db.AuditStatusFailed, actionType: ActionConfirmShipment, summary: agentShipmentActionLabel, reason: confirmErr.Error()})
	return false, confirmErr
}

// postponeShipment 把任务改期到 shipmentRecheckInterval 之后且不消耗重试次数；使用独立短时上下文，保证服务停止时也能写入。
// 返回 true 表示任务状态已保存，调度器不得再改写。
func (c *Center) postponeShipment(ctx context.Context, task Task, reason string) (bool, error) {
	// writeCtx、cancel 是脱离请求取消的写入上下文。
	writeCtx, cancel := newAutomationRunCompensationContext(ctx)
	defer cancel()
	// postponeErr 是改期写入错误。
	if postponeErr := c.store.Automation.PostponeShipment(writeCtx, shipmentTaskKey(task), time.Now().UTC().Add(shipmentRecheckInterval).Unix(), reason); postponeErr != nil {
		return false, fmt.Errorf("改期确认发货任务: %w", postponeErr)
	}
	c.logger.DebugContext(writeCtx, "确认发货已改期", "account", task.AccountID, "order_id", task.OrderID, "reason", reason)
	return true, nil
}

// parkUnverifiedShipment 把结果待核对的任务转入异常列表并通知人工。服务停止时 ctx 可能已取消，因此使用独立的短时上下文；
// 写入失败时任务仍带待核对标记，租约到期后会再次进入本流程，不会重复请求平台。
func (c *Center) parkUnverifiedShipment(ctx context.Context, task Task, reason string) {
	// parkCtx、cancel 是脱离请求取消的写入上下文。
	parkCtx, cancel := newAutomationRunCompensationContext(ctx)
	defer cancel()
	// parkErr 是任务转人工的写入错误。
	if parkErr := c.store.Automation.ParkUnverifiedShipment(parkCtx, shipmentTaskKey(task), "订单 "+task.OrderID+"："+reason); parkErr != nil {
		c.logger.ErrorContext(parkCtx, "保存确认发货待核对状态失败", "account", task.AccountID, "order_id", task.OrderID, "err", parkErr)
	}
	c.reportShipmentManual(parkCtx, task, reason, shipmentManualKey(task))
}

// paidDeliverySettled 核对该订单的付款自动发货是否已经结束，防止卡密或模板还没发出就确认发货。
// 返回错误表示付款发货仍在执行、失败待恢复或尚未开始，应稍后重试；reviewReason 非空表示需要人工核对；
// 两者皆空表示可以确认：付款发货已成功、被用户终止、运行已随规则删除，或账号未开自动发货、没有适用规则。
func (c *Center) paidDeliverySettled(ctx context.Context, task Task) (reviewReason string, err error) {
	// run、runErr 是该订单最近一次付款发货运行及读取错误。
	run, runErr := c.store.Automation.GetLatestOrderDeliveryRun(ctx, task.AccountID, task.OrderID)
	if runErr != nil && !errors.Is(runErr, db.ErrNotFound) {
		return "", fmt.Errorf("读取付款发货运行: %w", runErr)
	}
	if runErr == nil {
		switch run.Status {
		case "success":
			return "", nil
		case "canceled":
			if !strings.HasPrefix(run.ErrorMessage, db.ObsoleteRunReasonMarker) {
				// 用户已核对并终止的运行不会再自动开始，继续等待没有意义。
				return "", nil
			}
		case "running":
			return "", errPaidDeliveryRunning
		case "failed":
			// 失败的运行可能由恢复扫描自动补发，因此先退避；始终没有恢复时由队列在重试用尽后通知人工。
			return "", errors.New("该订单的付款自动发货尚未完成，稍后再确认发货")
		default:
			return "该订单的付款自动发货需要人工核对，未自动确认发货", nil
		}
	}
	if runErr != nil {
		// recorded、recordErr 是独立发货事实及读取错误：运行已随规则删除时，自动入口不会再为该订单发货。
		recorded, recordErr := c.store.Automation.PaidDeliveryRecorded(ctx, task.OrderID, task.AccountID)
		if recordErr != nil {
			return "", fmt.Errorf("读取付款发货事实: %w", recordErr)
		}
		if recorded {
			return "", nil
		}
	}
	// autoDelivery、autoErr 是账号自动发货总开关及读取错误。
	autoDelivery, autoErr := c.autoDeliveryEnabled(ctx, task.AccountID)
	if autoErr != nil {
		return "", autoErr
	}
	if !autoDelivery {
		return "", nil
	}
	// paidTask 以付款触发类型匹配规则，只读规则，不创建运行。
	paidTask := task
	paidTask.TriggerType, paidTask.Raw = TriggerOrderPaid, nil
	// rules、matchErr 是该订单适用的付款规则及查询错误。
	rules, matchErr := c.rules.match(ctx, paidTask)
	if matchErr != nil {
		return "", fmt.Errorf("匹配付款发货规则: %w", matchErr)
	}
	// rule 是当前核对的付款规则。
	for _, rule := range rules {
		paidTask.AllowAllItems = ruleAllowsAllItems(rule, TriggerOrderPaid)
		if c.planner.hasMatchingSendCard(paidTask, rule.Actions) {
			return "", errors.New("该订单的付款自动发货尚未开始，稍后再确认发货")
		}
	}
	return "", nil
}

// shipmentManualKey 返回同一账号、订单共享的人工处理通知幂等键，重复请求不会重复告警。
func shipmentManualKey(task Task) string {
	return "agent-shipment:" + task.AccountID + ":" + task.OrderID
}

// reportShipmentManual 把确认发货转为人工处理：写入审计并发送独立的人工处理通知。
func (c *Center) reportShipmentManual(ctx context.Context, task Task, reason, key string) {
	c.logger.WarnContext(ctx, "交付后确认发货转人工处理", "account", task.AccountID, "order_id", task.OrderID, "reason", reason)
	c.audit.record(ctx, task, auditEvent{eventType: auditEventActionFailed, status: db.AuditStatusNeedsReview, actionType: ActionConfirmShipment, summary: agentShipmentActionLabel, reason: reason})
	c.notifyShipmentManual(ctx, task, reason, key)
}

// notifyShipmentManual 只发送人工处理通知；key 是不含前缀的稳定幂等键。
func (c *Center) notifyShipmentManual(ctx context.Context, task Task, reason, key string) {
	// notifyCtx、cancel 保证请求取消后通知仍有独立的短时入队预算。
	notifyCtx, cancel := newAutomationRunCompensationContext(ctx)
	defer cancel()
	c.notifications.notifyManualIntervention(notifyCtx, task, agentShipmentActionLabel, reason, "manual-intervention:"+key)
}
