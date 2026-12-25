// Package mtop: 安全中心域 — 从卖家工作台读取闲气值与违规记录。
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

// securityCenterReferer 是安全中心页面的 Referer，签名用 Cookie 范围与请求 Cookie 都按该页面过滤。
const securityCenterReferer = "https://seller.goofish.com/?site=COMMONPRO#/seller-sc/home"

// ViolationListAPI 是安全中心「违规列表」端点。
const ViolationListAPI = "https://h5api.m.goofish.com/h5/mtop.idle.pc.security.violation.list/1.0/"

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

// SecurityCenterFetcher 是安全中心只读查询能力，不扩展基础 Client 接口，避免影响其他调用方的 mock。
type SecurityCenterFetcher interface {
	FetchViolationListPage(ctx context.Context, cookies string, pageNumber, pageSize int, statusList string) (*ViolationPage, error)
	FetchSecurityScore(ctx context.Context, cookies string) (*SecurityScore, error)
}

var _ SecurityCenterFetcher = (*ClientImpl)(nil)

// FetchViolationListPage 读取第 pageNumber 页（从 1 开始）的违规记录，pageSize 为每页条数。
// statusList 为空表示「全部」；"0" 为处罚中，"10" 为待处罚。
// 仅 MTOP 签名 Token 过期会刷新后重试，Session、风控与业务错误立即返回。
func (c *ClientImpl) FetchViolationListPage(ctx context.Context, cookies string, pageNumber, pageSize int, statusList string) (*ViolationPage, error) {
	currentCookies := cookies
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	} else {
		ctx, _ = WithFlatCookieSession(ctx, currentCookies)
	}
	var lastFailure error
	for attempt := 0; attempt < 4; attempt++ {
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
		previousCookies := currentCookies
		if session := cookieSessionFromContext(ctx); session != nil {
			currentCookies, _, _ = session.State()
		}
		if !mtopTokenCookieChanged(previousCookies, currentCookies) {
			refreshed, refreshErr := c.RefreshTokenContext(ctx, currentCookies)
			if refreshErr != nil {
				return nil, fmt.Errorf("违规列表 Token 过期且刷新失败: %w", refreshErr)
			}
			currentCookies = refreshed.UpdatedCookies
		}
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
	signingCookies, requestCookies := mtopRequestCookies(ctx, cookies, securityCenterReferer, ViolationListAPI)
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
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	dataVal := string(rawPayload)
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	sign := protocol.GenerateSign(timestamp, token, dataVal)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ViolationListAPI+"?"+buildSecurityQuery(timestamp, sign, "mtop.idle.pc.security.violation.list", "a21107h.43128391.0.0"), strings.NewReader("data="+url.QueryEscape(dataVal)))
	if err != nil {
		return nil, errors.New("违规列表请求地址无效")
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://seller.goofish.com")
	req.Header.Set("Referer", securityCenterReferer)
	req.Header.Set("idle_site_biz_code", "COMMONPRO")

	hc := c.httpClient()
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("违规列表请求失败")
	}
	defer resp.Body.Close()
	absorbMTopResponseCookies(ctx, cookies, resp)
	raw, err := readMTopBody(resp)
	if err != nil {
		return nil, c.mtopResponseFailureWithCause("违规列表接口", resp.StatusCode, nil, "读取响应失败", err)
	}
	var decoded struct {
		Ret  []string `json:"ret"`
		Data struct {
			Data       []map[string]any `json:"data"`
			TotalCount int              `json:"totalCount"`
			HasNext    bool             `json:"hasNext"`
		} `json:"data"`
	}
	if decodeErr := json.Unmarshal(raw, &decoded); decodeErr != nil {
		return nil, c.mtopResponseFailureWithCause("违规列表接口", resp.StatusCode, nil, "JSON 解析失败", decodeErr)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, c.mtopResponseFailure("违规列表接口", resp.StatusCode, decoded.Ret, "HTTP 状态异常")
	}
	if !hasMTopSuccess(decoded.Ret) {
		return nil, c.mtopResponseFailure("违规列表接口", resp.StatusCode, decoded.Ret, "平台 ret 未包含 SUCCESS")
	}
	items := make([]Violation, 0, len(decoded.Data.Data))
	for _, rawItem := range decoded.Data.Data {
		items = append(items, parseViolation(rawItem))
	}
	return &ViolationPage{
		Items:      items,
		NextPage:   decoded.Data.HasNext,
		TotalCount: decoded.Data.TotalCount,
	}, nil
}

// FetchSecurityScore 读取当前账号闲气值。
func (c *ClientImpl) FetchSecurityScore(ctx context.Context, cookies string) (*SecurityScore, error) {
	currentCookies := cookies
	if session := cookieSessionFromContext(ctx); session != nil {
		currentCookies, _, _ = session.State()
	} else {
		ctx, _ = WithFlatCookieSession(ctx, currentCookies)
	}
	signingCookies, requestCookies := mtopRequestCookies(ctx, currentCookies, securityCenterReferer, SecurityScoreAPI)
	token := protocol.SignToken(signingCookies)
	if token == "" {
		return nil, &MTopResponseError{Kind: MTopErrorTokenExpired, API: "闲气值接口", Detail: "cookie 缺少 _m_h5_tk，无法获取闲气值"}
	}
	dataVal := `{"appName":"FM","scoreType":1,"queryScoreLimit":false}`
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	sign := protocol.GenerateSign(timestamp, token, dataVal)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, SecurityScoreAPI+"?"+buildSecurityQuery(timestamp, sign, "mtop.idle.pc.security.score.get", "a21ybx.home.0.0"), strings.NewReader("data="+url.QueryEscape(dataVal)))
	if err != nil {
		return nil, errors.New("闲气值请求地址无效")
	}
	setCommonHeaders(req, requestCookies)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://seller.goofish.com")
	req.Header.Set("Referer", securityCenterReferer)
	req.Header.Set("idle_site_biz_code", "COMMONPRO")

	hc := c.httpClient()
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("闲气值请求失败")
	}
	defer resp.Body.Close()
	absorbMTopResponseCookies(ctx, currentCookies, resp)
	raw, err := readMTopBody(resp)
	if err != nil {
		return nil, c.mtopResponseFailureWithCause("闲气值接口", resp.StatusCode, nil, "读取响应失败", err)
	}
	var decoded struct {
		Ret  []string `json:"ret"`
		Data struct {
			Data struct {
				TotalScore int `json:"totalScore"`
			} `json:"data"`
		} `json:"data"`
	}
	if decodeErr := json.Unmarshal(raw, &decoded); decodeErr != nil {
		return nil, c.mtopResponseFailureWithCause("闲气值接口", resp.StatusCode, nil, "JSON 解析失败", decodeErr)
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
	status := mtopInt(raw["status"])
	// viewConfig 是平台配置容器，PC 展示文案优先于顶层短字段。
	viewConfig, _ := raw["viewConfig"].(map[string]any)
	viewConfigInner, _ := viewConfig["viewConfig"].(map[string]any)

	title := firstMTopString(viewConfigInner, "punishTitleFromPc")
	if title == "" {
		title = mtopString(raw["punishTitle"])
	}
	reason := firstMTopString(viewConfigInner, "punishReasonFromPc")
	if reason == "" {
		reason = mtopString(raw["punishReason"])
	}
	impact := firstMTopString(viewConfigInner, "punishResultFromPc")
	if impact == "" {
		impact = mtopString(raw["punishResult"])
	}
	point := mtopInt(raw["point"])
	punishTime, _ := strconv.ParseInt(strings.TrimSpace(mtopString(raw["punishTime"])), 10, 64)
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
