// api_refund_check.go 在买家发起退款时回调 API 卡上配置的退款接口，帮助卖家判断卡密是否已被使用。
// 只读本地订单和售出台账、只请求用户自己的服务器，不调用任何闲鱼退款或关单接口。
package adapter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	cardsapp "xianyu-go/internal/application/cards"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/logsafe"
	"xianyu-go/internal/netguard"
)

// apiRefundMessageLimit 是退款 API 回复买家文案的最大字符数，超出部分截断，避免单条聊天消息过长。
const apiRefundMessageLimit = 500

// 退款回调失败类别；只保存这些固定值，不保存响应正文或网络错误原文。
const (
	// refundReasonTimeout 表示请求超时。
	refundReasonTimeout = "timeout"
	// refundReasonNetwork 表示连接或传输失败。
	refundReasonNetwork = "network"
	// refundReasonHTTPStatus 表示远端返回非 2xx。
	refundReasonHTTPStatus = "http_status"
	// refundReasonInvalidResponse 表示响应不是约定的 JSON 布尔或对象格式。
	refundReasonInvalidResponse = "invalid_response"
	// refundReasonConfigInvalid 表示退款配置无法构造请求。
	refundReasonConfigInvalid = "config_invalid"
)

// apiRefundChecker 处理退款申请系统事件：按订单找到 API 发货卡密组，回调其退款 API，保存结论并按需回复买家。
// 它没有后台 goroutine，Handle 在账号消息分发器的系统事件协程中同步执行，随该协程的 Context 取消。
type apiRefundChecker struct {
	// store 提供订单、售出台账、卡密组配置和回调记录的持久化访问。
	store *db.Store
	// replies 通过聊天应用发送买家回复，使消息进入聊天记录；为空时只记录结论不回复。
	replies engine.ReplyDelivery
	// client 是带出站安全策略的共享 HTTP 客户端；单次超时由请求 Context 控制。
	client *http.Client
	// logger 只记录订单标识、主机名和结论，不记录模板、响应正文或文案。
	logger *slog.Logger
	// now 返回当前时间，测试可替换。
	now func() time.Time
	// gate 让同一订单的退款事件逐个处理，后到事件等前一个回调全部结束后再判断是否重复。
	gate *refundOrderGate
	// mu 保护 cards；锁内不执行任何 I/O。
	mu sync.Mutex
	// cards 保存各订单的退款卡片登记，同一订单只由持有 gate 处理权的协程读改写。
	cards map[refundNoticeKey]refundCards
}

// newAPIRefundChecker 构造退款回调处理器；replies 为空时不回复买家。
func newAPIRefundChecker(store *db.Store, replies engine.ReplyDelivery, logger *slog.Logger) *apiRefundChecker {
	if logger == nil {
		logger = slog.Default()
	}
	return &apiRefundChecker{store: store, replies: replies, client: newAPIRefundHTTPClient(), logger: logger, now: time.Now,
		gate: newRefundOrderGate(), cards: map[refundNoticeKey]refundCards{}}
}

// apiRefundResult 是一次退款回调的解析结论。
type apiRefundResult struct {
	// status 取 db.RefundCheck* 的结论常量。
	status string
	// message 是需要回复买家的文案，可能为空。
	message string
	// httpStatus 是远端 HTTP 状态码，网络失败为 0。
	httpStatus int
	// reason 是失败类别，成功时为空。
	reason string
}

// Handle 处理一条退款申请事件；所有错误只记录日志，不影响其他系统事件处理。
func (c *apiRefundChecker) Handle(ctx context.Context, task automation.Task) {
	if c == nil || c.store == nil || c.store.Orders == nil || c.store.Cards == nil || c.store.RefundChecks == nil || c.store.Cookies == nil {
		return
	}
	// orderID 是退款卡片携带的订单号。
	orderID := strings.TrimSpace(task.OrderID)
	if orderID == "" || task.AccountID == "" {
		return
	}
	// arrival 是卡片到达时间；在等待前一事件之前取得，慢接口不会把重复消息拖成新的申请。
	arrival := c.now()
	// key 是该订单的处理权与登记键。
	key := refundNoticeKey{accountID: task.AccountID, orderID: orderID}
	// 等待时长受前一事件各卡密组的请求超时约束，账号停止时随 ctx 取消。
	if !c.gate.acquire(ctx, key) {
		return
	}
	defer c.gate.release(key)
	// order、err 是本地订单；订单不存在或不属于接收账号时不回调，避免跨账号同号订单误触发。
	order, err := c.store.Orders.Get(ctx, orderID)
	if err != nil || order == nil || order.CookieID != task.AccountID {
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			c.logger.WarnContext(ctx, "退款回调读取订单失败", "order_id", logsafe.ID(orderID), "err", err)
		}
		return
	}
	// ownerID 是账号所有者，售出台账和卡密组都按它隔离。
	ownerID, err := c.store.Cookies.GetOwnerID(ctx, task.AccountID)
	if err != nil || ownerID <= 0 {
		return
	}
	// records 是该订单已发出的卡密台账。
	records, err := c.store.Cards.ListSaleRecordsByOrder(ctx, ownerID, orderID)
	if err != nil {
		c.logger.WarnContext(ctx, "退款回调读取售出台账失败", "order_id", logsafe.ID(orderID), "err", err)
		return
	}
	// contents 按卡密组汇总本账号以 API 方式发出的内容，保证每个卡密组只回调一次。
	contents := map[int64][]string{}
	// record 是当前遍历的售出台账。
	for _, record := range records {
		if record.CardType != "api" || record.CookieID != task.AccountID || record.CardID <= 0 {
			continue
		}
		contents[record.CardID] = append(contents[record.CardID], record.Content)
	}
	// cardIDs 是排序后的卡密组标识，使多卡订单的回调顺序稳定。
	cardIDs := make([]int64, 0, len(contents))
	// cardID 是当前收集的卡密组标识。
	for cardID := range contents {
		cardIDs = append(cardIDs, cardID)
	}
	sort.Slice(cardIDs /* 按卡密组标识升序；i、j 是待比较的两个下标。 */, func(i, j int) bool { return cardIDs[i] < cardIDs[j] })
	if len(cardIDs) == 0 {
		return
	}
	// eventKey、admitted 是本次回调归属的退款申请及是否需要处理。
	eventKey, admitted := c.admitCard(ctx, key, ownerID, refundEventKey(task.Raw), refundCardCreatedAt(task.Raw), arrival)
	if !admitted {
		return
	}
	// replied 记录本次退款事件已回复买家的文案；多个卡密组返回相同文案时只发一次。
	replied := map[string]bool{}
	// cardID 是当前需要回调的卡密组标识。
	for _, cardID := range cardIDs {
		if ctx.Err() != nil {
			return
		}
		c.checkCard(ctx, task, *order, ownerID, cardID, eventKey, contents[cardID], replied)
	}
}

// checkCard 对单个卡密组领取并执行一次退款回调，保存结论后按需回复买家。
// eventKey 是整笔订单统一判定的退款申请标识；replied 是本次事件已发给买家的文案集合，用于跨卡密组去重。
func (c *apiRefundChecker) checkCard(ctx context.Context, task automation.Task, order db.Order, ownerID, cardID int64, eventKey string, delivered []string, replied map[string]bool) {
	// card、err 是发货专用读取的完整卡密组配置；必须仍属于同一用户且仍是 API 卡。
	card, err := c.store.Cards.GetForDelivery(ctx, cardID)
	if err != nil || card == nil || card.UserID != ownerID || card.Type != "api" {
		return
	}
	// config、err 是解析后的 API 卡配置；未配置或未启用退款 API 时直接跳过。
	config, err := cardsapp.ParseAPIConfig(card.APIConfig)
	if err != nil || config.Refund == nil || !config.Refund.Enabled {
		return
	}
	// claim 是 (订单, 卡密组) 的领取参数。
	claim := db.APIRefundCheck{OrderID: order.OrderID, CardID: cardID, UserID: ownerID, CookieID: order.CookieID, EventKey: eventKey}
	claim.ClaimedAt = c.now().Unix()
	// claimed 表示本次事件是否拿到回调权；已有明确结论或正在处理时不再回调。
	claimed, err := c.store.RefundChecks.Claim(ctx, claim, claim.ClaimedAt)
	if err != nil {
		c.logger.WarnContext(ctx, "退款回调领取记录失败", "order_id", logsafe.ID(order.OrderID), "card_id", cardID, "err", err)
		return
	}
	if !claimed {
		return
	}
	// result 是退款 API 的解析结论；请求失败时状态为 failed，只能当作无法判断。
	result := c.call(ctx, *config.Refund, refundTemplateVariables(task, order, cardID, delivered))
	claim.Status, claim.Message, claim.HTTPStatus, claim.ErrorReason = result.status, result.message, result.httpStatus, result.reason
	// finishCtx 在事件 Context 取消后仍允许短时间写回结论，避免记录停留在 pending。
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// finished 表示结论确实写到了本次领取上；被更新的领取取代时不再回复买家，避免两次调用都回复。
	finished, err := c.store.RefundChecks.Finish(finishCtx, claim, c.now().Unix())
	if err != nil {
		c.logger.WarnContext(ctx, "退款回调保存结论失败", "order_id", logsafe.ID(order.OrderID), "card_id", cardID, "err", err)
		return
	}
	if !finished {
		c.logger.InfoContext(ctx, "退款回调结论未写入：记录已被新的领取取代", "order_id", logsafe.ID(order.OrderID), "card_id", cardID)
		return
	}
	c.logger.InfoContext(ctx, "退款 API 回调完成", "order_id", logsafe.ID(order.OrderID), "card_id", cardID, "status", result.status,
		"http_status", result.httpStatus, "reason", result.reason)
	if result.message == "" || result.status == db.RefundCheckFailed {
		return
	}
	if replied[result.message] {
		// 同一事件里其他卡密组已发过相同文案，买家已收到，直接记为已回复。
		c.saveMessageStatus(ctx, claim, db.RefundMessageSent)
		return
	}
	// 只有文案已经发出或结果不确定时才跳过后续相同文案；确定未发送时由其他卡密组的回调继续尝试。
	replied[result.message] = c.replyBuyer(ctx, task, order, claim, result.message)
}

// replyBuyer 把退款 API 返回的文案通过聊天发给买家，并记录一次发送结果；失败不重发，留给卖家人工处理。
// claim 携带领取凭证，发送结果只写到本次领取上。返回买家是否已经或可能已经收到该文案。
func (c *apiRefundChecker) replyBuyer(ctx context.Context, task automation.Task, order db.Order, claim db.APIRefundCheck, message string) bool {
	// chatID、buyerID 优先使用订单事实，缺失时回退退款卡片携带的会话与买家。
	chatID := firstNonEmptyString(order.ChatID, task.ChatID)
	// buyerID 是回复接收方。
	buyerID := firstNonEmptyString(order.BuyerID, task.BuyerID)
	// status 是最终写入的发送状态。
	status := db.RefundMessageFailed
	// delivered 表示文案已发送或无法排除已发送。
	delivered := false
	if c.replies != nil && chatID != "" && buyerID != "" {
		// sendErr 是聊天应用发送错误；结果不确定同样记为失败，避免自动重发造成重复消息。
		// sent 是聊天应用的分段发送确认。
		sent, sendErr := c.replies.SendReply(ctx, engine.ReplyMessage{AccountID: order.CookieID, ChatID: chatID, ToUserID: buyerID, Text: message})
		delivered = sendErr == nil || sent.TextSent || sent.Uncertain
		if sendErr == nil {
			status = db.RefundMessageSent
		} else {
			c.logger.WarnContext(ctx, "退款 API 回复买家失败", "order_id", logsafe.ID(order.OrderID), "card_id", claim.CardID, "err", logsafe.ExternalError(sendErr))
		}
	}
	c.saveMessageStatus(ctx, claim, status)
	return delivered
}

// saveMessageStatus 用独立的短超时写入发送结果；发送本身可能等待平台确认数秒，不能复用写结论时的 Context。
func (c *apiRefundChecker) saveMessageStatus(ctx context.Context, claim db.APIRefundCheck, status string) {
	// statusCtx 在事件 Context 取消后仍允许短时间写回发送结果。
	statusCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// err 是发送状态写入错误。
	if err := c.store.RefundChecks.SetMessageStatus(statusCtx, claim, status, c.now().Unix()); err != nil {
		c.logger.WarnContext(ctx, "退款回复状态保存失败", "order_id", logsafe.ID(claim.OrderID), "card_id", claim.CardID, "err", err)
	}
}

// firstNonEmptyString 返回第一个去除空白后非空的值。
func firstNonEmptyString(values ...string) string {
	// value 是当前候选值。
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// refundTemplateVariables 构造退款请求模板可用的占位符；与 API 发货保持同名变量，另增 {card_id} 与 {delivered_content}。
func refundTemplateVariables(task automation.Task, order db.Order, cardID int64, delivered []string) map[string]string {
	return map[string]string{
		"{order_id}":          order.OrderID,
		"{item_id}":           firstNonEmptyString(order.ItemID, task.ItemID),
		"{buyer_id}":          firstNonEmptyString(order.BuyerID, task.BuyerID),
		"{chat_id}":           firstNonEmptyString(order.ChatID, task.ChatID),
		"{account_id}":        order.CookieID,
		"{cookie_id}":         order.CookieID,
		"{spec_name}":         order.SpecName,
		"{spec_value}":        order.SpecValue,
		"{quantity}":          order.Quantity,
		"{order_quantity}":    order.Quantity,
		"{amount}":            order.Amount,
		"{order_amount}":      order.Amount,
		"{card_id}":           strconv.FormatInt(cardID, 10),
		"{delivered_content}": strings.Join(delivered, "\n"),
		"{trigger_type}":      automation.TriggerRefundRequested,
		"{timestamp}":         time.Now().UTC().Format(time.RFC3339Nano),
	}
}

// defaultRefundPayload 是用户未配置参数和正文时发送的内置字段，保证订单号等关键信息一定随请求送达。
func defaultRefundPayload(variables map[string]string) map[string]any {
	// delivered 是已发卡密内容数组；为空时发送空数组而不是 null。
	delivered := []any{}
	if // text 是按换行拼接的已发内容。
	text := variables["{delivered_content}"]; text != "" {
		// line 是一条已发内容。
		for _, line := range strings.Split(text, "\n") {
			delivered = append(delivered, line)
		}
	}
	return map[string]any{
		"event": automation.TriggerRefundRequested, "order_id": variables["{order_id}"], "item_id": variables["{item_id}"],
		"buyer_id": variables["{buyer_id}"], "chat_id": variables["{chat_id}"], "account_id": variables["{account_id}"],
		"card_id": variables["{card_id}"], "spec_name": variables["{spec_name}"], "spec_value": variables["{spec_value}"],
		"quantity": variables["{quantity}"], "amount": variables["{amount}"], "delivered_content": delivered,
	}
}

// call 按退款配置发送一次请求并解析结论；不重试，任何异常都返回 failed。
func (c *apiRefundChecker) call(ctx context.Context, refund cardsapp.APIRefundConfig, variables map[string]string) apiRefundResult {
	// headers、params、bodyValues 是替换占位符后的请求模板。
	headers := replaceAPIJSONMap(refund.Headers, variables)
	// params 是替换后的查询参数模板。
	params := replaceAPIJSONMap(refund.Params, variables)
	// bodyValues 是替换后的正文模板；为空时沿用发货的参数回退规则，参数也为空时使用内置字段。
	bodyValues := replaceAPIJSONMap(refund.Body, variables)
	if len(bodyValues) == 0 {
		bodyValues = params
	}
	if len(params) == 0 && len(bodyValues) == 0 {
		bodyValues = defaultRefundPayload(variables)
		if refund.Method == http.MethodGet {
			// GET 的查询串无法承载数组，已发内容改为按换行拼接的文本。
			params = defaultRefundPayload(variables)
			params["delivered_content"] = variables["{delivered_content}"]
		}
	}
	// requestURL、err 是退款接口地址解析结果；配置已在保存时校验，这里失败只按配置无效处理。
	requestURL, err := url.Parse(refund.URL)
	if err != nil {
		return apiRefundResult{status: db.RefundCheckFailed, reason: refundReasonConfigInvalid}
	}
	// requestBody 仅用于 POST。
	var requestBody io.Reader
	if refund.Method == http.MethodGet {
		// query 合并固定地址查询串与模板参数。
		query := requestURL.Query()
		// key、value 分别是参数名和替换后的值。
		for key, value := range params {
			query.Set(key, apiJSONScalar(value))
		}
		requestURL.RawQuery = query.Encode()
	} else {
		// body、encodeErr 是按 Content-Type 编码的正文及错误。
		body, encodeErr := encodeAPIDeliveryBody(bodyValues, refund.ContentType)
		if encodeErr != nil {
			return apiRefundResult{status: db.RefundCheckFailed, reason: refundReasonConfigInvalid}
		}
		requestBody = bytes.NewReader(body)
	}
	// requestCtx、cancel 限制单次请求耗时。
	requestCtx, cancel := context.WithTimeout(ctx, time.Duration(refund.Timeout)*time.Second)
	defer cancel()
	// request、err 是受超时控制的出站请求及构造错误。
	request, err := http.NewRequestWithContext(requestCtx, refund.Method, requestURL.String(), requestBody)
	if err != nil {
		return apiRefundResult{status: db.RefundCheckFailed, reason: refundReasonConfigInvalid}
	}
	// key、value 分别是请求头名称和替换后的值。
	for key, value := range headers {
		request.Header.Set(key, apiJSONScalar(value))
	}
	if refund.Method == http.MethodPost && request.Header.Get("Content-Type") == "" {
		request.Header.Set("Content-Type", refund.ContentType)
	}
	request.Header.Set("Accept", "application/json")
	// client 是共享出站客户端。
	client := c.client
	if client == nil {
		client = newAPIRefundHTTPClient()
	}
	// response、err 是远端响应与网络错误；错误原文不保存。
	response, err := client.Do(request)
	if err != nil {
		if isRefundTimeoutError(err) || errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return apiRefundResult{status: db.RefundCheckFailed, reason: refundReasonTimeout}
		}
		return apiRefundResult{status: db.RefundCheckFailed, reason: refundReasonNetwork}
	}
	defer response.Body.Close()
	// raw、readErr 是受 1 MiB 限制的响应体及读取错误。
	raw, readErr := readAPIDeliveryBody(response.Body)
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return apiRefundResult{status: db.RefundCheckFailed, httpStatus: response.StatusCode, reason: refundReasonHTTPStatus}
	}
	if readErr != nil {
		return apiRefundResult{status: db.RefundCheckFailed, httpStatus: response.StatusCode, reason: refundReasonInvalidResponse}
	}
	// refundable、message、ok 是按约定格式解析出的结论、文案及格式是否合法。
	refundable, message, ok := parseRefundResponse(raw)
	if !ok {
		return apiRefundResult{status: db.RefundCheckFailed, httpStatus: response.StatusCode, reason: refundReasonInvalidResponse}
	}
	// result 是明确结论。
	result := apiRefundResult{status: db.RefundCheckNotRefundable, message: message, httpStatus: response.StatusCode}
	if refundable {
		result.status = db.RefundCheckRefundable
	}
	return result
}

// parseRefundResponse 解析退款 API 响应：接受 JSON 布尔 true/false，或带布尔 refundable 字段的对象（也接受包在 data 中）。
// message 只取与 refundable 同层或顶层的字符串字段，去除首尾空白并截断到 apiRefundMessageLimit 个字符；其他形态返回 ok=false。
func parseRefundResponse(raw []byte) (refundable bool, message string, ok bool) {
	// document 是解码后的 JSON 值。
	var document any
	// decoder 保留数字原文，避免数字被当作布尔误判。
	decoder := json.NewDecoder(bytes.NewReader(bytes.TrimSpace(raw)))
	decoder.UseNumber()
	if decoder.Decode(&document) != nil {
		return false, "", false
	}
	// value 是当前识别的顶层值。
	switch value := document.(type) {
	case bool:
		return value, "", true
	case map[string]any:
		// level 是包含 refundable 的对象：优先顶层，其次 data。
		level := value
		if // found 表示顶层是否直接带有 refundable 字段。
		_, found := level["refundable"]; !found {
			// data、isObject 是可选的 data 包装对象。
			data, isObject := value["data"].(map[string]any)
			if !isObject {
				return false, "", false
			}
			level = data
		}
		// flag、isBool 是 refundable 字段值及是否为布尔。
		flag, isBool := level["refundable"].(bool)
		if !isBool {
			return false, "", false
		}
		// text 是同层或顶层的 message 字段。
		text, _ := level["message"].(string)
		if strings.TrimSpace(text) == "" {
			text, _ = value["message"].(string)
		}
		return flag, truncateRefundMessage(strings.TrimSpace(text)), true
	default:
		return false, "", false
	}
}

// truncateRefundMessage 按字符截断回复文案，避免截断出半个 UTF-8 字符。
func truncateRefundMessage(text string) string {
	if utf8.RuneCountInString(text) <= apiRefundMessageLimit {
		return text
	}
	return string([]rune(text)[:apiRefundMessageLimit])
}

// apiRefundMaxTimeout 是退款回调允许配置的最大超时，客户端响应头上限与之对齐。
const apiRefundMaxTimeout = 60 * time.Second

// newAPIRefundHTTPClient 返回退款回调专用客户端：沿用默认出站安全策略，响应头上限放宽到最大超时，
// 实际超时完全由每次请求的 Context 控制，避免用户配置 10 秒以上时被 10 秒响应头上限提前截断。
func newAPIRefundHTTPClient() *http.Client {
	return netguard.PolicyHTTPClientWithTimeouts(nil, 0, apiRefundMaxTimeout, 10*time.Second)
}

// isRefundTimeoutError 判断出站错误是否属于超时（Context 截止、响应头超时或底层网络超时）。
func isRefundTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	// netErr 是实现 net.Error 的底层错误，用于识别传输层超时。
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// refundEventKeyMaxLen 是退款卡片消息 ID 的最大保存长度，与 MySQL VARCHAR(191) 列对齐。
const refundEventKeyMaxLen = 191

// refundEventKey 返回退款卡片的平台消息 ID（WS 帧 1.3）；同一卡片重复推送时 ID 不变，用于区分新的退款申请。
// 帧里没有可用 ID 时返回空字符串，此时只按 (订单, 卡密组) 去重。
func refundEventKey(raw map[string]any) string {
	// idValue 是平台消息 ID 字段的原始值：常规帧在 1.3；新版卡片帧（字段 4 为对象、无字段 3 对象）的字段 1 本身就是消息 ID。
	var idValue any
	if // envelope 是常规帧的平台消息主体。
	envelope, ok := raw["1"].(map[string]any); ok {
		idValue = envelope["3"]
	} else if // hasCard 表示字段 4 是新版卡片对象。
	_, hasCard := raw["4"].(map[string]any); hasCard {
		if // hasNotice 表示字段 3 是简化提醒对象，此时字段 1 不是消息 ID。
		_, hasNotice := raw["3"].(map[string]any); !hasNotice {
			idValue = raw["1"]
		}
	}
	// key 是去除空白后的消息 ID 文本。
	var key string
	switch // value 是消息 ID 的原始值，按实际类型转为文本。
	value := idValue.(type) {
	case string:
		key = strings.TrimSpace(value)
	case json.Number:
		key = value.String()
	case float64:
		key = strconv.FormatFloat(value, 'f', -1, 64)
	case int64:
		key = strconv.FormatInt(value, 10)
	}
	if len(key) > refundEventKeyMaxLen {
		key = key[:refundEventKeyMaxLen]
	}
	return key
}
