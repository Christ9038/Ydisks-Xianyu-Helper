//go:build graytest

package mtop

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/egress"
)

// grayDialTimeout 是真实域名采样中单次拨号与 TLS 握手的超时上限。
const grayDialTimeout = 10 * time.Second

// grayEnvSamples 读取真实域名采样次数；未设置或非法时返回 0，表示跳过真实域名采样。
func grayEnvSamples() int {
	// raw 是环境变量原文。
	raw := strings.TrimSpace(os.Getenv("GRAY_REAL_SAMPLES"))
	if raw == "" {
		return 0
	}
	// value、err 是解析结果与错误。
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return 0
	}
	return value
}

// grayHandshakeOnce 对真实上传域名执行一次 TCP 拨号加 TLS 握手（不发送任何 HTTP 请求），返回耗时与错误。
func grayHandshakeOnce() (time.Duration, error) {
	// started 是本次采样的起始时刻，用于统计耗时。
	started := time.Now()
	// dialer 与生产直连一致：带超时的 TCP 拨号。
	dialer := &net.Dialer{Timeout: grayDialTimeout}
	// raw、err 是到上传域名的 TCP 连接与拨号错误。
	raw, err := dialer.Dial("tcp", uploadHostPort)
	if err != nil {
		return time.Since(started), err
	}
	defer raw.Close()
	// 握手阶段同样受超时约束，避免对端不回包时挂住采样。
	_ = raw.SetDeadline(time.Now().Add(grayDialTimeout))
	// conn 是带 SNI 的 TLS 客户端连接，握手完成即证明证书链与链路可用。
	conn := tls.Client(raw, &tls.Config{ServerName: "stream-upload.goofish.com", MinVersion: tls.VersionTLS12})
	// err 是 TLS 握手失败原因，包含证书、SNI 与超时三类信息。
	if err := conn.Handshake(); err != nil {
		return time.Since(started), err
	}
	return time.Since(started), nil
}

// graySampleResult 汇总一组采样的成功次数、尝试次数分布与失败原因。
type graySampleResult struct {
	// ok 是成功的样本数。
	ok int
	// failed 是失败的样本数。
	failed int
	// attempts 是尝试次数直方图，键为尝试次数，值为样本数。
	attempts map[int]int
	// failures 记录失败原因文本与次数，用于判断失败是否都是超时。
	failures map[string]int
	// total 是所有样本的累计耗时。
	total time.Duration
}

// graySampleSingle 按“旧策略”采样：每个样本只拨号一次、失败即算失败。
func graySampleSingle(samples int) graySampleResult {
	// result 是本组采样的汇总结果。
	result := graySampleResult{attempts: map[int]int{}, failures: map[string]int{}}
	// index 是当前样本序号，仅用于控制采样次数。
	for index := 0; index < samples; index++ {
		// spent、err 是单次拨号加握手的耗时与错误。
		spent, err := grayHandshakeOnce()
		result.total += spent
		result.attempts[1]++
		if err != nil {
			result.failed++
			result.failures[grayFailureText(err)]++
			continue
		}
		result.ok++
	}
	return result
}

// graySampleRetry 按“新策略”采样：每个样本最多 3 次尝试，失败后按 1 秒、3 秒退避再试。
func graySampleRetry(samples int) graySampleResult {
	// result 是本组采样的汇总结果。
	result := graySampleResult{attempts: map[int]int{}, failures: map[string]int{}}
	// index 是当前样本序号，仅用于控制采样次数。
	for index := 0; index < samples; index++ {
		// succeeded 表示本样本是否已有一次尝试成功。
		succeeded := false
		// used 是本样本实际使用的尝试次数。
		used := 0
		// attempt 是本次尝试序号，最多 3 次。
		for attempt := 1; attempt <= uploadAttemptsPerImage; attempt++ {
			used = attempt
			// spent、err 是本次尝试的耗时与错误。
			spent, err := grayHandshakeOnce()
			result.total += spent
			if err == nil {
				succeeded = true
				break
			}
			result.failures[grayFailureText(err)]++
			if attempt == uploadAttemptsPerImage {
				break
			}
			time.Sleep(uploadRetryBackoff(attempt))
		}
		result.attempts[used]++
		if succeeded {
			result.ok++
			continue
		}
		result.failed++
	}
	return result
}

// grayFailureText 把失败原因压成稳定短文本，避免日志里出现完整 URL 或凭证。
func grayFailureText(err error) string {
	// text 是底层错误文本。
	text := err.Error()
	switch {
	case strings.Contains(text, "i/o timeout"):
		return "i/o timeout"
	case strings.Contains(text, "connection refused"):
		return "connection refused"
	case strings.Contains(text, "connection reset"):
		return "connection reset"
	case strings.Contains(text, "certificate"):
		return "certificate error"
	case strings.Contains(text, "no such host"):
		return "dns error"
	default:
		return "other"
	}
}

// grayLogResult 输出一组采样的可读汇总，便于从容器日志直接取数。
func grayLogResult(t *testing.T, name string, result graySampleResult) {
	t.Helper()
	// samples 是本组样本总数。
	samples := result.ok + result.failed
	// rate 是本组按样本计算的成功率（百分比）。
	rate := 0.0
	if samples > 0 {
		rate = float64(result.ok) * 100 / float64(samples)
	}
	// avg 是每次网络尝试的平均耗时。
	avg := time.Duration(0)
	// attempts 是本组采样累计的网络尝试次数，用于把总耗时折算成单次耗时。
	attempts := grayAttemptTotal(result)
	if attempts > 0 {
		avg = result.total / time.Duration(attempts)
	}
	t.Logf("[灰度] %s：样本=%d 成功=%d 失败=%d 成功率=%.1f%% 网络尝试总数=%d 平均单次耗时=%v",
		name, samples, result.ok, result.failed, rate, grayAttemptTotal(result), avg.Round(time.Millisecond))
	// used、count 是尝试次数直方图的一项。
	for used, count := range result.attempts {
		t.Logf("[灰度] %s：尝试 %d 次的样本=%d", name, used, count)
	}
	// reason、count 是失败原因分布的一项。
	for reason, count := range result.failures {
		t.Logf("[灰度] %s：失败原因 %s=%d", name, reason, count)
	}
}

// grayAttemptTotal 返回尝试次数直方图里的网络尝试总数。
func grayAttemptTotal(result graySampleResult) int {
	// total 是所有样本的尝试次数之和。
	total := 0
	// used、count 是直方图的一项。
	for used, count := range result.attempts {
		total += used * count
	}
	return total
}

// TestGrayRetryRecoversAfterTransientFailure 在容器内验证真实编译产物的短重试：前两次拨号超时后第三次成功，且退避确实生效。
func TestGrayRetryRecoversAfterTransientFailure(t *testing.T) {
	// stub 模拟连续两次拨号超时。
	stub := &uploadTransportStub{failures: 2, failErr: newDialTimeoutError("203.119.175.213")}
	// client 注入替身传输，验证的是编译进二进制的重试循环本身。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: stub}}
	// started 是上传开始时刻，用于校验 1 秒 + 3 秒退避。
	started := time.Now()
	// err 是上传结果错误。
	_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Filename: "x.png", ContentType: "image/png", Data: tinyPNG(t)})
	if err != nil {
		t.Fatalf("[灰度] 连续两次失败后应重试成功: %v", err)
	}
	// calls 是实际请求次数，必须是 3。
	calls := atomic.LoadInt32(&stub.attempts)
	if calls != uploadAttemptsPerImage {
		t.Fatalf("[灰度] 应尝试 %d 次，实际 %d 次", uploadAttemptsPerImage, calls)
	}
	// elapsed 是三次尝试的总耗时，必须覆盖 1 秒与 3 秒退避。
	elapsed := time.Since(started)
	if elapsed < 4*time.Second {
		t.Fatalf("[灰度] 退避未生效，总耗时=%v", elapsed)
	}
	t.Logf("[灰度] 重试恢复通过：尝试=%d 总耗时=%v", calls, elapsed.Round(time.Millisecond))
}

// TestGrayRiskResponseNotRetried 在容器内验证平台拒绝类响应不会重试，避免被风控后继续请求。
func TestGrayRiskResponseNotRetried(t *testing.T) {
	// stub 返回 HTTP 403，代表平台拒绝而不是链路失败。
	stub := &uploadTransportStub{failures: 99, failStatus: http.StatusForbidden}
	// client 注入替身传输。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: stub}}
	// err 是上传失败原因。
	_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: tinyPNG(t)})
	if err == nil {
		t.Fatal("[灰度] 平台拒绝时应返回错误")
	}
	// calls 是实际请求次数，必须只请求一次。
	calls := atomic.LoadInt32(&stub.attempts)
	if calls != 1 {
		t.Fatalf("[灰度] 平台拒绝不应重试，实际请求 %d 次", calls)
	}
	t.Logf("[灰度] 平台拒绝不重试通过：请求=%d 错误=%v", calls, err)
}

// TestGrayConnectionReuseAcrossUploads 在容器内用真实共享传输验证连接复用：连续 5 次同主机请求只应建立 1 条 TCP 连接。
func TestGrayConnectionReuseAcrossUploads(t *testing.T) {
	// conns 统计目标服务接收到的 TCP 连接数。
	var conns int64
	// server 是本地目标服务，替代上传域名以避开真实平台请求。
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"object":{"url":"https://cdn/x.jpg","pix":"640x480"}}`)
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			atomic.AddInt64(&conns, 1)
		}
	}
	server.Start()
	defer server.Close()
	// hint 把上传域名的拨号改到本地服务，Host 与连接池键仍是上传域名。
	hint := strings.TrimPrefix(server.URL, "http://")
	// transport 是生产使用的进程共享直连传输。
	transport := directGatewayTransport()
	// httpClient 复用该传输并保留长连接。
	httpClient := &http.Client{Transport: transport}
	// index 是当前请求序号，5 次同主机请求用于观察连接复用。
	for index := 0; index < 5; index++ {
		// request 是发往上传域名的明文请求，仅用于验证连接复用。
		request, err := http.NewRequestWithContext(egress.WithDialHint(context.Background(), "stream-upload.goofish.com:80", hint), http.MethodGet, "http://stream-upload.goofish.com/api/upload.api", nil)
		if err != nil {
			t.Fatalf("[灰度] 构造请求失败: %v", err)
		}
		// response 是本地目标服务的响应。
		response, err := httpClient.Do(request)
		if err != nil {
			t.Fatalf("[灰度] 请求失败: %v", err)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		response.Body.Close()
	}
	// used 是实际建立的 TCP 连接数，连接复用时必须为 1。
	used := atomic.LoadInt64(&conns)
	t.Logf("[灰度] 连接复用：5 次请求建立 TCP 连接=%d，MaxIdleConnsPerHost=%d", used, transport.MaxIdleConnsPerHost)
	if used != 1 {
		t.Fatalf("[灰度] 未复用连接，建立 %d 条连接", used)
	}
}

// TestGrayRealHostConnectivity 对真实上传域名做只读连通性采样，对比“单次拨号”和“3 次重试”的样本成功率。
// 不发送任何 HTTP 请求，也不上传图片；未设置 GRAY_REAL_SAMPLES 时跳过。
func TestGrayRealHostConnectivity(t *testing.T) {
	// samples 是每个阶段的采样次数。
	samples := grayEnvSamples()
	if samples == 0 {
		t.Skip("[灰度] 未设置 GRAY_REAL_SAMPLES，跳过真实域名采样")
	}
	// dnsGuard 先确认当前容器的 DNS 解析结果，便于判断失败是否来自解析层。
	if addrs, err := net.LookupHost("stream-upload.goofish.com"); err == nil {
		t.Logf("[灰度] 上传域名解析结果=%v", addrs)
	} else {
		t.Logf("[灰度] 上传域名解析失败: %v", err)
	}
	// single 是旧策略（单次拨号、不重试）的采样结果。
	single := graySampleSingle(samples)
	grayLogResult(t, "旧策略 单次拨号", single)
	// retried 是新策略（最多 3 次、1/3 秒退避）的采样结果。
	retried := graySampleRetry(samples)
	grayLogResult(t, "新策略 短重试", retried)
	t.Logf("[灰度] 对照结论：单次成功率=%.1f%% → 重试后样本成功率=%.1f%%", grayRate(single), grayRate(retried))
}

// grayRate 返回一组采样的样本成功率（百分比）。
func grayRate(result graySampleResult) float64 {
	// samples 是本组样本总数。
	samples := result.ok + result.failed
	if samples == 0 {
		return 0
	}
	return float64(result.ok) * 100 / float64(samples)
}

// TestGrayUploadStillFailsFastWithoutCandidates 验证真实域名解析不到候选时仍按系统解析重试，不会误改其他主机。
func TestGrayUploadStillFailsFastWithoutCandidates(t *testing.T) {
	// ctx 用于解析，超时很短以模拟 DNS 不可用。
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	// addrs 是解析结果，只用于确认函数不会 panic 且候选为空时安全返回。
	addrs := resolveUploadIPv4(ctx)
	t.Logf("[灰度] 候选地址数量=%d", len(addrs))
	// dialAddr、ok 是无候选时的选择结果，必须是 ok=false 表示退回系统解析。
	dialAddr, ok := nextUploadDialAddress(addrs, "", 0)
	if ok {
		t.Fatalf("[灰度] 不应凭猜测改拨到 %s", dialAddr)
	}
}
