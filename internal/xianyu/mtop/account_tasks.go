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

// RateCreateAPI 用于本次流程后续判断的RateCreateAPI
const (
	RateCreateAPI      = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.rate.create/4.0/"
	PendingRateListAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.merchant.rate.list/1.0/"
	// PolishAccountAPI 是账号级“一键擦亮”端点，不指定商品，由平台决定擦亮哪些商品。
	PolishAccountAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.item.polish/2.0/"
	// SuperExposureAPI 读取账号类型与普通账号的当日擦亮状态。
	SuperExposureAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.super.exposure/1.0/"
	// ShopExposureAPI 读取鱼小铺账号的当日擦亮状态。
	ShopExposureAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idle.shop.exposure/1.0/"
	// RequireFlowerAPI 是卖家向买家索要小红花（求花）的端点；平台会在买家会话中推送一张求花卡片。
	RequireFlowerAPI = "https://h5api.m.goofish.com/h5/mtop.taobao.idlemessage.red.flower/1.0/"
)

// PendingRateOrder 用于本次流程后续判断的PendingRate订单
type PendingRateOrder struct {
	TradeID string `json:"trade_id"`
	ItemID  string `json:"item_id"`
}

// PendingRateResult 用于本次流程后续判断的PendingRate结果
type PendingRateResult struct {
	Orders         []PendingRateOrder
	UpdatedCookies string
}

// AccountTaskResult 用于本次流程后续判断的账号任务结果
type AccountTaskResult struct {
	Success        bool
	Message        string
	UpdatedCookies string
	// AlreadyDone 表示平台回答该动作今天已经完成（目前仅擦亮），本次请求没有产生新的效果。
	AlreadyDone bool
}

// FetchPendingRateOrders 封装FetchPendingRate订单列表业务协调。
func (c *ClientImpl) FetchPendingRateOrders(ctx context.Context, cookiesStr string, page, pageSize int) (*PendingRateResult, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 50
	}
	// data 用于本次流程后续判断的数据
	data := map[string]any{"pageNumber": page, "rowsPerPage": pageSize, "queryType": "ORDER",
		"rateSearchParam": map[string]any{"sellerRateStatus": "5"}}
	// decoded、updated、err 用于本次流程后续判断的decoded、updated、err
	decoded, updated, err := c.accountTaskRequest(ctx, cookiesStr, firstNonEmptyURL(c.RateListURL, PendingRateListAPI),
		"mtop.taobao.idle.merchant.rate.list", "1.0", data, "https://seller.goofish.com/")
	if err != nil {
		return nil, err
	}
	// module 用于本次流程后续判断的module
	module, _ := decoded.Data["module"].(map[string]any)
	// items 用于本次流程后续判断的商品列表
	items, _ := module["items"].([]any)
	// orders 用于本次流程后续判断的订单列表
	orders := make([]PendingRateOrder, 0, len(items))
	// seen 用于本次流程后续判断的seen
	seen := make(map[string]struct{}, len(items))
	// item 表示当前遍历过程中的商品
	for _, item := range items {
		// tradeID 用于本次流程后续判断的tradeID
		tradeID := findStringField(item, "tradeId", "trade_id", "orderId", "orderNo", "order_no")
		if tradeID == "" {
			continue
		}
		if // ok 用于本次流程后续判断的ok
		_, ok := seen[tradeID]; ok {
			continue
		}
		seen[tradeID] = struct{}{}
		orders = append(orders, PendingRateOrder{TradeID: tradeID,
			ItemID: findStringField(item, "itemId", "item_id")})
	}
	return &PendingRateResult{Orders: orders, UpdatedCookies: updated}, nil
}

// RateBuyer 封装Rate买家业务协调。
func (c *ClientImpl) RateBuyer(ctx context.Context, cookiesStr, tradeID, feedback string) (*AccountTaskResult, error) {
	feedback = strings.TrimSpace(feedback)
	if feedback == "" {
		feedback = "不错的买家，交易愉快"
	}
	// decoded、updated、err 用于本次流程后续判断的decoded、updated、err
	decoded, updated, err := c.accountTaskRequest(ctx, cookiesStr, firstNonEmptyURL(c.RateCreateURL, RateCreateAPI),
		"mtop.taobao.idle.rate.create", "4.0", map[string]any{
			"tradeId": tradeID, "rate": 1, "feedback": feedback, "createOrAppend": 0,
		}, "https://www.goofish.com/")
	if err != nil {
		return nil, err
	}
	return &AccountTaskResult{Success: true, Message: firstRet(decoded.Ret), UpdatedCookies: updated}, nil
}

// RequireFlower 为买家已确认收货的订单 tradeID 向买家索要小红花；平台会给买家发送一张求花卡片，因此调用方必须保证同一订单只成功调用一次。
// cookiesStr 是账号当前扁平 Cookie；ctx 携带账号级节流与 Cookie 会话。返回值的 UpdatedCookies 是响应轮换后的最新 Cookie。
// 平台业务拒绝（例如订单状态尚未同步、不可求花或已求过）以统一 MTOP 错误返回，调用方可用 IsRequireFlowerRejectedErr 识别。
func (c *ClientImpl) RequireFlower(ctx context.Context, cookiesStr, tradeID string) (*AccountTaskResult, error) {
	tradeID = strings.TrimSpace(tradeID)
	if tradeID == "" {
		return nil, fmt.Errorf("订单号不能为空")
	}
	// decoded、updated、err 分别保存平台求花响应、响应轮换后的 Cookie 和调用错误。
	decoded, updated, err := c.accountTaskRequest(ctx, cookiesStr, firstNonEmptyURL(c.RequireFlowerURL, RequireFlowerAPI),
		"mtop.taobao.idlemessage.red.flower", "1.0", map[string]any{"orderId": tradeID}, "https://www.goofish.com/")
	if err != nil {
		return nil, err
	}
	return &AccountTaskResult{Success: true, Message: firstRet(decoded.Ret), UpdatedCookies: updated}, nil
}

// IsRequireFlowerRejectedErr 判断求花接口错误是否属于平台普通业务拒绝（订单状态尚未同步、不可求花、已求过等）。
// 业务拒绝不会向买家发出卡片，但可能是暂时的，调用方应以较长退避有限次重试；会话、Token、风控和网络错误不属于此类。
func IsRequireFlowerRejectedErr(err error) bool {
	if err == nil || IsSessionExpiredErr(err) || IsRiskVerificationErr(err) || IsMTopTokenExpiredErr(err) {
		return false
	}
	// kind、classified 保存统一 MTOP 错误分类及其是否已分类。
	kind, classified := MTopErrorKindOf(err)
	return classified && kind == MTopErrorBusiness
}

// rateBizRejected 判断评价接口错误是否同时包含平台业务错误码 FAIL_BIZ_BAD_REQUEST 与任一给定原因文案。
// 优先读取结构化 MTopResponseError.Ret，避免依赖展示文本；同时兼容测试替身或历史调用方只返回错误文本的场景，
// 且无论哪种来源都必须同时出现错误码和原因，只有原因文案不算命中。
func rateBizRejected(err error, reasons ...string) bool {
	if err == nil {
		return false
	}
	// matches 判断单条错误文本是否同时含业务错误码和任一原因文案。
	matches := func(text string) bool {
		// normalized 是小写副本，用于兼容错误码大小写差异。
		normalized := strings.ToLower(text)
		if !strings.Contains(normalized, "fail_biz_bad_request") {
			return false
		}
		// reason 是候选的平台面向用户的业务原因。
		for _, reason := range reasons {
			if strings.Contains(normalized, reason) {
				return true
			}
		}
		return false
	}
	// responseErr 保存统一 MTOP 错误中的原始 ret。
	var responseErr *MTopResponseError
	if errors.As(err, &responseErr) {
		// ret 表示平台返回的一条错误标记，包含错误码和面向用户的业务原因。
		for _, ret := range responseErr.Ret {
			if matches(ret) {
				return true
			}
		}
	}
	return matches(err.Error())
}

// IsRateOrderExpiredErr 判断评价接口是否明确拒绝超过平台评价期限的订单；该错误属于永久业务失败，不应再次请求评价接口。
func IsRateOrderExpiredErr(err error) bool {
	return rateBizRejected(err, "超出30天的订单不允许评价", "超过30天的订单不允许评价")
}

// IsRateAlreadyRatedErr 判断评价接口是否明确返回订单已经评价过；订单的评价目标已经达成，调用方应按成功收口而不是重试。
func IsRateAlreadyRatedErr(err error) bool {
	return rateBizRejected(err, "您已经评价过了", "已经评价过")
}

// IsRateOrderNotRateableErr 判断评价接口是否明确返回当前订单不能评价（平台状态不允许）；属于永久业务失败，不应再次请求。
func IsRateOrderNotRateableErr(err error) bool {
	return rateBizRejected(err, "当前订单不能评价")
}

// 平台用 headerType 区分账号类型，两种类型的擦亮参数和状态字段不同；其他取值表示账号没有擦亮入口。
const (
	// PolishAccountNormal 是普通账号：擦亮须带 doTask=true，否则返回成功但状态不变。
	PolishAccountNormal = 2
	// PolishAccountShop 是鱼小铺账号：擦亮带 doTask=false。
	PolishAccountShop = 3
)

// ErrPolishUnsupported 表示平台没有把账号识别为普通账号或鱼小铺账号，调用方不应发送擦亮请求。
var ErrPolishUnsupported = errors.New("平台未返回可识别的账号类型，无法擦亮")

// PolishState 是账号当日的擦亮状态。
type PolishState struct {
	// AccountType 是 PolishAccountNormal 或 PolishAccountShop。
	AccountType int
	// Polished 表示平台记录当天已经擦亮。
	Polished bool
	// UpdatedCookies 是查询响应轮换后的最新扁平 Cookie。
	UpdatedCookies string
}

// FetchPolishState 读取账号类型与当日擦亮状态。普通账号只请求一次；
// 鱼小铺、首个接口不能识别账号或返回业务拒绝时再请求一次鱼小铺接口，最多两次。
// 其他错误和 ctx 取消时不再请求第二个接口。
func (c *ClientImpl) FetchPolishState(ctx context.Context, cookiesStr string) (*PolishState, error) {
	// state、current、err 是普通账号接口的解析结果、最新 Cookie 和请求错误。
	state, current, err := c.fetchExposure(ctx, cookiesStr, firstNonEmptyURL(c.SuperExposureURL, SuperExposureAPI),
		"mtop.taobao.idle.super.exposure")
	if state != nil {
		return state, nil
	}
	// 只有平台明确的业务拒绝才可能是账号类型不适用；网络、HTTP、风控和会话错误直接结束。
	if err != nil {
		// kind、classified 是错误分类及其是否可识别。
		if kind, classified := MTopErrorKindOf(err); !classified || kind != MTopErrorBusiness || ctx.Err() != nil {
			return nil, err
		}
	}
	// shop、shopErr 是鱼小铺接口的解析结果和请求错误。
	shop, _, shopErr := c.fetchExposure(ctx, current, firstNonEmptyURL(c.ShopExposureURL, ShopExposureAPI),
		"mtop.taobao.idle.shop.exposure")
	if shop != nil {
		return shop, nil
	}
	if shopErr != nil {
		return nil, fmt.Errorf("读取擦亮状态失败: %w", errors.Join(shopErr, err))
	}
	if err != nil {
		return nil, fmt.Errorf("读取擦亮状态失败: %w", err)
	}
	return nil, ErrPolishUnsupported
}

// fetchExposure 请求一个擦亮状态接口。响应无法识别账号类型时返回空状态和空错误；
// 第二个返回值是后续请求应使用的 Cookie。
func (c *ClientImpl) fetchExposure(ctx context.Context, cookiesStr, endpoint, api string) (*PolishState, string, error) {
	// decoded、updated、err 是平台响应、轮换后的 Cookie 和调用错误。
	decoded, updated, err := c.accountTaskRequest(ctx, cookiesStr, endpoint, api, "1.0", map[string]any{}, "https://www.goofish.com/")
	if strings.TrimSpace(updated) == "" {
		updated = cookiesStr
	}
	if err != nil {
		return nil, updated, err
	}
	// headerType 是平台给出的账号类型，缺失时为零。
	headerType, _ := decoded.Data["headerType"].(float64)
	// field 是该账号类型对应的状态对象名。
	field := map[int]string{PolishAccountNormal: "exposureCoin", PolishAccountShop: "exposureShop"}[int(headerType)]
	// exposure、ok 是状态对象及其是否存在。
	exposure, ok := decoded.Data[field].(map[string]any)
	if !ok {
		// ownType 是该接口本应携带状态对象的账号类型。
		ownType := PolishAccountNormal
		if api == "mtop.taobao.idle.shop.exposure" {
			ownType = PolishAccountShop
		}
		if int(headerType) == ownType {
			// 本接口对应的账号类型却没有状态对象时直接报错；另一种类型仍改读其专属接口。
			return nil, updated, fmt.Errorf("%s 返回账号类型 %d 但缺少擦亮状态 %s", api, int(headerType), field)
		}
		return nil, updated, nil
	}
	// polished 是当日是否已擦亮，字段缺失按未擦亮处理。
	polished, _ := exposure["hasPolish"].(bool)
	return &PolishState{AccountType: int(headerType), Polished: polished, UpdatedCookies: updated}, updated, nil
}

// PolishAccount 发送一次账号级擦亮请求；doTask 按账号类型决定。
// 返回成功只代表平台受理，是否生效须再用 FetchPolishState 核实。
func (c *ClientImpl) PolishAccount(ctx context.Context, cookiesStr string, doTask bool) (*AccountTaskResult, error) {
	// decoded、updated、err 是平台响应、轮换后的 Cookie 和调用错误。
	decoded, updated, err := c.accountTaskRequest(ctx, cookiesStr, firstNonEmptyURL(c.PolishItemURL, PolishAccountAPI),
		"mtop.taobao.idle.item.polish", "2.0", map[string]any{"doTask": doTask}, "https://www.goofish.com/")
	if err == nil {
		return &AccountTaskResult{Success: true, Message: firstRet(decoded.Ret), UpdatedCookies: updated}, nil
	}
	if duplicatePolishError(err) {
		return &AccountTaskResult{Success: true, AlreadyDone: true, Message: "今天已经擦亮", UpdatedCookies: updated}, nil
	}
	return nil, err
}

// DownShelfItem 将当前账号名下的指定商品从闲鱼在售状态下架，不执行删除操作。
func (c *ClientImpl) DownShelfItem(ctx context.Context, cookiesStr, itemID string) (*AccountTaskResult, error) {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return nil, fmt.Errorf("商品 ID 不能为空")
	}
	// referer 是下架请求对应的商品详情页来源，用于匹配 PC 卖家态页面请求。
	referer := "https://www.goofish.com/item?id=" + url.QueryEscape(itemID)
	// decoded、updated、err 保存平台下架响应、会话 Cookie 更新和调用错误。
	decoded, updated, err := c.accountTaskRequest(ctx, cookiesStr, firstNonEmptyURL(c.DownShelfItemURL, DownShelfItemAPI),
		"mtop.taobao.idle.item.downshelf", "2.0", map[string]any{"itemId": itemID}, referer)
	if err != nil {
		return nil, err
	}
	// success 必须由平台响应 data.success 明确确认为 true；仅有 MTOP ret 成功不等于商品已下架。
	success, ok := decoded.Data["success"].(bool)
	if !ok || !success {
		return nil, fmt.Errorf("闲鱼商品下架响应未明确确认成功")
	}
	return &AccountTaskResult{Success: true, Message: firstRet(decoded.Ret), UpdatedCookies: updated}, nil
}

// duplicatePolishError 封装duplicatePolish错误业务协调。
func duplicatePolishError(err error) bool {
	if err == nil {
		return false
	}
	// msg 用于本次流程后续判断的msg
	msg := err.Error()
	return strings.Contains(msg, "IDLEITEM_POLISH_AGAIN") || strings.Contains(msg, "已经擦亮") ||
		strings.Contains(msg, "POLISH_DUPLICATE") || strings.Contains(msg, "一天只能擦亮一次")
}

// accountTaskResponse 用于本次流程后续判断的账号任务响应
type accountTaskResponse struct {
	Ret  []string       `json:"ret"`
	Data map[string]any `json:"data"`
}

// accountTaskRequest 封装账号任务请求业务协调。
func (c *ClientImpl) accountTaskRequest(ctx context.Context, cookiesStr, endpoint, api, version string, data map[string]any, referer string) (*accountTaskResponse, string, error) {
	// current 用于本次流程后续判断的current
	current := cookiesStr
	if // session 用于本次流程后续判断的会话
	session := cookieSessionFromContext(ctx); session != nil {
		current, _, _ = session.State()
	}
	// lastFailure 保存最后一次可诊断的 MTOP 失败，供 Token 重试耗尽时返回完整原因。
	var lastFailure error
	// tokenRefreshed 标记本次业务请求是否已经完成签名 Cookie 轮换，供成功重试日志区分首次请求。
	tokenRefreshed := false
	for // attempt 用于本次流程后续判断的尝试次数
	attempt := 0; attempt < 3; attempt++ {
		// previousCookies 记录本次请求前的 Cookie，用于判断响应是否已完成 Token 轮换。
		previousCookies := current
		// decoded、updated、err 用于本次流程后续判断的decoded、updated、err
		decoded, updated, err := c.accountTaskRequestOnce(ctx, current, endpoint, api, version, data, referer)
		// failure 保存本次响应的统一失败分类；成功响应仍沿用原有直接返回路径。
		failure := err
		if err == nil {
			if hasMTopSuccess(decoded.Ret) {
				if tokenRefreshed {
					c.logInfo("MTOP Token 刷新后业务接口重试成功", "api", api, "attempt", attempt+1)
				}
				return decoded, updated, nil
			}
			failure = c.mtopResponseFailure(api, http.StatusOK, decoded.Ret, "")
		}
		lastFailure = failure
		if !IsMTopTokenExpiredErr(failure) {
			return nil, updated, failure
		}
		if updated != "" {
			current = updated
		}
		if mtopTokenCookieChanged(previousCookies, current) {
			tokenRefreshed = true
			c.logInfo("MTOP Token 刷新成功", "api", api, "source", "业务接口响应 Cookie")
		} else {
			// refreshed、refreshErr 用于本次流程后续判断的refreshed、refreshErr
			refreshed, refreshErr := c.RefreshTokenContext(ctx, current)
			if refreshErr != nil {
				return nil, current, fmt.Errorf("刷新 mtop token: %w", refreshErr)
			}
			if refreshed == nil || !mtopTokenCookieChanged(current, refreshed.UpdatedCookies) {
				// tokenRefreshErr 保留原始 Token 过期分类，让上层进入账号级恢复而不是重复发送同一旧签名。
				tokenRefreshErr := fmt.Errorf("%s token 刷新成功但签名 Cookie 未轮换", api)
				return nil, current, errors.Join(failure, tokenRefreshErr)
			}
			current = refreshed.UpdatedCookies
			tokenRefreshed = true
			c.logInfo("MTOP Token 刷新成功", "api", api, "source", "Token 接口")
		}
		if // err 用于本次流程后续判断的err
		err := sleepCtx(ctx, MTopRetryGap); err != nil {
			return nil, current, err
		}
	}
	return nil, current, fmt.Errorf("%s token 重试失败: %w", api, lastFailure)
}

// accountTaskRequestOnce 封装账号任务请求Once业务协调。
func (c *ClientImpl) accountTaskRequestOnce(ctx context.Context, cookiesStr, endpoint, api, version string, data map[string]any, referer string) (*accountTaskResponse, string, error) {
	// signingCookies、requestCookies 用于本次流程后续判断的signingCookies、requestCookies
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookiesStr, referer, endpoint)
	// token 用于本次流程后续判断的令牌
	token := protocol.SignToken(signingCookies)
	if token == "" {
		// 缺少签名令牌属于可由协议续期恢复的凭证状态；保留接口名称便于诊断。
		return nil, cookiesStr, &MTopResponseError{Kind: MTopErrorTokenExpired, API: api, Detail: "cookie 缺少 _m_h5_tk"}
	}
	// rawData、err 用于本次流程后续判断的原始Data、err
	rawData, err := json.Marshal(data)
	if err != nil {
		return nil, cookiesStr, err
	}
	// dataVal 用于本次流程后续判断的数据Val
	dataVal := string(rawData)
	// t 用于本次流程后续判断的t
	t := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// sign 用于本次流程后续判断的sign
	sign := protocol.GenerateSign(t, token, dataVal)
	// query 用于本次流程后续判断的查询
	query := url.Values{}
	query.Set("jsv", "2.7.2")
	query.Set("appKey", protocol.SignAppKey)
	query.Set("t", t)
	query.Set("sign", sign)
	query.Set("v", version)
	// responseType 用于本次流程后续判断的响应类型
	responseType := "originaljson"
	if api == "mtop.taobao.idle.merchant.rate.list" {
		responseType = "json"
		query.Set("valueType", "string")
	}
	query.Set("type", responseType)
	query.Set("accountSite", "xianyu")
	query.Set("dataType", "json")
	query.Set("timeout", "20000")
	query.Set("api", api)
	query.Set("sessionOption", "AutoLoginOnly")
	if api == "mtop.taobao.idlemessage.pc.user.query" {
		query.Set("spm_cnt", "a21ybx.im.0.0")
		query.Set("spm_pre", "a21ybx.home.sidebar.2.4c053da6MpVe1m")
		query.Set("log_id", "4c053da6MpVe1m")
	}
	if api == "mtop.taobao.idle.item.polish" {
		query.Set("spm_cnt", "a21ybx.item.0.0")
		query.Set("spm_pre", "a21ybx.personal.feeds.1.42f86ac21eZ9zd")
		query.Set("log_id", "42f86ac21eZ9zd")
	}
	if api == "mtop.taobao.idle.item.downshelf" {
		query.Set("spm_cnt", "a21ybx.item.0.0")
		query.Set("spm_pre", "a21ybx.item.0.0")
		query.Set("log_id", "xianyu_item_downshelf")
	}
	// req、err 用于本次流程后续判断的req、err
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"?"+query.Encode(),
		strings.NewReader("data="+url.QueryEscape(dataVal)))
	if err != nil {
		return nil, cookiesStr, err
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Referer", referer)
	if // parsedReferer、parseErr 用于本次流程后续判断的解析结果Referer、parseErr
	parsedReferer, parseErr := url.Parse(referer); parseErr == nil && parsedReferer.Scheme != "" && parsedReferer.Host != "" {
		req.Header.Set("Origin", parsedReferer.Scheme+"://"+parsedReferer.Host)
	}
	// resp、err 用于本次流程后续判断的resp、err
	resp, err := c.httpClientWithTimeout(25 * time.Second).Do(req)
	// itemID 是请求针对的商品，非商品类请求为空。
	itemID, _ := data["itemId"].(string)
	if err != nil {
		c.logPlatformResponse(ctx, api, itemID, nil, nil, err)
		return nil, cookiesStr, err
	}
	defer resp.Body.Close()
	// updated 用于本次流程后续判断的updated
	updated := absorbMTopResponseCookies(ctx, cookiesStr, resp)
	// raw、err 用于本次流程后续判断的raw、err
	raw, err := readMTopBody(resp)
	c.logPlatformResponse(ctx, api, itemID, resp, raw, err)
	if err != nil {
		return nil, updated, c.mtopResponseFailureWithCause(api, resp.StatusCode, nil, "读取响应失败", err)
	}
	// decoded 用于本次流程后续判断的decoded
	var decoded accountTaskResponse
	if // err 用于本次流程后续判断的err
	err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, updated, c.mtopResponseFailureWithCause(api, resp.StatusCode, nil, "JSON 解析失败", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, updated, c.mtopResponseFailure(api, resp.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	return &decoded, updated, nil
}

// firstRet 封装firstRet业务协调。
func firstRet(ret []string) string {
	if len(ret) == 0 {
		return "未知响应"
	}
	return ret[0]
}

// firstNonEmptyURL 封装firstNonEmptyURL业务协调。
func firstNonEmptyURL(configured, fallback string) string {
	if strings.TrimSpace(configured) != "" {
		return configured
	}
	return fallback
}

// findStringField 封装findString字段业务协调。
func findStringField(value any, keys ...string) string {
	// wanted 用于本次流程后续判断的wanted
	wanted := make(map[string]struct{}, len(keys))
	// key 表示当前遍历过程中的key
	for _, key := range keys {
		wanted[key] = struct{}{}
	}
	// walk 用于本次流程后续判断的walk
	var walk func(any) string
	walk = func(v any) string {
		switch // x 用于本次流程后续判断的x
		x := v.(type) {
		case map[string]any:
			// key、child 表示当前遍历过程中的key、child
			for key, child := range x {
				if // ok 用于本次流程后续判断的ok
				_, ok := wanted[key]; ok {
					if // text 用于本次流程后续判断的文本
					text := mtopString(child); text != "" {
						return text
					}
				}
			}
			// child 表示当前遍历过程中的child
			for _, child := range x {
				if // text 用于本次流程后续判断的文本
				text := walk(child); text != "" {
					return text
				}
			}
		case []any:
			// child 表示当前遍历过程中的child
			for _, child := range x {
				if // text 用于本次流程后续判断的文本
				text := walk(child); text != "" {
					return text
				}
			}
		}
		return ""
	}
	return walk(value)
}
