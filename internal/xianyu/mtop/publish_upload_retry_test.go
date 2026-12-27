package mtop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// timeoutNetError 模拟拨号阶段的 i/o timeout，用于构造与现场一致的传输失败。
type timeoutNetError struct{}

// Error 返回超时错误的稳定文本。
func (timeoutNetError) Error() string { return "i/o timeout" }

// Timeout 声明这是超时错误，供重试判定识别。
func (timeoutNetError) Timeout() bool { return true }

// newDialTimeoutError 构造与 "dial tcp <ip>:443: i/o timeout" 同形的传输错误，并带上失败的拨号地址。
func newDialTimeoutError(ip string) error {
	return &net.OpError{
		Op:   "dial",
		Net:  "tcp",
		Addr: &net.TCPAddr{IP: net.ParseIP(ip), Port: 443},
		Err:  timeoutNetError{},
	}
}

// uploadTransportStub 是可控的上传传输替身：先失败若干次，随后返回成功的上传响应。
type uploadTransportStub struct {
	// failures 是仍然需要模拟失败的请求次数。
	failures int32
	// attempts 记录收到的请求次数。
	attempts int32
	// failErr 是模拟失败时返回的错误。
	failErr error
	// failStatus 非零时改为返回该 HTTP 状态码的业务失败，用于验证业务错误不重试。
	failStatus int
	// bodies 记录每次请求读到的请求体长度，用于确认重试时请求体仍然完整。
	bodies []int
}

// RoundTrip 按剩余失败次数决定返回传输错误、业务错误还是成功响应。
func (stub *uploadTransportStub) RoundTrip(req *http.Request) (*http.Response, error) {
	atomic.AddInt32(&stub.attempts, 1)
	// payload、readErr 是本次请求体及其读取结果，用于确认重试时的请求体没有因上次读取而变空。
	payload, readErr := io.ReadAll(req.Body)
	if readErr != nil {
		return nil, readErr
	}
	stub.bodies = append(stub.bodies, len(payload))
	if atomic.AddInt32(&stub.failures, -1) >= 0 {
		if stub.failStatus != 0 {
			return &http.Response{StatusCode: stub.failStatus, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("boom")), Request: req}, nil
		}
		return nil, stub.failErr
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(`{"object":{"url":"https://cdn/x.jpg","pix":"640x480"}}`)),
		Request:    req,
	}, nil
}

// fastUploadRetryBackoffs 把退避缩短到毫秒级，避免单测真的等待秒级间隔；返回恢复函数供 defer 使用。
func fastUploadRetryBackoffs(t *testing.T) {
	t.Helper()
	// original 保存原退避序列，测试结束后恢复，避免影响其他用例。
	original := uploadRetryBackoffs
	uploadRetryBackoffs = []time.Duration{time.Millisecond, 2 * time.Millisecond}
	t.Cleanup(func() { uploadRetryBackoffs = original })
}

// TestUploadPublishImageRetriesAfterDialTimeout 验证主线拨号超时后立即重试并能成功，且重试时请求体依然完整。
func TestUploadPublishImageRetriesAfterDialTimeout(t *testing.T) {
	fastUploadRetryBackoffs(t)
	// stub 是首次拨号失败、第二次成功上传的传输替身。
	stub := &uploadTransportStub{failures: 1, failErr: newDialTimeoutError("203.119.175.213")}
	// client 注入替身传输，因此不经过账号节流，测试无需等待秒级间隔。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: stub}}
	// img 是一张最小可解码图片，用于确认上传结果解析与尺寸兜底。
	img := PublishImage{Filename: "x.png", ContentType: "image/png", Data: tinyPNG(t)}
	// res、updated、err 是上传结果、Cookie 更新与错误。
	res, updated, err := client.uploadPublishImage(context.Background(), consignCookies, img)
	if err != nil {
		t.Fatalf("重试后应成功: %v", err)
	}
	if res.URL != "https://cdn/x.jpg" || res.Width != 640 || res.Height != 480 {
		t.Fatalf("上传结果异常: %+v", res)
	}
	if updated != consignCookies {
		t.Fatalf("Cookie 不应被改写: %q", updated)
	}
	// calls 是实际发出的请求次数，重试一次时应为 2。
	calls := atomic.LoadInt32(&stub.attempts)
	if calls != 2 {
		t.Fatalf("应重试一次共 2 次请求，实际 %d 次", calls)
	}
	// body、second 是首次与重试请求体长度，两者必须一致且非空。
	body, second := stub.bodies[0], stub.bodies[1]
	if body == 0 || second != body {
		t.Fatalf("重试请求体不完整: %v", stub.bodies)
	}
}

// TestUploadPublishImageStopsAfterRetryLimit 验证连续传输失败时最多尝试 3 次，并保留原有的可展示错误文案。
func TestUploadPublishImageStopsAfterRetryLimit(t *testing.T) {
	fastUploadRetryBackoffs(t)
	// stub 恒返回拨号超时，用于验证重试次数的硬上限。
	stub := &uploadTransportStub{failures: 99, failErr: newDialTimeoutError("203.119.175.213")}
	// client 注入恒失败的替身传输。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: stub}}
	// err 是最终返回的失败原因。
	_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: tinyPNG(t)})
	if err == nil || err.Error() != "上传商品图片失败：网络请求失败或超时" {
		t.Fatalf("错误文案需保持供上游分类识别: %v", err)
	}
	// calls 是实际请求次数，必须等于尝试上限。
	calls := atomic.LoadInt32(&stub.attempts)
	if calls != uploadAttemptsPerImage {
		t.Fatalf("最多尝试 %d 次，实际 %d 次", uploadAttemptsPerImage, calls)
	}
}

// TestUploadPublishImageDoesNotRetryPlatformResponse 验证平台业务错误（如 HTTP 500）不会重试，避免在被拦截时反复请求。
func TestUploadPublishImageDoesNotRetryPlatformResponse(t *testing.T) {
	fastUploadRetryBackoffs(t)
	// stub 返回一次 HTTP 500，用于确认业务错误只请求一次。
	stub := &uploadTransportStub{failures: 1, failStatus: http.StatusInternalServerError}
	// client 注入返回业务错误的替身传输。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: stub}}
	// err 是上传失败原因。
	_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: tinyPNG(t)})
	if err == nil || !strings.Contains(err.Error(), "上传商品图片失败: http=500") {
		t.Fatalf("应保留业务失败文案: %v", err)
	}
	// calls 是实际请求次数，业务错误必须只请求一次。
	calls := atomic.LoadInt32(&stub.attempts)
	if calls != 1 {
		t.Fatalf("业务错误不应重试，实际请求 %d 次", calls)
	}
}

// TestUploadPublishImageStopsOnContextCancel 验证调用方取消时立即返回失败，不做无意义的重试。
func TestUploadPublishImageStopsOnContextCancel(t *testing.T) {
	fastUploadRetryBackoffs(t)
	// stub 返回与取消等价的传输错误，模拟批次取消时的请求失败。
	stub := &uploadTransportStub{failures: 99, failErr: context.Canceled}
	// client 注入返回取消错误的替身传输。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: stub}}
	// err 是上传失败原因。
	_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: tinyPNG(t)})
	if err == nil || err.Error() != "上传商品图片失败：网络请求失败或超时" {
		t.Fatalf("取消类错误应直接失败: %v", err)
	}
	// calls 是实际请求次数，取消类错误不得重试。
	calls := atomic.LoadInt32(&stub.attempts)
	if calls != 1 {
		t.Fatalf("取消类错误不应重试，实际请求 %d 次", calls)
	}
}

// TestIsRetryableUploadTransportError 覆盖瞬时网络错误与确定性失败的重试判定边界。
func TestIsRetryableUploadTransportError(t *testing.T) {
	// cases 列出待判定的错误与期望结果。
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"拨号超时", newDialTimeoutError("203.119.175.213"), true},
		{"连接被重置", fmt.Errorf("read: %w", io.ErrUnexpectedEOF), true},
		{"环境代理建连超时", &net.OpError{Op: "proxyconnect", Net: "tcp", Err: realDialTimeout(t)}, true},
		{"系统连接重置", &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}, true},
		{"Windows 连接中止", &net.OpError{Op: "write", Net: "tcp", Err: os.NewSyscallError("wsasend", syscall.Errno(10053))}, true},
		{"Windows 连接重置", &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("wsarecv", syscall.Errno(10054))}, true},
		{"Windows 连接拒绝", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connectex", syscall.Errno(10061))}, true},
		{"Windows 无路由", &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connectex", syscall.Errno(10051))}, false},
		{"上下文取消", context.Canceled, false},
		{"上下文超时", context.DeadlineExceeded, false},
		{"普通业务错误", errors.New("上传商品图片失败: http=500"), false},
		{"空错误", nil, false},
	}
	// testCase 是当前遍历到的判定用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是实际判定结果，必须与用例期望一致。
			got := isRetryableUploadTransportError(testCase.err)
			if got != testCase.want {
				t.Fatalf("判定结果=%v 期望=%v", got, testCase.want)
			}
		})
	}
}

// realDialTimeout 用已到期的拨号器取得标准库真实的建连超时错误，不产生网络流量。
func realDialTimeout(t *testing.T) error {
	t.Helper()
	// dialer 的超时在建连前就已到期。
	dialer := net.Dialer{Timeout: time.Nanosecond}
	// conn、err 是建连结果；必须失败。
	conn, err := dialer.Dial("tcp", "127.0.0.1:9")
	if err == nil {
		_ = conn.Close()
		t.Fatal("到期的拨号不应成功")
	}
	return err
}

// TestUploadRetriesRealDialTimeout 验证标准库真实的建连超时会重试：该错误同时匹配 context.DeadlineExceeded，不得被当成任务到期。
func TestUploadRetriesRealDialTimeout(t *testing.T) {
	fastUploadRetryBackoffs(t)
	// dialErr 是真实建连超时。
	dialErr := realDialTimeout(t)
	if !errors.Is(dialErr, context.DeadlineExceeded) {
		t.Fatalf("前提不成立，标准库行为已变化: %v", dialErr)
	}
	// stub 首次返回真实建连超时，随后成功。
	stub := &uploadTransportStub{failures: 1, failErr: dialErr}
	// client 注入替身传输。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: stub}}
	// err 是上传失败原因。
	if _, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: tinyPNG(t)}); err != nil || atomic.LoadInt32(&stub.attempts) != 2 {
		t.Fatalf("真实建连超时应重试一次后成功: attempts=%d err=%v", stub.attempts, err)
	}
}

// TestUploadStopsWhenTaskExpires 验证任务自身到期后不再重试，即使错误形式是建连超时。
func TestUploadStopsWhenTaskExpires(t *testing.T) {
	// ctx 是已经到期的任务上下文。
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	// stub 恒返回真实建连超时。
	stub := &uploadTransportStub{failures: 99, failErr: realDialTimeout(t)}
	// client 注入替身传输。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: stub}}
	// err 是上传失败原因，应为任务到期。
	_, _, err := client.uploadPublishImage(ctx, consignCookies, PublishImage{Data: tinyPNG(t)})
	if !errors.Is(err, context.DeadlineExceeded) || atomic.LoadInt32(&stub.attempts) > 1 {
		t.Fatalf("任务到期后不得重试: attempts=%d err=%v", stub.attempts, err)
	}
}

// TestUploadDialTimeoutIsShortened 验证只有上传域名缩短直连建连等待，其他地址沿用拨号器自身的超时。
func TestUploadDialTimeoutIsShortened(t *testing.T) {
	// uploadHost 与实际上传接口保持一致，避免地址变更后缩短等待悄悄失效。
	if uploadURL, err := url.Parse(UploadMediaAPI); err != nil || uploadURL.Host+":443" != uploadHostPort { // uploadURL、err 是上传接口地址及解析错误。
		t.Fatalf("上传接口主机与 %s 不一致: %v", uploadHostPort, err)
	}
	// address、shortened 是拨号目标及是否应缩短等待。
	for address, shortened := range map[string]bool{uploadHostPort: true, gatewayAddress: false, "cdn.example.invalid:443": false} {
		_, _ = dialGateway(context.Background(), "tcp", address, false, func(ctx context.Context, _, target string) (net.Conn, error) {
			// deadline、limited 是拨号上下文的截止时间及是否存在。
			deadline, limited := ctx.Deadline()
			if limited != shortened || target != address || limited && time.Until(deadline) > uploadDialTimeout {
				t.Errorf("%s：限时=%v，应为 %v，目标=%s", address, limited, shortened, target)
			}
			return nil, errors.New("测试不建立连接")
		})
	}
}

// TestUploadRetryBackoff 验证退避序列为 1 秒、3 秒，且超出序列时沿用最后一档。
func TestUploadRetryBackoff(t *testing.T) {
	// first 是首次失败后的退避时长。
	first := uploadRetryBackoff(1)
	if first != time.Second {
		t.Fatalf("首次退避=%v", first)
	}
	// second 是第二次失败后的退避时长。
	second := uploadRetryBackoff(2)
	if second != 3*time.Second {
		t.Fatalf("第二次退避=%v", second)
	}
	// overflow 是超出序列时的退避时长，应沿用最后一档。
	overflow := uploadRetryBackoff(5)
	if overflow != 3*time.Second {
		t.Fatalf("超出序列应沿用最后一档: %v", overflow)
	}
}

// TestDirectTransportKeepsIdleConnections 验证直连传输确实放宽了单主机空闲连接数，保证连续上传复用长连接。
func TestDirectTransportKeepsIdleConnections(t *testing.T) {
	// transport 是进程共享的闲鱼直连传输。
	transport := directGatewayTransport()
	if transport.MaxIdleConnsPerHost < directMaxIdleConnsPerHost {
		t.Fatalf("单主机空闲连接数=%d 期望至少 %d", transport.MaxIdleConnsPerHost, directMaxIdleConnsPerHost)
	}
	if transport.IdleConnTimeout <= 0 {
		t.Fatalf("空闲连接超时必须为正数: %v", transport.IdleConnTimeout)
	}
	if transport.DialContext == nil {
		t.Fatal("直连传输缺少拨号函数")
	}
}
