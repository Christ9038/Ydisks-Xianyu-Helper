package automation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/money"
	"xianyu-go/internal/orderspec"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// automationActionExecutor 负责把动作计划转换为确认发货、卡密发送或消息发送，并集中维护凭证快照、卡券库存和外部发送结果的边界。
type automationActionExecutor struct {
	// store 提供订单、卡券、账号 Cookie 和自动化事实的持久化能力。
	store *db.Store
	// senders 提供账号当前在线的消息发送器。
	senders SenderProvider
	// mtop 返回构造期固定的 MTOP 客户端，外部调用期间不允许替换。
	mtop func() mtop.Client
	// recoverer 返回构造期固定的凭证恢复器。
	recoverer func() CredentialRecoverer
	// logger 记录确认发货和本地状态持久化异常。
	logger *slog.Logger
	// cookieSource 读取构造期注入或仓储提供的账号 Cookie。
	cookieSource func(context.Context, string) (string, error)
	// wakeCredentialBlocked 在 Cookie 更新后唤醒凭证阻塞的自动化任务。
	wakeCredentialBlocked func(context.Context, string)
	// apiFetcher 为 API 卡发货提供外部请求能力；业务执行器不直接依赖 net/http。
	apiFetcher func() APICardFetcher
	// buyerNickname 在本地没有昵称时查询一次；为空表示不查询。
	buyerNickname BuyerNicknameSource
	// cardLocks 串行化同一卡密组的数据库存取和消费。
	cardLocks sync.Map
}

// shipmentConsignSession 保存一次交易类 MTOP 请求（确认发货、订单改价共用）开始前固定的凭证视图和响应 Cookie 会话；Cookie 明文只在本次 MTOP 调用及条件写回期间存在，禁止记录到日志或任务快照。
type shipmentConsignSession struct {
	// requestContext 是携带完整 Cookie Jar 或扁平 Cookie 的 MTOP 请求上下文。
	requestContext context.Context
	// cookieSession 汇集 MTOP 响应的 Set-Cookie，供请求完成后条件写回。
	cookieSession *mtop.CookieSession
	// cookieStr 是本次 MTOP 调用使用的扁平 Cookie，禁止向任务持久化或日志传播。
	cookieStr string
	// credentialFingerprint 用于拒绝覆盖请求期间被并发更新的账号凭证。
	credentialFingerprint string
}

// shipmentConsignResult 保存交易类 MTOP 调用（Consign、订单改价共用）的业务结果、响应 Cookie 和传输错误，供后续会话状态与订单事实分别收口。
type shipmentConsignResult struct {
	// succeeded 表示平台明确确认订单已发货。
	succeeded bool
	// returns 保存平台返回的业务错误文本。
	returns []string
	// updatedCookie 是无完整 Cookie Jar 时平台返回的扁平 Cookie 更新值。
	updatedCookie string
	// callErr 表示 MTOP 调用或响应解码失败，发生时不能假定远端未执行动作。
	callErr error
}

// shipmentDeliveryProof 保存订单已经确定的发货内容和确认发货凭证。
// 它最终会加密持久化到自动化运行，供失败后原样重发；不得进入任务快照、日志或通知。
type shipmentDeliveryProof struct {
	// tradeText 是已成功发送给买家的文本凭证，多个发货单位按换行合并。
	tradeText string
	// picList 是已成功发送给买家的图片地址，顺序与发送顺序一致。
	picList []string
	// messages 按原始顺序保存文本和图片消息，重发时必须使用此顺序且不得再次读取卡密库存。
	messages []db.AutomationDeliveryMessage
	// expectedUnits 是当前发货动作按计划要求完成的单位数；零表示旧记录无法逐单位恢复。
	expectedUnits int
	// preparedUnits 是已经生成并保存内容的确定单位数。
	preparedUnits int
	// unknownUnits 是等待人工确认的未知投递单位数。
	unknownUnits int
	// refillPending 表示存在已经消费但未能可靠恢复或保存结果的库存单位；为避免重复取卡，后续补发必须先人工核对。
	refillPending bool
	// skippedTemplateMessages 保存当前运行中合法跳过的模板消息位置；动作下标由运行协调器补全。
	skippedTemplateMessages []db.AutomationDeliverySkip
}

// actionExecutionResult 保存动作成功产生的数量和可供后续确认发货使用的短暂凭证。
type actionExecutionResult struct {
	// sent 是本动作已明确完成的外部结果数量。
	sent int
	// proof 是本动作成功投递的发货凭证。
	proof shipmentDeliveryProof
	// reviewProof 是结果不确定但可能已经投递的凭证，供人工核对使用。
	reviewProof shipmentDeliveryProof
	// skippedReason 非空表示动作被账号级开关等前置条件合法跳过、未执行外部副作用，审计必须记为 skipped 而非 action_succeeded。
	skippedReason string
}

// consignWithDeliveryClient 是自动化确认发货需要的可选 MTOP 能力；旧客户端仍可通过无凭证接口兼容运行。
type consignWithDeliveryClient interface {
	ConsignContextWithDelivery(context.Context, string, string, string, []string) (bool, []string, string, error)
}

// freeShippingClient 是砍价订单确认发货所需的可选 MTOP 能力；普通订单继续通过既有虚拟发货接口处理。
type freeShippingClient interface {
	FreeShippingContext(context.Context, string, string, string, string) (bool, []string, string, error)
}

// shipmentCookiePersistence 保存响应 Cookie 的条件写回结果；errors 中的失败需要与远端动作结果一并向调用方报告。
type shipmentCookiePersistence struct {
	// errors 收集读取、冲突检测或写回账号凭证时的本地持久化错误。
	errors []error
	// runtimeCookie 是已成功持久化、需要同步给在线发送器的最新扁平 Cookie。
	runtimeCookie string
	// changed 表示 runtimeCookie 已变化且可安全通知在线运行时。
	changed bool
}

// executeAction 执行一个动作，并把消息发送错误分类为可安全重试或结果未知。
func (e *automationActionExecutor) executeAction(ctx context.Context, task Task, action db.AutomationAction) (int, error) {
	// result 保存不带发货凭证的兼容动作结果；直接调用该入口的旧调用方不附加确认发货内容。
	result, err := e.executeActionWithProof(ctx, task, action, shipmentDeliveryProof{})
	return result.sent, err
}

// executeActionWithProof 执行动作并把已发送的发货凭证传递给后续确认发货动作；
// 运行协调器会把成功内容加密持久化为订单重发快照。
func (e *automationActionExecutor) executeActionWithProof(ctx context.Context, task Task, action db.AutomationAction, proof shipmentDeliveryProof) (actionExecutionResult, error) {
	switch action.ActionType {
	case ActionConfirmShipment:
		return e.confirmShipmentResultWithProof(ctx, task, proof)
	case ActionAdjustPrice:
		// sent、err 保存订单改价动作的结果数量和错误。
		sent, err := e.adjustOrderPrice(ctx, task, action)
		return actionExecutionResult{sent: sent}, err
	case ActionSendCard:
		return e.sendCardWithProof(ctx, task, action)
	case ActionSendTemplate:
		// result 保存模板消息已发送数量和按实际发送顺序拼接的确认发货凭证。
		return e.sendTemplate(ctx, task, action)
	case ActionSendText, ActionSendReviewCopy:
		// text 是渲染后的文字动作内容；好评文案动作使用运行开始前已确定的文案，不再次渲染。
		text := renderTemplate(action.MessageTemplate, task)
		if action.ActionType == ActionSendReviewCopy {
			text = rawReviewCopy(task)
			if strings.TrimSpace(text) == "" {
				return actionExecutionResult{}, fmt.Errorf("%w: 好评文案尚未确定", ErrMessageNotSent)
			}
		}
		if strings.TrimSpace(text) == "" {
			return actionExecutionResult{}, nil
		}
		// sendErr 保存文字消息发送错误。
		if sendErr := e.sendText(ctx, task, text); sendErr != nil {
			if errors.Is(sendErr, ErrMessageNotSent) {
				return actionExecutionResult{}, sendErr
			}
			// reviewProof 保存传输结果未知时的原始文本，人工补发只能复用它，不能重新渲染可能含卡密的模板。
			reviewProof := shipmentDeliveryProof{expectedUnits: 1, unknownUnits: 1, messages: []db.AutomationDeliveryMessage{{Kind: "text", Content: text}}}
			return actionExecutionResult{reviewProof: reviewProof}, uncertainAction(sendErr)
		}
		// proof 保存这条已成功投递的普通文本，人工补发也必须复用同一内容而不能重新渲染动态卡密。
		proof := shipmentDeliveryProof{expectedUnits: 1, preparedUnits: 1, messages: []db.AutomationDeliveryMessage{{Kind: "text", Content: text}}}
		return actionExecutionResult{sent: 1, proof: proof}, nil
	default:
		return actionExecutionResult{}, fmt.Errorf("未知自动化动作: %s", action.ActionType)
	}
}

// confirmShipment 根据账号设置和任务强制标记决定是否确认订单发货。
func (e *automationActionExecutor) confirmShipment(ctx context.Context, task Task) error {
	return e.confirmShipmentWithProof(ctx, task, shipmentDeliveryProof{})
}

// confirmShipmentWithProof 按账号确认发货凭证设置（卡密/模板全文、固定文字或不携带）从已投递凭证得出提交内容并确认订单发货；
// 会话恢复重试沿用同一份提交内容，proof 本身不被修改。
func (e *automationActionExecutor) confirmShipmentWithProof(ctx context.Context, task Task, proof shipmentDeliveryProof) error {
	// _, err 保存确认发货动作执行后的错误，兼容入口忽略跳过原因。
	_, err := e.confirmShipmentResultWithProof(ctx, task, proof)
	return err
}

// confirmShipmentResultWithProof 执行确认发货并在账号关闭自动确认发货且非强制确认时返回带跳过原因的结果，
// 供运行协调器区分真实确认成功与开关拦截跳过，避免审计误记为确认发货成功。
func (e *automationActionExecutor) confirmShipmentResultWithProof(ctx context.Context, task Task, proof shipmentDeliveryProof) (actionExecutionResult, error) {
	// executionErr 在平台副作用前拒绝已取消或失去数据库执行权的旧动作。
	if executionErr := checkRunExecution(ctx); executionErr != nil {
		return actionExecutionResult{}, fmt.Errorf("%w: %w", ErrMessageNotSent, executionErr)
	}

	if task.OrderID == "" {
		return actionExecutionResult{}, fmt.Errorf("确认发货缺少订单ID")
	}
	// enabled 表示账号是否打开自动确认发货（转已发货）设置；readErr 表示读取该账号设置时的数据库错误。
	enabled, readErr := e.store.Cookies.GetAutoConsign(ctx, task.AccountID)
	if readErr != nil {
		return actionExecutionResult{}, fmt.Errorf("读取自动确认发货设置: %w", readErr)
	}
	if !enabled && !task.ForceConfirmShipment {
		return actionExecutionResult{skippedReason: "账号未开启自动确认发货"}, nil
	}
	// proofSetting 是账号确认发货凭证设置；settingErr 表示读取失败，此时尚未调用平台，按未执行返回。
	proofSetting, settingErr := e.store.Cookies.GetConsignProofSetting(ctx, task.AccountID)
	if settingErr != nil {
		return actionExecutionResult{}, fmt.Errorf("读取确认发货凭证设置: %w", settingErr)
	}
	return actionExecutionResult{}, e.confirmShipmentAttempt(ctx, task, resolveConsignProof(proofSetting, proof), true)
}

// confirmShipmentAttempt 使用凭证快照调用 Consign，并以指纹条件写回 Cookie；远端成功但订单事实落库失败时创建可重试补偿记录。
func (e *automationActionExecutor) confirmShipmentAttempt(ctx context.Context, task Task, proof shipmentDeliveryProof, allowCredentialRecovery bool) error {
	// session 固定本次 MTOP 请求的最小凭证视图，外部调用期间不持有账号凭证锁。
	session, err := e.openShipmentConsignSession(ctx, task.AccountID)
	if err != nil {
		return err
	}
	// succeeded、returns、updatedCookie、callErr 分别保存 MTOP 的业务成功标记、业务返回、扁平 Cookie 更新和调用错误。
	// client 保存当前普通确认发货使用的平台客户端；砍价订单在最终阶段也必须使用该普通确认发货接口。
	client := e.mtop()
	// succeeded 表示平台是否明确确认订单已发货。
	var succeeded bool
	// returns 保存平台返回的确认发货业务信息。
	var returns []string
	// updatedCookie 保存平台响应下发的扁平 Cookie 更新。
	var updatedCookie string
	// callErr 保存确认发货请求或响应解析错误。
	var callErr error
	// deliveryClient、supported 保存可选的带发货凭证能力及其是否可用。
	if deliveryClient, supported := client.(consignWithDeliveryClient); supported {
		succeeded, returns, updatedCookie, callErr = deliveryClient.ConsignContextWithDelivery(session.requestContext, session.cookieStr, task.OrderID, proof.tradeText, proof.picList)
	} else {
		succeeded, returns, updatedCookie, callErr = client.ConsignContext(session.requestContext, session.cookieStr, task.OrderID)
	}
	// result 归并 MTOP 远端结果，Cookie 写回与订单状态写入随后独立处理。
	result := shipmentConsignResult{succeeded: succeeded, returns: returns, updatedCookie: updatedCookie, callErr: callErr}
	// cookiePersistence 收集响应 Cookie 的条件写回结果，并在锁外同步在线运行时。
	cookiePersistence := e.persistShipmentConsignCookies(ctx, task.AccountID, session, result)
	// persistenceErrs 收集所有本地写入失败；远端动作成功时会用于决定是否进入人工核对。
	persistenceErrs := cookiePersistence.errors
	// sessionErr 将请求层错误和远端业务失败统一为凭证状态判断输入。
	sessionErr := result.callErr
	if sessionErr == nil && !result.succeeded {
		sessionErr = errors.New(strings.Join(result.returns, "; "))
	}
	if mtop.IsSessionExpiredErr(sessionErr) {
		// credentialLabel 标识唯一允许调用账号恢复器的 Session 失效；Token 已由 MTOP 内部处理。
		credentialLabel := "Session"
		if len(persistenceErrs) > 0 {
			return errors.Join(fmt.Errorf("确认发货 %s 已失效: %w", credentialLabel, sessionErr), errors.Join(persistenceErrs...))
		}
		// recoverer 是当前生效的凭证恢复器快照，避免一次判断期间被替换两次。
		recoverer := e.recoverer()
		if allowCredentialRecovery && recoverer != nil && recoverer.RecoverExpiredCredential(ctx, task.AccountID) {
			e.logger.Info("确认发货凭证恢复成功，重新执行确认发货", "account", task.AccountID, "order_id", task.OrderID)
			return e.confirmShipmentAttempt(ctx, task, proof, false)
		}
		if !allowCredentialRecovery {
			return fmt.Errorf("%w: 确认发货在凭证恢复后仍返回 %s 失效: %v", errActionNotPerformed, credentialLabel, sessionErr)
		}
		return fmt.Errorf("%w: 确认发货 %s 已失效且凭证恢复失败: %v", errActionNotPerformed, credentialLabel, sessionErr)
	}
	if result.callErr != nil {
		if len(persistenceErrs) > 0 {
			result.callErr = errors.Join(result.callErr, errors.Join(persistenceErrs...))
		}
		return uncertainAction(result.callErr)
	}
	if !result.succeeded {
		if consignAlreadyDelivered(result.returns) {
			e.logger.Info("订单已处于发货状态，确认发货按幂等成功处理", "account", task.AccountID, "order_id", task.OrderID)
		} else {
			// failure 是远端拒绝确认发货的业务错误。
			failure := fmt.Errorf("确认发货失败: %s", strings.Join(result.returns, "; "))
			if len(persistenceErrs) > 0 {
				return errors.Join(failure, errors.Join(persistenceErrs...))
			}
			return failure
		}
	}
	if len(persistenceErrs) > 0 {
		// 平台已经明确确认发货，响应 Cookie 没有写回只影响后续请求的凭证新旧，不能把成功结果改判为不确定。
		e.logger.Warn("确认发货成功，但保存响应 Cookie 失败", "account", task.AccountID, "order_id", task.OrderID, "err", errors.Join(persistenceErrs...))
	}
	// persistenceErrs 只保留本地订单状态和补偿记录的写入失败，它们决定是否需要人工核对。
	persistenceErrs = e.persistConfirmedShipment(ctx, task)
	if len(persistenceErrs) > 0 {
		return uncertainAction(fmt.Errorf("闲鱼已确认发货，但本地状态保存失败: %w", errors.Join(persistenceErrs...)))
	}
	return nil
}

// adjustPriceTransientRetryLimit 是平台明确提示暂时无法改价时允许的最大请求次数，避免短暂订单状态同步延迟直接导致自动化失败。
const adjustPriceTransientRetryLimit = 5

// adjustPriceTransientRetryGap 是相邻两次暂时性改价失败之间的等待时间；测试可临时缩短它以验证重试分支。
var adjustPriceTransientRetryGap = 3 * time.Second

// adjustOrderPrice 把买家已拍下未付款订单的价格修改为动作配置的目标价格。
// 成功返回 1 作为外部结果数量，供运行统计与结果通知使用。
func (e *automationActionExecutor) adjustOrderPrice(ctx context.Context, task Task, action db.AutomationAction) (int, error) {
	if task.OrderID == "" {
		return 0, fmt.Errorf("%w: 订单改价缺少订单ID", errActionNotPerformed)
	}
	// priceCents 是目标价格的整数分表示；parseErr 表示动作配置缺失或金额格式非法。
	priceCents, parseErr := adjustPriceCentsFromConfig(action.ConfigJSON)
	if parseErr != nil {
		return 0, fmt.Errorf("%w: %v", errActionNotPerformed, parseErr)
	}
	// adjustErr 表示包含暂时性平台繁忙重试后的最终改价结果。
	if adjustErr := e.adjustOrderPriceWithRetry(ctx, task, priceCents); adjustErr != nil {
		return 0, adjustErr
	}
	return 1, nil
}

// adjustOrderPriceWithRetry 为规则改价和 AI 报价共用平台暂忙重试；不可确认的传输结果和终态业务拒绝不得自动重放。
func (e *automationActionExecutor) adjustOrderPriceWithRetry(ctx context.Context, task Task, priceCents int64) error {
	// attempt 是当前已发送的改价请求次数，最多执行预设次数以避免无限占用自动化工作线程。
	for attempt := 1; attempt <= adjustPriceTransientRetryLimit; attempt++ {
		// attemptErr 是本次请求、凭证恢复和 Cookie 条件写回后的最终结果。
		attemptErr := e.adjustOrderPriceAttempt(ctx, task, priceCents, true)
		if attemptErr == nil {
			return nil
		}
		// uncertain 表示请求可能已被平台执行，重复提交会造成价格状态无法判定，必须交由人工核对。
		var uncertain *uncertainActionError
		if errors.As(attemptErr, &uncertain) || !isAdjustPriceTransientBusy(attemptErr) || attempt == adjustPriceTransientRetryLimit {
			return attemptErr
		}
		e.logger.Info("订单改价暂时不可用，稍后重试", "account", task.AccountID, "order_id", task.OrderID, "attempt", attempt, "limit", adjustPriceTransientRetryLimit)
		// retryTimer 控制下一次平台请求的最小间隔，并在上下文取消时立即释放本次自动化任务。
		retryTimer := time.NewTimer(adjustPriceTransientRetryGap)
		select {
		case <-ctx.Done():
			if !retryTimer.Stop() {
				select {
				case <-retryTimer.C:
				default:
				}
			}
			return fmt.Errorf("%w: 订单改价重试等待被取消: %v", errActionNotPerformed, ctx.Err())
		case <-retryTimer.C:
		}
	}
	return fmt.Errorf("%w: 订单改价重试次数耗尽", errActionNotPerformed)
}

// isAdjustPriceTransientBusy 判断平台是否明确返回订单状态尚未同步完成的暂时性改价失败。
func isAdjustPriceTransientBusy(err error) bool {
	if err == nil {
		return false
	}
	// message 是不含凭证明文的远端业务错误文本，只匹配已验证的暂时性返回而不重试订单关闭等终态错误。
	message := err.Error()
	return strings.Contains(message, "CANNOT_MODIFY_FEE") || strings.Contains(message, "稍后重试") || strings.Contains(message, "稍后再试")
}

// adjustOrderPriceAttempt 使用凭证快照调用订单改价，并以指纹条件写回响应 Cookie；仅 Session 失效时最多执行一次账号恢复后重试。
func (e *automationActionExecutor) adjustOrderPriceAttempt(ctx context.Context, task Task, priceCents int64, allowCredentialRecovery bool) error {
	// session 固定本次 MTOP 请求的最小凭证视图，外部调用期间不持有账号凭证锁。
	session, err := e.openShipmentConsignSession(ctx, task.AccountID)
	if err != nil {
		return err
	}
	// succeeded、returns、updatedCookie、callErr 分别是改价的业务成功标记、业务返回、扁平 Cookie 更新和调用错误。
	succeeded, returns, updatedCookie, callErr := e.mtop().AdjustOrderPriceContext(session.requestContext, session.cookieStr, task.OrderID, priceCents)
	// result 归并 MTOP 远端结果，Cookie 写回随后独立处理。
	result := shipmentConsignResult{succeeded: succeeded, returns: returns, updatedCookie: updatedCookie, callErr: callErr}
	// cookiePersistence 收集响应 Cookie 的条件写回结果，并在锁外同步在线运行时。
	cookiePersistence := e.persistShipmentConsignCookies(ctx, task.AccountID, session, result)
	// persistenceErrs 收集本地 Cookie 写回失败；改价结果本身不依赖本地事实写入。
	persistenceErrs := cookiePersistence.errors
	// sessionErr 将请求层错误和远端业务失败统一为凭证状态判断输入。
	sessionErr := result.callErr
	if sessionErr == nil && !result.succeeded {
		sessionErr = errors.New(strings.Join(result.returns, "; "))
	}
	if mtop.IsSessionExpiredErr(sessionErr) {
		// credentialLabel 标识唯一允许调用账号恢复器的 Session 失效；Token 已由 MTOP 内部处理。
		credentialLabel := "Session"
		if len(persistenceErrs) > 0 {
			return errors.Join(fmt.Errorf("订单改价 %s 已失效: %w", credentialLabel, sessionErr), errors.Join(persistenceErrs...))
		}
		// recoverer 是当前生效的凭证恢复器快照，避免一次判断期间被替换两次。
		recoverer := e.recoverer()
		if allowCredentialRecovery && recoverer != nil && recoverer.RecoverExpiredCredential(ctx, task.AccountID) {
			e.logger.Info("订单改价凭证恢复成功，重新执行改价", "account", task.AccountID, "order_id", task.OrderID)
			return e.adjustOrderPriceAttempt(ctx, task, priceCents, false)
		}
		if !allowCredentialRecovery {
			return fmt.Errorf("%w: 订单改价在凭证恢复后仍返回 %s 失效: %v", errActionNotPerformed, credentialLabel, sessionErr)
		}
		return fmt.Errorf("%w: 订单改价 %s 已失效且凭证恢复失败: %v", errActionNotPerformed, credentialLabel, sessionErr)
	}
	if result.callErr != nil {
		// errorKind、hasErrorKind 保存 MTOP 错误分类；明确业务拒绝终止重试，平台系统错误保留为可恢复失败。
		errorKind, hasErrorKind := mtop.MTopErrorKindOf(result.callErr)
		if hasErrorKind && errorKind == mtop.MTopErrorBusiness {
			// failure 标记平台已经明确拒绝的改价，防止零成功动作被通用恢复队列再次提交。
			failure := noRetryAction(result.callErr)
			if len(persistenceErrs) > 0 {
				return errors.Join(failure, errors.Join(persistenceErrs...))
			}
			return failure
		}
		if hasErrorKind && errorKind == mtop.MTopErrorSystem {
			if len(persistenceErrs) > 0 {
				return errors.Join(result.callErr, errors.Join(persistenceErrs...))
			}
			return result.callErr
		}
		if len(persistenceErrs) > 0 {
			result.callErr = errors.Join(result.callErr, errors.Join(persistenceErrs...))
		}
		return uncertainAction(result.callErr)
	}
	if !result.succeeded {
		// failure 是远端拒绝改价的业务错误，例如订单已付款或已关闭；平台已明确未执行时禁止运行级自动重放。
		failure := noRetryAction(fmt.Errorf("订单改价失败: %s", strings.Join(result.returns, "; ")))
		if len(persistenceErrs) > 0 {
			return errors.Join(failure, errors.Join(persistenceErrs...))
		}
		return failure
	}
	if len(persistenceErrs) > 0 {
		// 平台已明确返回改价成功，响应 Cookie 未写回只影响本地凭证，不改变已完成的改价；
		// 判为结果未知会让运行进入人工核对，却无任何订单侧风险。
		e.logger.Warn("订单改价已成功，但响应 Cookie 未写回，按成功处理", "account", task.AccountID, "order_id", task.OrderID, "err", errors.Join(persistenceErrs...))
	}
	return nil
}

// adjustPriceCentsFromConfig 从动作配置解析目标价格并转换为整数分。
// 金额使用十进制字符串解析，最多两位小数，禁止浮点运算引入误差。
func adjustPriceCentsFromConfig(configJSON string) (int64, error) {
	// cfg 保存改价动作的目标价格配置；target_price 以元为单位的字符串。
	var cfg struct {
		TargetPrice string `json:"target_price"`
	}
	if // err 是动作配置 JSON 的解析错误。
	err := json.Unmarshal([]byte(configJSON), &cfg); err != nil {
		return 0, fmt.Errorf("解析改价动作配置: %w", err)
	}
	return parseYuanToCents(cfg.TargetPrice)
}

// parseYuanToCents 把以元为单位的十进制金额文本转换为整数分。
// 允许 0.01 到 1000000 元、至多两位小数；非法格式返回错误。
func parseYuanToCents(raw string) (int64, error) {
	// cents 是统一金额解析器返回的整数分结果。
	cents, parseErr := money.ParseYuanToCents(raw)
	if parseErr != nil {
		return 0, fmt.Errorf("目标价格格式非法: %q", raw)
	}
	if cents <= 0 || cents > 100000000 {
		return 0, fmt.Errorf("目标价格必须在 0.01 到 1000000 元之间: %q", raw)
	}
	return cents, nil
}

// openShipmentConsignSession 在账号凭证锁内读取最小运行时视图，再在锁外构造 MTOP 会话；返回的 Cookie 只供当前确认发货请求使用。
func (e *automationActionExecutor) openShipmentConsignSession(ctx context.Context, accountID string) (shipmentConsignSession, error) {
	// unlock 释放账号凭证锁；锁仅保护运行时 Cookie 和 metadata 的读取。
	unlock := e.store.LockAccountCredentials(accountID)
	// runtimeData 是确认发货所需的最小 Cookie 与 metadata 运行视图，不包含登录密码和账号资料。
	runtimeData, readErr := e.store.Cookies.GetCookieRuntimeData(ctx, accountID)
	unlock()
	if readErr != nil {
		return shipmentConsignSession{}, readErr
	}
	// snapshot 与 snapshotOK 分别表示 metadata 中的完整 Cookie Jar 及其可用性。
	snapshot, snapshotOK := cookierefresh.SnapshotFromMetadataOK(runtimeData.MetadataJSON)
	if strings.TrimSpace(runtimeData.Value) == "" && !snapshotOK {
		return shipmentConsignSession{}, fmt.Errorf("账号 %s Cookie 为空", accountID)
	}
	// session 固定请求上下文和响应 Cookie 会话，后续持久化通过指纹检测并发更新。
	session := shipmentConsignSession{
		cookieStr:             runtimeData.Value,
		credentialFingerprint: credentialRuntimeFingerprint(runtimeData),
	}
	// 声明出站账号作用域，使该请求按账号绑定的代理出站。
	ctx = mtop.WithAccountScope(ctx, accountID)
	if snapshotOK {
		session.requestContext, session.cookieSession = mtop.WithCookieSnapshot(ctx, snapshot)
	} else {
		session.requestContext, session.cookieSession = mtop.WithFlatCookieSession(ctx, session.cookieStr)
	}
	return session, nil
}

// persistShipmentConsignCookies 条件写入确认发货响应产生的 Cookie，并在账号凭证锁外同步在线发送器和等待中的自动化任务。
func (e *automationActionExecutor) persistShipmentConsignCookies(ctx context.Context, accountID string, session shipmentConsignSession, result shipmentConsignResult) shipmentCookiePersistence {
	// value、snapshot、changed 分别是响应会话合并后的扁平 Cookie、完整 Jar 和变更标记。
	value, snapshot, changed := session.cookieSession.State()
	// sessionHandled 表示当前请求由完整 Cookie Jar 处理，避免历史扁平值覆盖权威快照。
	sessionHandled := snapshot != nil
	// responseChanged 表示需要检查并持久化来自 MTOP 响应的 Cookie 状态。
	responseChanged := changed || (!sessionHandled && result.callErr == nil && result.updatedCookie != "" && result.updatedCookie != session.cookieStr)
	if !responseChanged {
		return shipmentCookiePersistence{}
	}
	// unlock 保护重新读取凭证和条件写回；外部 MTOP I/O 已经结束。
	unlock := e.store.LockAccountCredentials(accountID)
	// currentData 是写回前重新读取的最新最小凭证视图。
	currentData, currentErr := e.store.Cookies.GetCookieRuntimeData(ctx, accountID)
	// persistence 保存锁内检查和写回的结果，锁释放后再同步运行时。
	persistence := shipmentCookiePersistence{}
	if currentErr != nil {
		persistence.errors = append(persistence.errors, fmt.Errorf("读取确认发货最新 Cookie: %w", currentErr))
	} else if credentialRuntimeFingerprint(currentData) != session.credentialFingerprint {
		persistence.errors = append(persistence.errors, errors.New("确认发货响应 Cookie 与并发更新冲突，已跳过旧响应写回"))
	} else if changed {
		// metadata 保留非快照 metadata，仅在响应有权威 Jar 时写入新快照。
		metadata := cookierefresh.MetadataWithoutSnapshot(currentData.MetadataJSON)
		if snapshot != nil {
			metadata = cookierefresh.MetadataWithSnapshot(currentData.MetadataJSON, snapshot)
		}
		// saveErr 表示权威 Cookie Jar 写入失败。
		if saveErr := e.store.Cookies.UpdateRenewalCookie(ctx, accountID, value, metadata, time.Now().Unix()); saveErr != nil {
			persistence.errors = append(persistence.errors, fmt.Errorf("保存确认发货响应 Cookie Jar: %w", saveErr))
		} else if value != currentData.Value {
			persistence.runtimeCookie, persistence.changed = value, true
		}
	} else if result.callErr == nil && result.updatedCookie != "" && result.updatedCookie != currentData.Value {
		// 历史账号没有权威 Jar 时兼容扁平 Cookie 写回，并清除可能过期的旧 Jar。
		metadata := cookierefresh.MetadataWithoutSnapshot(currentData.MetadataJSON)
		// saveErr 表示扁平 Cookie 写入失败。
		if saveErr := e.store.Cookies.UpdateRenewalCookie(ctx, accountID, result.updatedCookie, metadata, time.Now().Unix()); saveErr != nil {
			persistence.errors = append(persistence.errors, fmt.Errorf("保存刷新后的 Cookie: %w", saveErr))
		} else {
			persistence.runtimeCookie, persistence.changed = result.updatedCookie, true
		}
	}
	unlock()
	if !persistence.changed {
		return persistence
	}
	if e.senders != nil {
		// sender 与 running 分别是当前账号在线发送器和其运行状态；同步发生在凭证锁外。
		if sender, running := e.senders.Sender(accountID); running {
			sender.UpdateCookie(persistence.runtimeCookie)
		}
	}
	e.wakeCredentialBlocked(ctx, accountID)
	return persistence
}

// persistConfirmedShipment 写入远端已确认发货的订单事实；任一事实写入失败时创建幂等补偿记录并把所有错误返回调用方。
func (e *automationActionExecutor) persistConfirmedShipment(ctx context.Context, task Task) []error {
	// persistenceErrs 收集订单状态、发货时间和补偿记录的本地写入错误。
	var persistenceErrs []error
	// sysShip 表示本地订单已由系统确认发货。
	sysShip := true
	// upsertErr 表示本地订单发货状态写入失败。
	if upsertErr := e.store.Orders.Upsert(ctx, task.OrderID, db.OrderUpsertOpts{
		CookieID:      task.AccountID,
		ItemID:        task.ItemID,
		BuyerID:       task.BuyerID,
		ChatID:        task.ChatID,
		OrderStatus:   "shipped",
		SystemShipped: &sysShip,
	}); upsertErr != nil {
		persistenceErrs = append(persistenceErrs, fmt.Errorf("保存本地订单发货状态: %w", upsertErr))
	}
	// eventErr 表示订单发货事实时间写入失败。
	if eventErr := e.store.Automation.MarkOrderEventTime(ctx, task.OrderID, "shipped_at"); eventErr != nil {
		persistenceErrs = append(persistenceErrs, fmt.Errorf("保存订单发货时间: %w", eventErr))
	}
	if len(persistenceErrs) == 0 {
		return nil
	}
	if e.store == nil || e.store.Reconciliations == nil {
		return append(persistenceErrs, errors.New("创建订单发货补偿记录: 补偿存储未初始化"))
	}
	// reconciliationID 是幂等补偿记录的追踪标识；reconciliationErr 表示创建记录时的数据库错误。
	reconciliationID, reconciliationErr := e.store.Reconciliations.CreatePending(
		ctx,
		task.OrderID,
		task.AccountID,
		"manual_status_ship",
		"闲鱼已确认发货，但本地订单状态写入失败: "+errors.Join(persistenceErrs...).Error(),
	)
	if reconciliationErr != nil {
		return append(persistenceErrs, fmt.Errorf("创建订单发货补偿记录: %w", reconciliationErr))
	}
	return append(persistenceErrs, fmt.Errorf("订单发货补偿记录 %s 已创建", reconciliationID))
}

// consignAlreadyDelivered 判断平台是否明确表示订单已发货；重复确认应按幂等成功处理并补写本地发货事实。
func consignAlreadyDelivered(returns []string) bool {
	// returned 是当前平台业务返回文本，只匹配稳定错误码，避免宽泛中文文案误判为已发货。
	for _, returned := range returns {
		if strings.Contains(returned, "ORDER_ALREADY_DELIVERY") {
			return true
		}
	}
	return false
}

// appendTradeText 按实际投递顺序合并多个发货单位，避免确认发货凭证丢失中间卡密内容。
func appendTradeText(current, next string) string {
	next = strings.TrimSpace(next)
	if next == "" {
		return current
	}
	if current == "" {
		return next
	}
	return current + "\n" + next
}

// sendText 向账号在线发送器发送文字消息，并保留确定未发送的错误标记。
func (e *automationActionExecutor) sendText(ctx context.Context, task Task, text string) error {
	// executionErr 在平台副作用前拒绝已取消或失去数据库执行权的旧动作。
	if executionErr := checkRunExecution(ctx); executionErr != nil {
		return fmt.Errorf("%w: %w", ErrMessageNotSent, executionErr)
	}

	if task.ChatID == "" || task.BuyerID == "" {
		return fmt.Errorf("%w: 发送消息缺少 chat_id 或 buyer_id", ErrMessageNotSent)
	}
	if e.senders == nil {
		return fmt.Errorf("%w: 账号发送器未初始化", ErrMessageNotSent)
	}
	// sender、senderOK 分别是当前账号的在线消息发送器及其可用标记，账号离线时必须返回确定未发送错误。
	sender, senderOK := e.senders.Sender(task.AccountID)
	if !senderOK {
		return fmt.Errorf("%w: 账号未在线，无法发送自动化消息", ErrMessageNotSent)
	}
	return sender.SendText(ctx, task.ChatID, task.BuyerID, text)
}

// sendImage 向账号在线发送器发送图片消息，并标记关联卡密组。
func (e *automationActionExecutor) sendImage(ctx context.Context, task Task, imageURL string, cardID int64) error {
	// executionErr 在平台副作用前拒绝已取消或失去数据库执行权的旧动作。
	if executionErr := checkRunExecution(ctx); executionErr != nil {
		return fmt.Errorf("%w: %w", ErrMessageNotSent, executionErr)
	}

	if task.ChatID == "" || task.BuyerID == "" {
		return fmt.Errorf("%w: 发送图片缺少 chat_id 或 buyer_id", ErrMessageNotSent)
	}
	if e.senders == nil {
		return fmt.Errorf("%w: 账号发送器未初始化", ErrMessageNotSent)
	}
	// sender、senderOK 分别是当前账号的在线图片发送器及其可用标记，账号离线时必须返回确定未发送错误。
	sender, senderOK := e.senders.Sender(task.AccountID)
	if !senderOK {
		return fmt.Errorf("%w: 账号未在线，无法发送自动化图片", ErrMessageNotSent)
	}
	return sender.SendImage(ctx, task.ChatID, task.BuyerID, imageURL, cardID, 0, 0)
}

// sendLibraryImage 向账号在线发送器发送图片库图片，并标记关联卡密组；cardID 为 0 表示不关联卡密组。
func (e *automationActionExecutor) sendLibraryImage(ctx context.Context, task Task, imageID, cardID int64) error {
	// executionErr 在平台副作用前拒绝已取消或失去数据库执行权的旧动作。
	if executionErr := checkRunExecution(ctx); executionErr != nil {
		return fmt.Errorf("%w: %w", ErrMessageNotSent, executionErr)
	}
	if task.ChatID == "" || task.BuyerID == "" {
		return fmt.Errorf("%w: 发送图片缺少 chat_id 或 buyer_id", ErrMessageNotSent)
	}
	if e.senders == nil {
		return fmt.Errorf("%w: 账号发送器未初始化", ErrMessageNotSent)
	}
	// sender、senderOK 分别是当前账号的在线发送器及其可用标记，账号离线时必须返回确定未发送错误。
	sender, senderOK := e.senders.Sender(task.AccountID)
	if !senderOK {
		return fmt.Errorf("%w: 账号未在线，无法发送自动化图片", ErrMessageNotSent)
	}
	// librarySender、supported 保存发送器是否支持图片库图片。
	librarySender, supported := sender.(LibraryImageSender)
	if !supported {
		return fmt.Errorf("%w: 当前发送器不支持图片库图片", ErrMessageNotSent)
	}
	return librarySender.SendLibraryImage(ctx, task.ChatID, task.BuyerID, imageID, cardID)
}

// cardContent 读取卡密组内容并拒绝不支持的卡密类型。
func (e *automationActionExecutor) cardContent(_ context.Context, card *db.CardFull) (text, imageURL string, err error) {
	switch card.Type {
	case "text":
		if strings.TrimSpace(card.TextContent) == "" {
			return "", "", fmt.Errorf("文本卡密组缺少内容")
		}
		return card.TextContent, "", nil
	case "data":
		return "", "", fmt.Errorf("data 卡密必须通过 sendDataCard 发送")
	case "image":
		if strings.TrimSpace(card.ImageURL) == "" {
			return "", "", fmt.Errorf("图片卡密组缺少图片 URL 或图片库图片")
		}
		return "", card.ImageURL, nil
	case "api":
		return "", "", fmt.Errorf("API 卡密必须通过 sendAPICard 发送")
	default:
		return "", "", fmt.Errorf("未知卡密类型: %s", card.Type)
	}
}

// cookieValue 读取账号 Cookie，优先使用测试或运行时覆盖的数据源。
func (e *automationActionExecutor) cookieValue(ctx context.Context, cookieID string) (string, error) {
	return e.cookieSource(ctx, cookieID)
}

// lockCard 获取指定卡密组的进程内互斥锁。
func (e *automationActionExecutor) lockCard(cardID int64) func() {
	// raw 是按卡密组 ID 保存的锁实例。
	raw, _ := e.cardLocks.LoadOrStore(cardID, &sync.Mutex{})
	// mu 是当前卡密组的互斥锁。
	mu := raw.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// credentialRuntimeFingerprint 生成不暴露凭证内容的运行时指纹，用于条件写回冲突检测。
func credentialRuntimeFingerprint(data db.CookieRuntimeData) string {
	// sum 是 Cookie 与 metadata 拼接后的稳定摘要，不会被写入日志或响应。
	sum := sha256.Sum256([]byte(data.Value + "\x00" + data.MetadataJSON))
	return fmt.Sprintf("%x", sum[:])
}

// actionMatchesOrderSpec 判断动作配置的规格是否匹配订单；账号级且已确认全商品的付款规则、不区分规格的账号级评价赠品规则允许空规格动作匹配任意订单规格，商品级规则仍要求完整规格相等。
func actionMatchesOrderSpec(task Task, action db.AutomationAction) bool {
	// cfg 保存卡密动作的规格过滤配置。
	var cfg struct {
		SpecName  string `json:"spec_name"`
		SpecValue string `json:"spec_value"`
	}
	if json.Unmarshal([]byte(action.ConfigJSON), &cfg) != nil {
		return false
	}
	if strings.TrimSpace(cfg.SpecName) == "" && strings.TrimSpace(cfg.SpecValue) == "" {
		if task.AllowAllItems {
			return true
		}
		return strings.TrimSpace(task.SpecName) == "" && strings.TrimSpace(task.SpecValue) == ""
	}
	return orderspec.Equal(task.SpecName, task.SpecValue, cfg.SpecName, cfg.SpecValue)
}

// deliverySendCount 根据动作单份数量和订单购买数量计算实际发送数量。
func deliverySendCount(task Task, action db.AutomationAction) int {
	// perUnit 是每个购买单位对应的卡密数量。
	perUnit := action.DeliveryCount
	if perUnit <= 0 {
		perUnit = 1
	}
	// qty 是订单购买数量。
	qty := parsePositiveInt(task.Quantity)
	if qty <= 0 {
		qty = 1
	}
	return perUnit * qty
}

// parsePositiveInt 将数量文本解析为非负整数，非法值返回零。
func parsePositiveInt(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	// n 是解析后的数量值；parseErr 表示原始数量文本不符合十进制整数格式。
	n, parseErr := strconv.Atoi(raw)
	if parseErr != nil || n < 0 {
		return 0
	}
	return n
}

// classifyMessageSendError 将消息发送错误统一分类为确定未发送或结果未知。
func classifyMessageSendError(err error) error {
	if err == nil || errors.Is(err, ErrMessageNotSent) {
		return err
	}
	return uncertainAction(err)
}

// renderTemplate 替换自动化消息模板中的订单字段。
func renderTemplate(tpl string, task Task) string {
	// 单次扫描原模板完成替换：字段值里即使含有其他占位符也原样保留，结果不依赖替换顺序。
	return strings.NewReplacer(
		"{order_id}", task.OrderID,
		"{item_id}", task.ItemID,
		"{buyer_id}", task.BuyerID,
		"{chat_id}", task.ChatID,
		"{trigger_type}", task.TriggerType,
		"{spec_name}", task.SpecName,
		"{spec_value}", task.SpecValue,
		"{quantity}", task.Quantity,
		"{amount}", task.Amount,
	).Replace(tpl)
}
