// Package mtop: 安全中心域 — 从卖家工作台读取闲气值与违规记录。
package mtop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/xianyu/protocol"
)

// securityCenterReferer 是安全中心页面的 Referer，签名用 Cookie 范围与请求 Cookie 都按该页面过滤。
const securityCenterReferer = "https://seller.goofish.com/?site=COMMONPRO#/seller-sc/home"

// ViolationListAPI 是安全中心「违规列表」端点。
const ViolationListAPI = "https://h5api.m.goofish.com/h5/mtop.idle.pc.security.violation.list/1.0/"

// ViolationDetailAPI 是安全中心「违规详情」端点，用于读取违规关联的商品名称与商品 ID。
const ViolationDetailAPI = "https://h5api.m.goofish.com/h5/mtop.idle.pc.security.violation.detail/1.0/"

// SecurityScoreAPI 是安全中心「闲气值」端点。
const SecurityScoreAPI = "https://h5api.m.goofish.com/h5/mtop.idle.pc.security.score.get/1.0/"

// 违规处罚状态（与过滤参数 statusList 一致）。
const (
	// ViolationStatusPunishing 处罚中。
	ViolationStatusPunishing = 0
	// ViolationStatusFinished 处罚完结。
	ViolationStatusFinished = 1
	// ViolationStatusPending 待处罚（由 statusList="10" 推断）。
	ViolationStatusPending = 10
)

// Violation 是违规列表可直接展示的核心字段（对齐卖家工作台「安全中心」表格列）。
type Violation struct {
	// PunishID 是违规编号。
	PunishID string
	// Title 是违规名称（PC 展示文案优先）。
	Title string
	// Reason 是违规原因（PC 展示文案优先）。
	Reason string
	// Impact 是违规影响（PC 展示文案优先）。
	Impact string
	// Point 是闲气值扣分。
	Point int
	// PunishTime 是违规时间的 Unix 毫秒时间戳。
	PunishTime int64
	// PunishEndTime 是处罚结束时间（处罚中记录才有意义），Unix 毫秒。
	PunishEndTime int64
	// Status 是处罚状态：0=处罚中，1=处罚完结，10=待处罚。
	Status int
	// StatusText 是处罚状态的中文展示。
	StatusText string
	// RuleCode 是平台规则码，用于定位具体规则条款。
	RuleCode string
}

// ViolationPage 是一页违规列表。
type ViolationPage struct {
	// Items 是本页违规记录。
	Items []Violation
	// NextPage 表示是否还有下一页。
	NextPage bool
	// TotalCount 是平台提供的全集条数。
	TotalCount int
}

// SecurityScore 是安全中心闲气值读取结果。
type SecurityScore struct {
	// Score 是当前闲气值。
	Score int
}

// ViolationDetail 是违规详情里的关联对象信息，只保留定位违规商品所需的字段。
type ViolationDetail struct {
	// PunishID 是违规编号。
	PunishID string
	// ItemID 是违规关联的商品 ID；订单类或无关联商品的违规为空串。
	ItemID string
	// ItemTitle 是违规关联的商品名称；无关联对象时为空串。
	ItemTitle string
}

// SecurityCenterFetcher 是安全中心只读查询能力，不扩展基础 Client 接口，避免影响其他调用方的 mock。
type SecurityCenterFetcher interface {
	FetchViolationListPage(ctx context.Context, cookies string, pageNumber, pageSize int, statusList string) (*ViolationPage, error)
	FetchViolationDetail(ctx context.Context, cookies string, punishID int64) (*ViolationDetail, error)
	FetchSecurityScore(ctx context.Context, cookies string) (*SecurityScore, error)
}

// 编译期保证 *ClientImpl 实现 SecurityCenterFetcher 接口。
var _ SecurityCenterFetcher = (*ClientImpl)(nil)

// FetchViolationListPage 读取第 pageNumber 页（从 1 开始）的违规记录，pageSize 为每页条数。
// statusList 为空表示「全部」；"0" 为处罚中，"10" 为待处罚。
// 仅 MTOP 签名 Token 过期会刷新后重试，Session、风控与业务错误立即返回。
func (c *ClientImpl) FetchViolationListPage(ctx context.Context, cookies string, pageNumber, pageSize int, statusList string) (*ViolationPage, error) {
	// currentCookies 保存本轮请求实际使用的 Cookie，不向日志或错误输出。
	currentCookies := cookies
	// session 若存在则用上下文里的最新 Cookie 覆盖入参。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	} else {
		ctx, _ = WithFlatCookieSession(ctx, currentCookies)
	}
	// lastFailure 保存 Token 重试耗尽时最后一次平台失败。
	var lastFailure error
	// attempt 表示含首次请求在内的重试序号。
	for attempt := 0; attempt < 4; attempt++ {
		// page, err 保存一次违规列表请求的结果与错误。
		page, err := c.fetchViolationListPageOnce(ctx, currentCookies, pageNumber, pageSize, statusList)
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
		// previousCookies 保存刷新前的 Cookie，用于判断是否已经换发新令牌。
		previousCookies := currentCookies
		// session 若存在则读取响应刚吸收的最新 Cookie。
		if session := cookieSessionFromContext(ctx); session != nil {
			currentCookies, _, _ = session.State()
		}
		if !mtopTokenCookieChanged(previousCookies, currentCookies) {
			// refreshed, refreshErr 保存主动刷新 Token 的结果与错误。
			refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
			if refreshErr != nil {
				return nil, fmt.Errorf("违规列表 Token 过期且刷新失败: %w", refreshErr)
			}
			currentCookies = refreshed.UpdatedCookies
		}
		// sleepErr 保存两次请求之间等待的取消错误。
		if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
			return nil, sleepErr
		}
	}
	return nil, fmt.Errorf("违规列表接口 Token 重试失败: %w", lastFailure)
}

// fetchViolationListPageOnce 执行一次违规列表请求；调用方负责 Token 过期后的恢复重试。
func (c *ClientImpl) fetchViolationListPageOnce(ctx context.Context, cookies string, pageNumber, pageSize int, statusList string) (*ViolationPage, error) {
	if pageNumber < 1 {
		pageNumber = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	// signingCookies, requestCookies 分别提供签名输入与请求作用域 Cookie。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookies, securityCenterReferer, ViolationListAPI)
	// token 是仅在当前请求内参与签名的明文令牌，禁止记录。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		return nil, &MTopResponseError{Kind: MTopErrorTokenExpired, API: "违规列表接口", Detail: "cookie 缺少 _m_h5_tk，无法获取违规列表"}
	}
	// payload 是安全中心违规列表唯一请求格式；statusList 为空时省略（=全部）。
	payload := map[string]any{
		"biz":      "FM",
		"pageNum":  pageNumber,
		"pageSize": pageSize,
	}
	if strings.TrimSpace(statusList) != "" {
		payload["statusList"] = strings.TrimSpace(statusList)
	}
	// rawPayload, err 是分页参数序列化结果及错误。
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	// dataVal 是参与签名并提交的平台查询参数文本。
	dataVal := string(rawPayload)
	// timestamp 是当前请求签名使用的 Unix 毫秒时间。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// sign 是请求签名，禁止在错误中回显请求 URL。
	sign := protocol.GenerateSign(timestamp, token, dataVal)

	// req, err 是带取消上下文的请求及构造错误。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ViolationListAPI+"?"+buildSecurityQuery(timestamp, sign, "mtop.idle.pc.security.violation.list", "a21107h.43128391.0.0"), strings.NewReader("data="+url.QueryEscape(dataVal)))
	if err != nil {
		return nil, errors.New("违规列表请求地址无效")
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://seller.goofish.com")
	req.Header.Set("Referer", securityCenterReferer)
	req.Header.Set("idle_site_biz_code", "COMMONPRO")

	// hc 复用客户端已配置的超时与传输行为。
	hc := c.httpClient()
	// resp, err 保存平台 HTTP 响应及传输错误。
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("违规列表请求失败")
	}
	defer resp.Body.Close()
	absorbMTopResponseCookies(ctx, cookies, resp)
	// raw, err 保存受大小上限保护的响应体和读取错误。
	raw, err := readMTopBody(resp)
	if err != nil {
		return nil, c.mtopResponseFailureWithCause("违规列表接口", resp.StatusCode, nil, "读取响应失败", err)
	}
	// decoded 仅接收违规列表返回的 data 容器与分页字段。
	var decoded struct {
		Ret  []string `json:"ret"`
		Data struct {
			Data       []map[string]any `json:"data"`
			TotalCount int              `json:"totalCount"`
			HasNext    bool             `json:"hasNext"`
		} `json:"data"`
	}
	// decodeErr 保存 JSON 语法或结构错误。
	if decodeErr := json.Unmarshal(raw, &decoded); decodeErr != nil {
		return nil, c.securityDecodeFailure("违规列表接口", resp, decoded.Ret, raw, decodeErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, c.mtopResponseFailure("违规列表接口", resp.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, c.mtopResponseFailure("违规列表接口", resp.StatusCode, decoded.Ret, "平台 ret 未包含 SUCCESS")
	}
	// items 保存本页全部违规记录。
	items := make([]Violation, 0, len(decoded.Data.Data))
	// rawItem 是当前待解析的违规条目。
	for _, rawItem := range decoded.Data.Data {
		items = append(items, parseViolation(rawItem))
	}
	return &ViolationPage{
		Items:      items,
		NextPage:   decoded.Data.HasNext,
		TotalCount: decoded.Data.TotalCount,
	}, nil
}

// FetchViolationDetail 读取指定违规编号的详情，解析出关联商品名称与商品 ID。
// punishID 必须是平台违规编号对应的正整数；仅签名 Token 过期会刷新后重试，Session、风控与业务错误立即返回。
func (c *ClientImpl) FetchViolationDetail(ctx context.Context, cookies string, punishID int64) (*ViolationDetail, error) {
	// currentCookies 保存本轮请求实际使用的 Cookie，不向日志或错误输出。
	currentCookies := cookies
	// session 若存在则用上下文里的最新 Cookie 覆盖入参。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	} else {
		ctx, _ = WithFlatCookieSession(ctx, currentCookies)
	}
	// lastFailure 保存 Token 重试耗尽时最后一次平台失败。
	var lastFailure error
	// attempt 表示含首次请求在内的重试序号。
	for attempt := 0; attempt < 4; attempt++ {
		// detail, err 保存一次违规详情请求的结果与错误。
		detail, err := c.fetchViolationDetailOnce(ctx, currentCookies, punishID)
		if err == nil {
			return detail, nil
		}
		if !IsMTopTokenExpiredErr(err) {
			return nil, err
		}
		lastFailure = err
		if attempt == 3 {
			break
		}
		// previousCookies 保存刷新前的 Cookie，用于判断是否已经换发新令牌。
		previousCookies := currentCookies
		// session 若存在则读取响应刚吸收的最新 Cookie。
		if session := cookieSessionFromContext(ctx); session != nil {
			currentCookies, _, _ = session.State()
		}
		if !mtopTokenCookieChanged(previousCookies, currentCookies) {
			// refreshed, refreshErr 保存主动刷新 Token 的结果与错误。
			refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
			if refreshErr != nil {
				return nil, fmt.Errorf("违规详情 Token 过期且刷新失败: %w", refreshErr)
			}
			currentCookies = refreshed.UpdatedCookies
		}
		// sleepErr 保存两次请求之间等待的取消错误。
		if sleepErr := sleepCtx(ctx, MTopRetryGap); sleepErr != nil {
			return nil, sleepErr
		}
	}
	return nil, fmt.Errorf("违规详情接口 Token 重试失败: %w", lastFailure)
}

// fetchViolationDetailOnce 执行一次违规详情请求；调用方负责 Token 过期后的恢复重试。
func (c *ClientImpl) fetchViolationDetailOnce(ctx context.Context, cookies string, punishID int64) (*ViolationDetail, error) {
	if punishID <= 0 {
		return nil, errors.New("违规详情缺少有效的违规编号")
	}
	// signingCookies, requestCookies 分别提供签名输入与请求作用域 Cookie。
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookies, securityCenterReferer, ViolationDetailAPI)
	// token 是仅在当前请求内参与签名的明文令牌，禁止记录。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		return nil, &MTopResponseError{Kind: MTopErrorTokenExpired, API: "违规详情接口", Detail: "cookie 缺少 _m_h5_tk，无法获取违规详情"}
	}
	// payload 是违规详情唯一请求格式；punishId 必须保持为数字，平台按数值校验。
	payload := map[string]any{
		"biz":      "FM",
		"punishId": punishID,
	}
	// rawPayload, err 是详情参数序列化结果及错误。
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	// dataVal 是参与签名并提交的平台查询参数文本。
	dataVal := string(rawPayload)
	// timestamp 是当前请求签名使用的 Unix 毫秒时间。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// sign 是请求签名，禁止在错误中回显请求 URL。
	sign := protocol.GenerateSign(timestamp, token, dataVal)

	// req, err 是带取消上下文的请求及构造错误。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ViolationDetailAPI+"?"+buildSecurityQuery(timestamp, sign, "mtop.idle.pc.security.violation.detail", "a21107h.42826273.0.0"), strings.NewReader("data="+url.QueryEscape(dataVal)))
	if err != nil {
		return nil, errors.New("违规详情请求地址无效")
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://seller.goofish.com")
	req.Header.Set("Referer", securityCenterReferer)
	req.Header.Set("idle_site_biz_code", "COMMONPRO")

	// hc 复用客户端已配置的超时与传输行为。
	hc := c.httpClient()
	// resp, err 保存平台 HTTP 响应及传输错误。
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("违规详情请求失败")
	}
	defer resp.Body.Close()
	absorbMTopResponseCookies(ctx, cookies, resp)
	// raw, err 保存受大小上限保护的响应体和读取错误。
	raw, err := readMTopBody(resp)
	if err != nil {
		return nil, c.mtopResponseFailureWithCause("违规详情接口", resp.StatusCode, nil, "读取响应失败", err)
	}
	// decoded 仅接收违规详情返回的 data 容器与平台标记。
	var decoded struct {
		Ret  []string `json:"ret"`
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	// decodeErr 保存 JSON 语法或结构错误。
	if decodeErr := json.Unmarshal(raw, &decoded); decodeErr != nil {
		return nil, c.securityDecodeFailure("违规详情接口", resp, c.classifiableDetailRet(decoded.Ret), raw, decodeErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, c.mtopResponseFailure("违规详情接口", resp.StatusCode, c.classifiableDetailRet(decoded.Ret), "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, c.mtopResponseFailure("违规详情接口", resp.StatusCode, c.classifiableDetailRet(decoded.Ret), "平台 ret 未包含 SUCCESS")
	}
	// detail 是解析出的违规编号与关联商品信息。
	detail := parseViolationDetail(punishID, decoded.Data.Data)
	return &detail, nil
}

// punishParameter 匹配本接口自己的参数名 punishId（含 punish_id 与复数）。
var punishParameter = regexp.MustCompile(`(?i)punish_?ids?\b`)

// punishWord 匹配 punish 字样。
var punishWord = regexp.MustCompile(`(?i)punish`)

// linkLike 按结构特征识别链接，不依赖具体域名或页面名：双斜杠（含 JSON 转义）、百分号编码、查询参数、
// 以斜杠开头的路径、名为 punish 的路径段、平台常见后缀的域名，以及多级域名后接参数名以外的 punish 页面（punishPage）。
// 普通斜杠、点号字段名（req.data.punishId/biz）与 Java 类名不是链接，不得匹配，否则普通拒绝会暂停账号。
var linkLike = regexp.MustCompile(`(?i)(\\?/){2}|%[0-9a-f]{2}|[?&][\w.-]+=|punish\?|/punish\b|(^|::|["'=(\s])\\?/\w|` +
	`[a-z0-9-]\.(com|cn|net)(:\d+)?\\?/|([\w-]+\.){2,}[\w-]+(:\d+)?\\?/.*punish([^i_]|i[^d]|_[^i])`)

// violationDetailFailureRet 返回用于失败分类的返回标记：统一风控识别会把任何含 punish 的文本当作安全验证，
// 而本接口的参数名就是 punishId，编号无效等普通拒绝不得因此暂停账号。规则按顺序只有三条：
//  1. 含链接的标记可能指向安全验证页，整条保持原样；
//  2. FAIL_BIZ_ 开头的是业务拒绝，其中的 punish 指违规记录，全部改写；
//  3. 其他标记只改写参数名。
//
// 除 punish 外的风控特征始终保留，因此真正的风控标记不受影响。
func violationDetailFailureRet(ret []string) []string {
	// result 是改写后的副本，不修改平台原始标记。
	result := make([]string, 0, len(ret))
	// value 是单个平台返回标记。
	for _, value := range ret {
		switch {
		case linkLike.MatchString(value):
		case strings.HasPrefix(strings.ToUpper(strings.TrimSpace(value)), "FAIL_BIZ_"):
			value = punishWord.ReplaceAllString(value, "违规")
		default:
			value = punishParameter.ReplaceAllString(value, "违规编号")
		}
		result = append(result, value)
	}
	return result
}

// classifiableDetailRet 返回违规详情用于失败分类的标记；内容被改写时另记平台原文（经统一脱敏），
// 否则日志只剩改写后的文本，无法据此核对平台真实的失败格式。
func (c *ClientImpl) classifiableDetailRet(ret []string) []string {
	// result 是改写后的标记。
	result := violationDetailFailureRet(ret)
	if !slices.Equal(result, ret) {
		// logger 是客户端日志器，未配置时使用默认日志器。
		logger := c.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("违规详情返回标记原文", "log_source", "mtop", "api", "违规详情接口", "platform_ret", formatMTopRet(ret))
	}
	return result
}

// securityDecodeFailure 分类安全中心接口无法解析的响应 resp，避免漏掉平台拦截而继续请求。
// ret 是解析失败前已取得的返回标记，data 类型不符时仍然有效；没有拦截标记且正文 raw 是网页时，按最终地址与正文识别登录页或验证页。
// 识别顺序为网页地址、网页中的拦截特征、HTTP 401：登录页常内嵌验证码脚本，先按地址识别才能触发自动续期；
// 以 401 返回的验证页必须算风控，否则会在风控期间继续发起续期。
// 日志只记录主机名，路径、查询参数与正文只在内存中匹配，不进入日志或错误文本；JSON 正文不参与匹配，因为正常违规数据本身含 punish 字样。
func (c *ClientImpl) securityDecodeFailure(api string, resp *http.Response, ret []string, raw []byte, cause error) error {
	if platformBlockKind(ret) != "" {
		return c.mtopResponseFailureWithCause(api, resp.StatusCode, ret, "JSON 解析失败", cause)
	}
	// kind 是识别出的平台拦截类别，空串表示普通解析失败。
	var kind MTopErrorKind
	// host、path 是请求结束时（含重定向后）的主机名与路径。
	host, path := "", ""
	if resp.Request != nil && resp.Request.URL != nil {
		host, path = strings.ToLower(resp.Request.URL.Hostname()), resp.Request.URL.Path
	}
	// html 表示正文是网页。
	html := bytes.HasPrefix(bytes.TrimSpace(raw), []byte("<"))
	if html {
		kind = platformPageKind(host, path)
		if kind == "" {
			kind = platformBlockKind([]string{path, string(raw)})
		}
	}
	if kind == "" && resp.StatusCode == http.StatusUnauthorized {
		kind = MTopErrorSessionExpired
	}
	if kind == "" {
		return c.mtopResponseFailureWithCause(api, resp.StatusCode, nil, "JSON 解析失败", cause)
	}
	// logger 是客户端日志器，未配置时使用默认日志器。
	logger := c.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Error("MTOP 返回拦截页面", "log_source", "mtop", "api", api, "category", string(kind), "http_status", resp.StatusCode, "host", host)
	return &MTopResponseError{API: api, Kind: kind, HTTPStatus: resp.StatusCode, Detail: "平台返回拦截页面", cause: cause}
}

// parseViolationDetail 从详情响应的 data.data 中提取违规编号与关联商品信息。
// violationContent 为 null 或字段缺失时商品字段返回空串；商品名优先取 title，订单类违规回退 itemTitle。
func parseViolationDetail(punishID int64, raw map[string]any) ViolationDetail {
	// detail 保存解析结果；PunishID 优先使用平台回显值，缺失时回退请求编号。
	detail := ViolationDetail{PunishID: strings.TrimSpace(mtopString(raw["punishId"]))}
	if detail.PunishID == "" {
		detail.PunishID = strconv.FormatInt(punishID, 10)
	}
	// violationContent 是违规关联的商品或订单节点，平台在无关联对象时返回 null。
	violationContent, _ := raw["violationContent"].(map[string]any)
	// ItemID 兼容平台以数字或字符串返回商品 ID。
	detail.ItemID = strings.TrimSpace(mtopString(violationContent["itemId"]))
	// ItemTitle 对商品类违规取 title，对订单类或自定义类违规回退 itemTitle。
	detail.ItemTitle = firstMTopString(violationContent, "title", "itemTitle")
	return detail
}

// FetchSecurityScore 读取当前账号闲气值。
func (c *ClientImpl) FetchSecurityScore(ctx context.Context, cookies string) (*SecurityScore, error) {
	// currentCookies 保存本轮请求实际使用的 Cookie。
	currentCookies := cookies
	// session 若存在则用上下文里的最新 Cookie 覆盖入参。
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	} else {
		ctx, _ = WithFlatCookieSession(ctx, currentCookies)
	}
	// signingCookies, requestCookies 分别提供签名输入与请求作用域 Cookie。
	signingCookies, requestCookies := mtopRequestCookies(ctx, currentCookies, securityCenterReferer, SecurityScoreAPI)
	// token 是仅在当前请求内参与签名的明文令牌。
	token := protocol.SignToken(signingCookies)
	if token == "" {
		return nil, &MTopResponseError{Kind: MTopErrorTokenExpired, API: "闲气值接口", Detail: "cookie 缺少 _m_h5_tk，无法获取闲气值"}
	}
	// dataVal 是闲气值接口固定的空查询参数。
	dataVal := `{"appName":"FM","scoreType":1,"queryScoreLimit":false}`
	// timestamp 是当前请求签名使用的 Unix 毫秒时间。
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	// sign 是请求签名。
	sign := protocol.GenerateSign(timestamp, token, dataVal)

	// req, err 是带取消上下文的请求及构造错误。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, SecurityScoreAPI+"?"+buildSecurityQuery(timestamp, sign, "mtop.idle.pc.security.score.get", "a21ybx.home.0.0"), strings.NewReader("data="+url.QueryEscape(dataVal)))
	if err != nil {
		return nil, errors.New("闲气值请求地址无效")
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://seller.goofish.com")
	req.Header.Set("Referer", securityCenterReferer)
	req.Header.Set("idle_site_biz_code", "COMMONPRO")

	// hc 复用客户端已配置的超时与传输行为。
	hc := c.httpClient()
	// resp, err 保存平台 HTTP 响应及传输错误。
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("闲气值请求失败")
	}
	defer resp.Body.Close()
	absorbMTopResponseCookies(ctx, currentCookies, resp)
	// raw, err 保存受大小上限保护的响应体和读取错误。
	raw, err := readMTopBody(resp)
	if err != nil {
		return nil, c.mtopResponseFailureWithCause("闲气值接口", resp.StatusCode, nil, "读取响应失败", err)
	}
	// decoded 仅接收闲气值返回的总分字段。
	var decoded struct {
		Ret  []string `json:"ret"`
		Data struct {
			Data struct {
				TotalScore int `json:"totalScore"`
			} `json:"data"`
		} `json:"data"`
	}
	// decodeErr 保存 JSON 语法或结构错误。
	if decodeErr := json.Unmarshal(raw, &decoded); decodeErr != nil {
		return nil, c.securityDecodeFailure("闲气值接口", resp, decoded.Ret, raw, decodeErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, c.mtopResponseFailure("闲气值接口", resp.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, c.mtopResponseFailure("闲气值接口", resp.StatusCode, decoded.Ret, "平台 ret 未包含 SUCCESS")
	}
	return &SecurityScore{Score: decoded.Data.Data.TotalScore}, nil
}

// buildSecurityQuery 构造安全中心两个接口的 query string（签名不覆盖 query）。
func buildSecurityQuery(timestamp, sign, api, spmCnt string) string {
	// values 是平台协议固定的查询参数集合。
	values := url.Values{
		"jsv":            {"2.7.2"},
		"appKey":         {protocol.SignAppKey},
		"t":              {timestamp},
		"sign":           {sign},
		"v":              {"1.0"},
		"type":           {"originaljson"},
		"accountSite":    {"xianyu"},
		"dataType":       {"json"},
		"timeout":        {"20000"},
		"needLoginPC":    {"true"},
		"showErrorToast": {"true"},
		"api":            {api},
		"sessionOption":  {"AutoLoginOnly"},
		"spm_cnt":        {spmCnt},
	}
	return values.Encode()
}

// parseViolation 把平台违规条目解析为 Violation；未知状态仍保留原始 status 数值并回退「未知」。
func parseViolation(raw map[string]any) Violation {
	// status 是平台返回的处罚状态数值。
	status := mtopInt(raw["status"])
	// viewConfig 是平台配置容器，PC 展示文案优先于顶层短字段。
	viewConfig, _ := raw["viewConfig"].(map[string]any)
	// viewConfigInner 是 viewConfig 里真正承载 PC 文案的内层。
	viewConfigInner, _ := viewConfig["viewConfig"].(map[string]any)

	// title 是违规名称，优先取 PC 展示文案。
	title := firstMTopString(viewConfigInner, "punishTitleFromPc")
	if title == "" {
		title = mtopString(raw["punishTitle"])
	}
	// reason 是违规原因，优先取 PC 展示文案。
	reason := firstMTopString(viewConfigInner, "punishReasonFromPc")
	if reason == "" {
		reason = mtopString(raw["punishReason"])
	}
	// impact 是违规影响，优先取 PC 展示文案。
	impact := firstMTopString(viewConfigInner, "punishResultFromPc")
	if impact == "" {
		impact = mtopString(raw["punishResult"])
	}
	// point 是闲气值扣分（取 point 字段，不取 pointPunish）。
	point := mtopInt(raw["point"])
	// punishTime 是违规时间的毫秒时间戳。
	punishTime, _ := strconv.ParseInt(strings.TrimSpace(mtopString(raw["punishTime"])), 10, 64)
	// punishEndTime 是处罚结束时间的毫秒时间戳。
	punishEndTime, _ := strconv.ParseInt(strings.TrimSpace(mtopString(raw["punishEndTime"])), 10, 64)

	return Violation{
		PunishID:      mtopString(raw["punishId"]),
		Title:         title,
		Reason:        reason,
		Impact:        impact,
		Point:         point,
		PunishTime:    punishTime,
		PunishEndTime: punishEndTime,
		Status:        status,
		StatusText:    violationStatusText(status),
		RuleCode:      mtopString(raw["ruleCode"]),
	}
}

// violationStatusText 返回处罚状态中文展示。
func violationStatusText(status int) string {
	switch status {
	case ViolationStatusPunishing:
		return "处罚中"
	case ViolationStatusFinished:
		return "处罚完结"
	case ViolationStatusPending:
		return "待处罚"
	default:
		return "未知"
	}
}
