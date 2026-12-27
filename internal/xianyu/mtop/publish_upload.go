package mtop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"syscall"
	"time"
)

const (
	// uploadAttemptsPerImage 是单张图片上传的最大尝试次数（含首次发送）。
	// 平台上传域名的连接失败多为链路抖动，有限次重试即可把单次失败率压到 1% 以下，同时给平台请求次数设定硬上限。
	uploadAttemptsPerImage = 3
	// uploadHostPort 是商品图片上传接口的主机与端口；缩短的直连建连等待只对这个目标生效，不影响其他 MTOP 域名。
	uploadHostPort = "stream-upload.goofish.com:443"
	// uploadDialTimeout 是直连上传域名的建连上限。正常建连远低于此值；默认的 30 秒会让几次超时耗尽整件商品的发布时限。
	uploadDialTimeout = 10 * time.Second
	// uploadRoundTripTimeout 是单次上传请求的网络往返截止时间，每轮重试重新计时。
	uploadRoundTripTimeout = 60 * time.Second
)

// Winsock 错误码，仅在 Windows 上出现：连接被本机中止、被对端重置、被拒绝。
const (
	// wsaConnectionAborted 对应 WSAECONNABORTED。
	wsaConnectionAborted = syscall.Errno(10053)
	// wsaConnectionReset 对应 WSAECONNRESET。
	wsaConnectionReset = syscall.Errno(10054)
	// wsaConnectionRefused 对应 WSAECONNREFUSED。
	wsaConnectionRefused = syscall.Errno(10061)
)

// uploadRetryBackoffs 依次给出第 1 次、第 2 次失败后的退避时长。
// 账号级节流还会在每轮真正发送前追加 2 秒以上的间隔，因此实际间隔不低于这里的值；测试可整体替换以缩短等待。
var uploadRetryBackoffs = []time.Duration{time.Second, 3 * time.Second}

// uploadPayload 是已经编码好的 multipart 请求体，可在同一张图片的多次尝试之间原样复用。
type uploadPayload struct {
	// body 是完整的 multipart 请求体字节，重试时按新读取器发送，避免重复编码图片数据。
	body []byte
	// contentType 是带 boundary 的 Content-Type。
	contentType string
	// source 是编码前的原始图片字节，只在平台未返回尺寸时用于本地解码兜底。
	source []byte
}

// uploadTransportError 标记图片上传在连接、TLS 或读写层面失败，与平台业务响应失败区分，决定这次失败是否值得重试。
type uploadTransportError struct {
	// err 是底层传输错误，只用于判定重试，不直接展示给用户。
	err error
}

// Error 返回底层传输错误文本，让日志能看到真实失败原因。
func (failure *uploadTransportError) Error() string { return failure.err.Error() }

// Unwrap 暴露底层错误，便于识别超时、连接重置和上下文取消。
func (failure *uploadTransportError) Unwrap() error { return failure.err }

// uploadPublishImage 上传单张商品图片：连接层失败时按退避重试。
// 重试重新建连：直连由拨号器重新解析域名并依次尝试各地址，走代理时域名仍交给代理解析，本机解析结果（可能是 fake-ip）不会传给代理。
//
// 只有传输层失败才会重试；平台返回的风控、会话失效或业务错误一律原样返回，避免在被拦截时继续请求平台。
func (c *ClientImpl) uploadPublishImage(ctx context.Context, cookiesStr string, img PublishImage) (uploadedImage, string, error) {
	// hc 是单次上传往返使用的 HTTP 客户端；连接池来自进程共享传输，多次尝试共用同一批长连接。
	hc := c.httpClientWithTimeout(uploadRoundTripTimeout)
	// payload 是每张图片只编码一次的请求体。
	payload, err := buildUploadPayload(img)
	if err != nil {
		return uploadedImage{}, cookiesStr, err
	}
	// requestURL 是带固定查询参数的上传地址。
	requestURL := uploadRequestURL()
	// currentCookies 累积平台在每轮尝试中下发的 Cookie 更新，供后续图片和重试复用。
	currentCookies := cookiesStr
	// attempt 是当前尝试序号，从 1 开始，最多 uploadAttemptsPerImage 次。
	for attempt := 1; attempt <= uploadAttemptsPerImage; attempt++ {
		if attempt > 1 {
			// 退避在账号节流之外单独等待，避免瞬时抖动直接变成一次可见的发布失败。
			if waitErr := sleepCtx(ctx, uploadRetryBackoff(attempt-1)); waitErr != nil {
				return uploadedImage{}, currentCookies, waitErr
			}
		}
		// result、updated、callErr 是本轮尝试的上传结果、Cookie 更新和错误。
		result, updated, callErr := c.uploadImageOnce(ctx, hc, requestURL, payload, currentCookies)
		if updated != "" {
			currentCookies = updated
		}
		if callErr == nil {
			return result, currentCookies, nil
		}
		if ctx.Err() != nil {
			return uploadedImage{}, currentCookies, ctx.Err()
		}
		// transportErr 非空表示连接层失败；平台业务响应失败不需要重试。
		var transportErr *uploadTransportError
		if !errors.As(callErr, &transportErr) {
			return uploadedImage{}, currentCookies, callErr
		}
		if attempt == uploadAttemptsPerImage || !isRetryableUploadTransportError(transportErr) {
			return uploadedImage{}, currentCookies, errors.New("上传商品图片失败：网络请求失败或超时")
		}
	}
	// 循环次数固定且最后一次尝试必然返回，这里只为满足编译器的返回值要求。
	return uploadedImage{}, currentCookies, errors.New("上传商品图片失败：网络请求失败或超时")
}

// uploadImageOnce 发送一次上传请求并解析平台返回的图片地址；连接层失败以 uploadTransportError 返回，供调用方决定是否重试。
func (c *ClientImpl) uploadImageOnce(ctx context.Context, hc *http.Client, requestURL string, payload uploadPayload, cookiesStr string) (uploadedImage, string, error) {
	// req、err 是本轮上传请求及其构造错误。
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL, bytes.NewReader(payload.body))
	if err != nil {
		return uploadedImage{}, cookiesStr, err
	}
	// requestCookies 是本轮请求要携带的平台 Cookie。
	_, requestCookies := mtopRequestCookies(ctx, cookiesStr, "https://www.goofish.com/", requestURL)
	req.Header.Set("content-type", payload.contentType)
	setBrowserHeaders(req, requestCookies)
	req.Header.Set("accept", "*/*")
	// resp、err 是平台响应与传输错误。
	resp, err := hc.Do(req)
	if err != nil {
		return uploadedImage{}, cookiesStr, &uploadTransportError{err: err}
	}
	defer resp.Body.Close()
	// updated 是本轮响应合并后的 Cookie；平台未改动时与入参一致。
	updated := absorbMTopResponseCookies(ctx, cookiesStr, resp)
	// raw、err 是响应正文及其读取错误。
	raw, err := readMTopBody(resp)
	if err != nil {
		return uploadedImage{}, updated, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return uploadedImage{}, updated, c.uploadResponseFailure(ctx, resp, raw, fmt.Sprintf("上传商品图片失败: http=%d", resp.StatusCode))
	}
	// decoded 是解析后的上传响应。
	var decoded map[string]any
	if // err 是响应解析失败原因。
	err := json.Unmarshal(raw, &decoded); err != nil {
		return uploadedImage{}, updated, c.uploadResponseFailure(ctx, resp, raw, "解析图片上传响应失败")
	}
	// 平台拦截响应的 data.url 是验证页而不是图片，必须先看 ret 再取图片地址。
	if platformBlockKind(retFromDecoded(decoded)) != "" {
		return uploadedImage{}, updated, c.uploadResponseFailure(ctx, resp, raw, "图片上传被平台拒绝")
	}
	// obj 是响应里承载图片元数据的对象。
	obj := mapFromAny(decoded["object"])
	if obj == nil {
		obj = mapFromAny(decoded["data"])
	}
	// imageURL 是平台返回的图片地址。
	imageURL := mtopString(obj["url"])
	if imageURL == "" {
		imageURL = mtopString(decoded["url"])
	}
	if imageURL == "" {
		return uploadedImage{}, updated, c.uploadResponseFailure(ctx, resp, raw, "图片上传响应缺少 url")
	}
	// width、height 是平台给出的像素尺寸；缺失时退回本地解码或默认值。
	width, height := parsePix(mtopString(obj["pix"]))
	if width == 0 || height == 0 {
		// cfg、decodeErr 是本地解码得到的图像尺寸和解码结果。
		cfg, _, decodeErr := image.DecodeConfig(bytes.NewReader(payload.source))
		if decodeErr == nil {
			width, height = cfg.Width, cfg.Height
		}
	}
	if width == 0 {
		width = 800
	}
	if height == 0 {
		height = 800
	}
	return uploadedImage{URL: imageURL, Width: width, Height: height}, updated, nil
}

// buildUploadPayload 把图片编码成上传接口要求的 multipart 请求体，并补齐默认文件名与媒体类型。
func buildUploadPayload(img PublishImage) (uploadPayload, error) {
	// contentType 是本次上传声明的媒体类型。
	contentType := img.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	// filename 是分片里的文件名，只保留基本名避免路径泄露。
	filename := img.Filename
	if filename == "" {
		filename = "image"
	}
	// body 是 multipart 请求体的编码缓冲。
	var body bytes.Buffer
	// writer 是写入 file 分片的编码器。
	writer := multipart.NewWriter(&body)
	// header 是 file 分片的元数据头。
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf("form-data; name=\"file\"; filename=\"%s\"", escapeMultipartFilename(filepath.Base(filename))))
	header.Set("Content-Type", contentType)
	// part、err 是写图片数据的分片及写入错误。
	part, err := writer.CreatePart(header)
	if err != nil {
		return uploadPayload{}, err
	}
	if // err 是写入图片字节的结果。
	_, err := part.Write(img.Data); err != nil {
		return uploadPayload{}, err
	}
	if // err 是关闭 multipart 编码器写入结束分隔符的结果。
	err := writer.Close(); err != nil {
		return uploadPayload{}, err
	}
	return uploadPayload{body: body.Bytes(), contentType: writer.FormDataContentType(), source: img.Data}, nil
}

// uploadRequestURL 返回带固定查询参数的上传接口地址。
func uploadRequestURL() string {
	// parsed 是上传接口的基础地址。
	parsed, _ := url.Parse(UploadMediaAPI)
	// query 是接口要求的固定查询参数。
	query := parsed.Query()
	query.Set("floderId", "0")
	query.Set("appkey", "xy_chat")
	query.Set("_input_charset", "utf-8")
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// uploadRetryBackoff 返回第 attempt 次失败后（attempt 从 1 开始）的退避时长；超出序列时沿用最后一档。
func uploadRetryBackoff(attempt int) time.Duration {
	if attempt <= 0 {
		return 0
	}
	if attempt > len(uploadRetryBackoffs) {
		return uploadRetryBackoffs[len(uploadRetryBackoffs)-1]
	}
	return uploadRetryBackoffs[attempt-1]
}

// isRetryableUploadTransportError 判断传输失败是否值得立即重试。
//
// 只放行网络超时、连接被重置、连接被对端关闭和连接被拒绝这类瞬时故障；上下文取消、代理认证失败等确定性失败重试也不会成功。
// 建连超时必须先于上下文判断：Go 的拨号超时同时满足 errors.Is(err, context.DeadlineExceeded)，否则会被误当成任务到期而不重试；
// 任务本身到期或取消由调用方检查自己的 ctx 处理。
func isRetryableUploadTransportError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	// dialErr 是建连阶段的网络错误；经 HTTPS_PROXY 环境代理出站时，标准库把拨号错误包成 proxyconnect。
	var dialErr *net.OpError
	if errors.As(err, &dialErr) && (dialErr.Op == "dial" || dialErr.Op == "proxyconnect") && dialErr.Timeout() {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	// errno 是系统错误码。Windows 套接字返回 Winsock 错误码，syscall 的同名常量在 Windows 上不等于这些值；其他系统不使用这些数值。
	var errno syscall.Errno
	if errors.As(err, &errno) && (errno == wsaConnectionAborted || errno == wsaConnectionReset || errno == wsaConnectionRefused) {
		return true
	}
	// netErr 是被并发的网络超时标记，例如拨号阶段的 i/o timeout；连接被拒绝等非超时错误已在上方按 errno 单独放行。
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
