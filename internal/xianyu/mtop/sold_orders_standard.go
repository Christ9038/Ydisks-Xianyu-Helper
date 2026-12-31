// Package mtop: 个人号通用已售订单接口（standard）回退实现。
// 当账号未开通卖家工作台（merchant）权限且明确返回无权限错误时，由调用方按需回退到本接口。
package mtop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/xianyu/protocol"
)

// SoldOrdersStandardAPI 是个人号可用的通用已售订单列表端点（mtop.taobao.idle.trade.sold.get/5.0/）。
// 平台字段与状态码已由 v1.1.2 个人号实测确认（PR #189 作者回复，已脱敏）：
// 响应为平铺订单数组 data.items，单条含 bizOrderId、auctionId、buyerId、totalFee、buyAmount、
// createTime、endTime、orderStatus、orderStatusMsg、fastRefund；每页固定 10 条，按 offsetRow 步进。
const SoldOrdersStandardAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.trade.sold.get/5.0/"

// standardSoldOrdersReferer 是通用已售订单请求的来源页。
const standardSoldOrdersReferer = "https://h5.m.goofish.com/"

// standardSoldOrdersPageStep 是通用已售订单接口的单页默认步进，平台侧固定每页 10 条。
const standardSoldOrdersPageStep = 10

// StandardSoldOrderFetcher 是订单同步在无商家权限时使用的可选回退能力，避免扩大基础 Client 契约。
type StandardSoldOrderFetcher interface {
	// FetchStandardSoldOrdersPage 读取通用已售订单列表的指定页（页码从 1 开始）。
	FetchStandardSoldOrdersPage(ctx context.Context, cookies string, pageNumber, pageSize int) (*SoldOrdersPage, error)
}

var _ StandardSoldOrderFetcher = (*ClientImpl)(nil)

// IsMerchantPermissionDeniedErr 判断错误是否明确表示账号无卖家工作台（merchant）接口权限。
// 实测个人号请求 merchant 接口 mtop.taobao.idle.trade.merchant.sold.get/1.0/ 时，平台返回 HTTP 200 且
// ret 为 ["PERMISSION_EXCEPTION::无权限访问"]，这是触发回退的确切错误；NO_PERMISSION 等为保守兼容匹配。
// 仅匹配系统或业务层的权限拒绝，风控验证、Session 过期、Token 过期或网络故障一律返回 false，绝不触发回退。
func IsMerchantPermissionDeniedErr(err error) bool {
	if err == nil || IsRiskVerificationErr(err) || IsSessionExpiredErr(err) || IsMTopTokenExpiredErr(err) {
		return false
	}
	// responseErr 接收结构化的 MTOP 平台响应错误。
	var responseErr *MTopResponseError
	if !errors.As(err, &responseErr) {
		return false
	}
	if responseErr.Kind != MTopErrorSystem && responseErr.Kind != MTopErrorBusiness {
		return false
	}
	// item 是平台返回码数组中的单条原始错误标记。
	for _, item := range responseErr.Ret {
		// upper 是大写化后的单条错误标记，便于精确匹配固定权限错误码。
		upper := strings.ToUpper(strings.TrimSpace(item))
		if strings.Contains(upper, "PERMISSION_EXCEPTION") || strings.Contains(upper, "NO_PERMISSION") {
			return true
		}
		if strings.Contains(item, "无权限访问") || strings.Contains(item, "无权访问") {
			return true
		}
	}
	return false
}

// FetchStandardSoldOrdersPage 使用通用已售订单接口读取第 pageNumber 页（从 1 开始）。
// 仅 MTOP 签名 Token 过期时按既有策略刷新并重试；风控、Session 过期与其他错误立即终止返回。
func (c *ClientImpl) FetchStandardSoldOrdersPage(ctx context.Context, cookies string, pageNumber, pageSize int) (*SoldOrdersPage, error) {
	// currentCookies 保存本轮请求使用的明文 Cookie，禁止写入日志或错误。
	currentCookies := cookies
	// session 用于吸收响应下发的 Set-Cookie。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	} else {
		ctx, _ = WithFlatCookieSession(ctx, currentCookies)
	}
	// lastFailure 保存 Token 重试耗尽时的最后一次失败。
	var lastFailure error
	// attempt 表示含首次请求在内的尝试序号。
	for attempt := 0; attempt < 4; attempt++ {
		// page、err 保存单次分页请求结果及错误。
		page, err := c.fetchStandardSoldOrdersPageOnce(ctx, currentCookies, pageNumber, pageSize)
		if err == nil {
			return page, nil
		}
		if !IsMTopTokenExpiredErr(err) {
			return nil, err
		}
		lastFailure = err
		if attempt == 3 {
			break
		}
		// previousCookies 用于判断当前会话是否已通过响应 Set-Cookie 自动轮换签名 Token。
		previousCookies := currentCookies
		// updatedSession 用于读取响应刚吸收的最新 Cookie。
		if updatedSession := cookieSessionFromContext(ctx); updatedSession != nil {
			currentCookies, _, _ = updatedSession.State()
		}
		if !mtopTokenCookieChanged(previousCookies, currentCookies) {
			// refreshed、refreshErr 保存主动刷新 MTOP 签名 Token 的结果及错误。
			refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
			if refreshErr != nil {
				return nil, fmt.Errorf("通用订单列表 Token 过期且刷新失败: %w", refreshErr)
			}
			currentCookies = refreshed.UpdatedCookies
		}
		// sleepErr 表示重试等待期间的取消错误。
		if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
			return nil, sleepErr
		}
	}
	return nil, fmt.Errorf("通用订单列表接口 Token 重试失败: %w", lastFailure)
}

// fetchStandardSoldOrdersPageOnce 执行一次通用已售订单接口请求；所有出站请求经由 c.httpClient() 节流。
func (c *ClientImpl) fetchStandardSoldOrdersPageOnce(ctx context.Context, cookies string, pageNumber, pageSize int) (*SoldOrdersPage, error) {
	if pageNumber < 1 {
		pageNumber = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = standardSoldOrdersPageStep
	}
	// endpoint 优先取测试覆盖地址，生产默认使用官方通用已售端点。
	endpoint := c.SoldOrdersStandardURL
	if endpoint == "" {
		endpoint = SoldOrdersStandardAPI
	}
	// signingCookies 用于生成签名，requestCookies 是按端点筛选后的请求凭证；两者禁止输出。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookies, standardSoldOrdersReferer, endpoint)
	// token 是签名用的 _m_h5_tk 令牌前半段，禁止输出。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		return nil, &MTopResponseError{Kind: MTopErrorTokenExpired, API: "通用订单列表接口", Detail: "cookie 缺少 _m_h5_tk，无法获取订单列表"}
	}
	// step 控制 offsetRow 步进：平台固定每页 10 条，测试传入小于 10 的页大小时同步按小页步进。
	step := standardSoldOrdersPageStep
	if pageSize < standardSoldOrdersPageStep {
		step = pageSize
	}
	// payload 是通用已售订单接口的查询参数。
	payload := map[string]any{
		"pageNumber":  pageNumber,
		"orderStatus": "ALL",
		"offsetRow":   (pageNumber - 1) * step,
		"rowsPerPage": pageSize,
	}
	// rawPayload、err 保存 JSON 序列化后的查询参数与错误。
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	// dataVal 是参与签名并提交的查询数据串。
	dataVal := string(rawPayload)
	// timestamp 是本次签名的 Unix 毫秒时间戳。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// sign 是本次 MTOP 请求签名，禁止写入错误。
	sign := protocol.GenerateSign(timestamp, token, dataVal)
	// req、err 是构造好的带取消上下文 HTTP POST 请求及错误。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"?"+buildStandardSoldOrdersQuery(timestamp, sign), strings.NewReader("data="+url.QueryEscape(dataVal)))
	if err != nil {
		return nil, errors.New("通用订单列表请求地址无效")
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://h5.m.goofish.com")
	req.Header.Set("Referer", standardSoldOrdersReferer)

	// hc 是内置账号级节流器的受控 HTTP 客户端。
	hc := c.httpClient()
	// resp、err 保存平台响应与传输错误，不暴露签名 URL。
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("通用订单列表请求失败")
	}
	defer resp.Body.Close()
	absorbMTopResponseCookies(ctx, cookies, resp)
	// raw、err 保存受大小限制的响应正文字节与读取错误。
	raw, err := readMTopBody(resp)
	if err != nil {
		return nil, c.mtopResponseFailureWithCause("通用订单列表接口", resp.StatusCode, nil, "读取响应失败", err)
	}
	// decoded 接收通用已售订单接口的平铺 data.items 与 data.nextPage 结构。
	var decoded struct {
		// Ret 是平台返回码数组，仅用于错误分类。
		Ret []string `json:"ret"`
		// Data 承载通用已售订单分页数据。
		Data struct {
			// Items 是平铺订单数组；缺失或 null 表示空列表，非数组报错。
			Items json.RawMessage `json:"items"`
			// NextPage 是平铺在 data 层的分页标志。
			NextPage json.RawMessage `json:"nextPage"`
			// TotalCount 是平台返回的总量提示。
			TotalCount int `json:"totalCount"`
		} `json:"data"`
	}
	// decodeErr 保存 JSON 解析失败原因，避免回显平台原始文本。
	if decodeErr := json.Unmarshal(raw, &decoded); decodeErr != nil {
		return nil, c.mtopResponseFailureWithCause("通用订单列表接口", resp.StatusCode, nil, "JSON 解析失败", decodeErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "平台 ret 未包含 SUCCESS")
	}
	// rawItems 保存解码后的单条订单原始 JSON 数组。
	var rawItems []json.RawMessage
	switch {
	case len(decoded.Data.Items) == 0, strings.TrimSpace(string(decoded.Data.Items)) == "null":
		// 成功响应省略 items 表示没有订单，与商品列表省略 cardList 的约定一致。
		rawItems = nil
	default:
		// itemsErr 保存订单数组类型不合法时的解码错误。
		if itemsErr := json.Unmarshal(decoded.Data.Items, &rawItems); itemsErr != nil {
			return nil, fmt.Errorf("通用订单列表响应 items 非法: %w", c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "响应 data.items 非法"))
		}
	}
	// nextPage、nextPageValid 校验通用接口分页标志，未知形状不得静默视为分页结束。
	nextPage, nextPageValid := standardSoldOrdersNextPage(decoded.Data.NextPage)
	if len(decoded.Data.Items) == 0 && len(decoded.Data.NextPage) == 0 {
		nextPageValid = true
	}
	if !nextPageValid {
		return nil, fmt.Errorf("通用订单列表响应 nextPage 缺失或类型非法: %w", c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "响应 data.nextPage 缺失或类型非法"))
	}
	if nextPage && len(rawItems) == 0 {
		return nil, fmt.Errorf("通用订单列表第 %d 页为空页但 nextPage 为真，分页不完整: %w", pageNumber, c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, "空页仍要求继续分页"))
	}
	// items 保存本页解析成功的全部订单。
	items := make([]SoldOrder, 0, len(rawItems))
	// itemIndex 是条目下标；rawItem 是单条订单原始 JSON。
	for itemIndex, rawItem := range rawItems {
		// item、ok 保存单条订单解析结果及必填标识是否存在。
		item, ok := parseStandardSoldOrder(rawItem)
		if !ok {
			return nil, fmt.Errorf("通用订单列表第 %d 页第 %d 条订单解析失败，分页不完整: %w", pageNumber, itemIndex+1, c.mtopResponseFailure("通用订单列表接口", resp.StatusCode, decoded.Ret, fmt.Sprintf("第 %d 条订单结构不符合接口约定", itemIndex+1)))
		}
		items = append(items, item)
	}
	return &SoldOrdersPage{
		Items:      items,
		NextPage:   nextPage,
		TotalCount: decoded.Data.TotalCount,
	}, nil
}

// standardSoldOrdersNextPage 解析通用接口 data.nextPage 的已知布尔形状。
func standardSoldOrdersNextPage(value json.RawMessage) (bool, bool) {
	// trimmed 是去除空白并转小写后的原始 JSON 文本。
	trimmed := strings.ToLower(strings.TrimSpace(string(value)))
	switch trimmed {
	case "true", "1", `"true"`, `"1"`, `"yes"`:
		return true, true
	case "false", "0", `"false"`, `"0"`, `"no"`:
		return false, true
	default:
		return false, false
	}
}

// buildStandardSoldOrdersQuery 构造通用已售订单接口的查询参数串。
func buildStandardSoldOrdersQuery(timestamp, sign string) string {
	// values 是标准 MTOP 5.0 协议必需的查询参数集合。
	values := url.Values{
		"jsv":           {"2.7.2"},
		"appKey":        {protocol.SignAppKey},
		"t":             {timestamp},
		"sign":          {sign},
		"v":             {"5.0"},
		"type":          {"originaljson"},
		"accountSite":   {"xianyu"},
		"dataType":      {"json"},
		"timeout":       {"20000"},
		"api":           {"mtop.taobao.idle.trade.sold.get"},
		"valueType":     {"original"},
		"sessionOption": {"AutoLoginOnly"},
	}
	return values.Encode()
}

// parseStandardSoldOrder 解析通用已售订单接口的单条平铺订单对象。
func parseStandardSoldOrder(raw json.RawMessage) (SoldOrder, bool) {
	// item 是解码后的平铺订单映射。
	var item map[string]any
	// unmarshalErr 表示订单条目不是合法 JSON 对象。
	if unmarshalErr := json.Unmarshal(raw, &item); unmarshalErr != nil || item == nil {
		return SoldOrder{}, false
	}
	// orderID 是通用接口中的订单主键 bizOrderId。
	orderID := strings.TrimSpace(mtopString(item["bizOrderId"]))
	if orderID == "" {
		return SoldOrder{}, false
	}
	// rawStatus 是平台数字状态码，1=待付款、2=待发货、3=已发货、4=交易成功、6=交易关闭均已实测确认；
	// 退款中没有独立状态码，通过 fastRefund 标记与 orderStatusMsg 文案识别；5、7、8 尚无真实样例。
	rawStatus := strings.TrimSpace(mtopString(item["orderStatus"]))
	// statusMsg 是平台状态文案，用于兜底状态与退款识别。
	statusMsg := strings.TrimSpace(mtopString(item["orderStatusMsg"]))
	// hasRefund 表示交易成功后退款已经完成，订单仍按交易成功处理。
	hasRefund := rawStatus == "4" && isCompletedWithRefundTitle(statusMsg)
	// inRefund 表示订单处于退款中；交易已关闭、文案为“退款成功”或“交易成功，有退款”说明退款已经结束，即使标记未清除也不能再当成退款中。
	inRefund := rawStatus != "6" && !hasRefund && !strings.Contains(statusMsg, "退款成功") &&
		(mtopBool(item["fastRefund"]) || strings.Contains(statusMsg, "退款"))
	// status 是归一化到本地订单状态机的状态。
	status := normalizeStandardSoldOrderStatus(rawStatus, statusMsg, inRefund)
	// amount 按实付金额优先提取订单金额。
	amount := firstMTopString(item, "totalFee", "amount", "auctionPrice")
	// createdAt 是归一化为 UTC 数据库文本的下单时间。
	createdAt := normalizeSoldOrderTime(mtopString(item["createTime"]))
	// completedAt 仅对交易成功订单取结束时间 endTime；关闭订单同样带该字段，但不代表确认收货。
	completedAt := ""
	if status == "completed" {
		completedAt = normalizeSoldOrderEventTime(mtopString(item["endTime"]))
	}
	// quantity 是购买数量，缺省或 0 按 1 处理。
	quantity := strings.TrimSpace(mtopString(item["buyAmount"]))
	if quantity == "" || quantity == "0" {
		quantity = "1"
	}
	// receiverName、receiverPhone、receiverAddr、receiverCity 保存收货信息。
	receiverName, receiverPhone, receiverAddr, receiverCity := extractStandardReceiver(item["logisticsDO"])
	// isBargain 表示该订单是否为砍价单。
	isBargain := strings.EqualFold(strings.TrimSpace(mtopString(item["idleTradeType"])), "BARGAIN")
	if !isBargain {
		// attrs 是可选扩展属性映射。
		if attrs, ok := item["attributes"].(map[string]any); ok {
			isBargain = mtopBool(attrs["isBargain"]) || strings.EqualFold(strings.TrimSpace(mtopString(attrs["priceType"])), "BARGAIN")
		}
	}
	return SoldOrder{
		OrderID:        orderID,
		ItemID:         strings.TrimSpace(mtopString(item["auctionId"])),
		BuyerID:        strings.TrimSpace(mtopString(item["buyerId"])),
		CreatedAt:      createdAt,
		CompletedAt:    completedAt,
		OrderStatus:    status,
		Quantity:       quantity,
		Amount:         amount,
		ReceiverName:   receiverName,
		ReceiverPhone:  receiverPhone,
		ReceiverAddr:   receiverAddr,
		ReceiverCity:   receiverCity,
		IsBargain:      isBargain,
		PlatformStatus: rawStatus,
		HasRefund:      hasRefund,
	}, true
}

// extractStandardReceiver 从通用接口的 logisticsDO 对象提取收货人、电话、完整地址和城市。
func extractStandardReceiver(rawLogistics any) (name, phone, addr, city string) {
	// logistics 是解码后的收货信息对象。
	logistics, ok := rawLogistics.(map[string]any)
	if !ok || logistics == nil {
		return "", "", "", ""
	}
	// prov 是收货省份文本。
	prov := strings.TrimSpace(mtopString(logistics["prov"]))
	city = strings.TrimSpace(mtopString(logistics["city"]))
	// area 是收货区县文本。
	area := strings.TrimSpace(mtopString(logistics["area"]))
	// detail 是街道与门牌详细地址文本。
	detail := strings.TrimSpace(mtopString(logistics["address"]))
	// addrParts 仅收集非空地址片段并拼接。
	addrParts := make([]string, 0, 4)
	// part 是当前非空地址片段。
	for _, part := range []string{prov, city, area, detail} {
		if part != "" {
			addrParts = append(addrParts, part)
		}
	}
	return strings.TrimSpace(mtopString(logistics["fullName"])),
		strings.TrimSpace(mtopString(logistics["mobilePhone"])),
		strings.Join(addrParts, " "),
		city
}

// normalizeStandardSoldOrderStatus 将 raw 数字码与 statusMsg 文案归一到本地状态；inRefund 仍优先标记退款中。
// 已实测的状态码为 1/2/3/4/6，退款中由 inRefund 优先判定；5、7、8 未经真实样例确认，
// 仅按“已结束且非成功”保守归为 cancelled，待取得脱敏样例后再核对。
// 文案回退先识别退款成功和关闭，避免“退款成功”的成功二字被解释成买家确认收货；不产生 I/O。
func normalizeStandardSoldOrderStatus(raw, statusMsg string, inRefund bool) string {
	if inRefund {
		return "refunding"
	}
	switch strings.TrimSpace(raw) {
	case "1":
		return "processing"
	case "2":
		return "pending_ship"
	case "3":
		return "shipped"
	case "4":
		return "completed"
	case "5", "6", "7", "8":
		return "cancelled"
	}
	switch {
	case strings.Contains(statusMsg, "待发货"), strings.Contains(statusMsg, "已付款"), strings.Contains(statusMsg, "等待卖家发货"):
		return "pending_ship"
	case strings.Contains(statusMsg, "已发货"), strings.Contains(statusMsg, "发出"):
		return "shipped"
	case strings.Contains(statusMsg, "关闭"), strings.Contains(statusMsg, "退款成功"):
		return "cancelled"
	case strings.Contains(statusMsg, "成功"), strings.Contains(statusMsg, "完成"):
		return "completed"
	}
	return "unknown"
}

// normalizeSoldOrderEventTime 将平台确认收货等事件时间转换为 RFC3339 UTC 文本，与 orders.completed_at 列约定一致。
// 数字时间按秒或毫秒解释，无时区平台文本固定按 UTC+8 解释，解析失败返回空字符串。
func normalizeSoldOrderEventTime(raw string) string {
	// value 是去除首尾空白后的平台原始时间值。
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	// timestamp、parseErr 保存纯数字时间戳解析结果及错误。
	if timestamp, parseErr := strconv.ParseInt(value, 10, 64); parseErr == nil {
		// instant 是按秒或毫秒换算出的绝对时间点。
		instant := time.Unix(timestamp, 0)
		if len(strings.TrimLeft(value, "-")) >= 13 {
			instant = time.UnixMilli(timestamp)
		}
		return instant.UTC().Format(time.RFC3339)
	}
	// layouts 保存平台事件时间可能出现的文本布局。
	layouts := []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05", "2006/01/02 15:04:05"}
	// layout 是当前尝试解析的时间布局。
	for _, layout := range layouts {
		// location 是无显式时区时使用的平台时区（UTC+8）。
		location := time.UTC
		// timeSeparator 是日期与时间分隔符 T 的位置。
		timeSeparator := strings.IndexByte(value, 'T')
		// hasExplicitZone 表示输入文本是否显式带有时区偏移。
		hasExplicitZone := timeSeparator >= 0 && (strings.HasSuffix(value, "Z") || strings.LastIndexAny(value[timeSeparator+1:], "+-") >= 0)
		if !hasExplicitZone {
			location = time.FixedZone("Xianyu+08", 8*60*60)
		}
		// parsed、parsedErr 保存当前布局的解析结果与错误。
		if parsed, parsedErr := time.ParseInLocation(layout, value, location); parsedErr == nil {
			return parsed.UTC().Format(time.RFC3339)
		}
	}
	return ""
}
