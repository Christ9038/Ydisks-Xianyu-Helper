package mtop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strings"
)

// PublishImageUploadError 标记正式商品发布请求前发生的图片上传错误。
type PublishImageUploadError struct {
	// Err 保存可展示的错误，不包含响应正文、查询参数或凭证。
	Err error
}

// Error 返回可供批次和人工操作展示的上传错误。
func (failure *PublishImageUploadError) Error() string { return failure.Err.Error() }

// Unwrap 让批次中止逻辑仍能识别明确的会话失效和验证要求。
func (failure *PublishImageUploadError) Unwrap() error { return failure.Err }

// uploadRequestID 只允许日志记录短标识，忽略响应头中出现的 URL 或非标识文本。
var uploadRequestID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,96}$`)

// platformBlockKind 按与其他 MTOP 接口相同的优先级，把 markers 归为风控、会话失效或 Token 失效；都不匹配时返回空串。
func platformBlockKind(markers []string) MTopErrorKind {
	switch {
	case isRiskVerificationRet(markers):
		return MTopErrorRiskVerification
	case isSessionExpiredRet(markers):
		return MTopErrorSessionExpired
	case isTokenExpiredRet(markers):
		return MTopErrorTokenExpired
	}
	return ""
}

// isPlatformLoginPage 判断小写主机名 host 与路径 path 是否为平台登录页；请求被重定向到这里说明登录已失效。
// passport.goofish.com 同时承载登录页与 /iv 身份验证页，只有首页和登录路径才算登录页；任何主机上的 punish、captcha 路径都是验证页。
func isPlatformLoginPage(host, path string) bool {
	path = strings.ToLower(path)
	if strings.Contains(path, "punish") || strings.Contains(path, "captcha") {
		return false
	}
	switch host {
	case "login.taobao.com", "login.goofish.com":
		return true
	case "passport.goofish.com":
		return path == "" || path == "/" || strings.Contains(path, "login") && !strings.HasPrefix(path, "/iv")
	}
	return false
}

// uploadResponseFailure 生成可展示的上传错误并记录安全的外部响应元数据。
func (client *ClientImpl) uploadResponseFailure(ctx context.Context, response *http.Response, body []byte, fallback string) error {
	// contentType 是去除参数的响应媒体类型。
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	// host 是请求结束时的主机名，不包含路径、用户信息和查询参数。
	host := ""
	// path 仅在内存中用于识别平台明确的登录或验证跳转。
	path := ""
	if response.Request != nil && response.Request.URL != nil {
		host = strings.ToLower(response.Request.URL.Hostname())
		path = strings.ToLower(response.Request.URL.Path)
	}
	// requestID 是通过格式校验的上游请求标识。
	requestID := response.Header.Get("X-Request-ID")
	if !uploadRequestID.MatchString(requestID) {
		requestID = ""
	}
	// document 是用于识别 HTML 的响应前缀，不进入日志或错误文本。
	document := bytes.ToLower(bytes.TrimSpace(body[:min(len(body), 512)]))
	// html 表示响应声明为 HTML 或正文以 HTML 文档标记开头。
	html := contentType == "text/html" || bytes.HasPrefix(document, []byte("<!doctype html")) || bytes.HasPrefix(document, []byte("<html"))
	// blocked 是正文中的平台拦截类别；正文只在内存中匹配，不进入日志或错误文本，漏判会让批次在风控后继续请求。
	blocked := platformBlockKind([]string{string(body)})
	// kind、failure 保存调用方使用的稳定类别和可展示错误。
	kind, failure := "invalid_response", errors.New(fallback)
	switch {
	case response.StatusCode == http.StatusUnauthorized || (html && isPlatformLoginPage(host, path)):
		kind = "login_required"
		failure = &MTopResponseError{API: "商品图片上传接口", Kind: MTopErrorSessionExpired, HTTPStatus: response.StatusCode}
	case html && (host == "goofish.com" || strings.HasSuffix(host, ".goofish.com") ||
		host == "taobao.com" || strings.HasSuffix(host, ".taobao.com")) &&
		(strings.Contains(path, "/punish") || strings.Contains(path, "/captcha")):
		kind = "verification_required"
		failure = &MTopResponseError{API: "商品图片上传接口", Kind: MTopErrorRiskVerification, HTTPStatus: response.StatusCode}
	case blocked != "":
		kind = string(blocked)
		failure = &MTopResponseError{API: "商品图片上传接口", Kind: blocked, HTTPStatus: response.StatusCode}
	case html:
		kind = "unexpected_html"
		failure = fmt.Errorf("图片上传返回 HTML 网页（HTTP %d），请检查闲鱼账号登录状态或稍后重试", response.StatusCode)
	}
	// logger 沿用客户端日志器及其关联字段，独立测试可使用进程默认日志器。
	logger := client.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx, "图片上传响应异常", "log_source", "mtop", "api", "商品图片上传",
		"status", response.StatusCode, "content_type", contentType, "host", host,
		"upstream_request_id", requestID, "reason_code", kind)
	return failure
}
