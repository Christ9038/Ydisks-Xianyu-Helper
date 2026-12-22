package server

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xianyu-go/internal/netguard"
)

// TestLoginClientIPTrustedProxy 验证只有可信对端的代理头生效，且客户端伪造的左侧地址不被采用。
func TestLoginClientIPTrustedProxy(t *testing.T) {
	// trusted、err 是可信代理网段。
	trusted, err := netguard.ParseTrustedProxies("10.0.0.0/8, ::1")
	if err != nil {
		t.Fatal(err)
	}
	// tc 是对端、代理头与期望来源。
	for _, tc := range []struct {
		peer, want string
		headers    []string
	}{
		{"203.0.113.9:1", "203.0.113.9", []string{"198.51.100.1"}},
		{"10.0.0.2:1", "198.51.100.1", []string{"198.51.100.1"}},
		{"10.0.0.2:1", "198.51.100.1", []string{"1.1.1.1, 198.51.100.1, 10.0.0.3"}},
		{"10.0.0.2:1", "198.51.100.1", []string{"1.1.1.1", "198.51.100.1"}},
		{"[::1]:1", "198.51.100.1", []string{"::ffff:198.51.100.1"}},
		{"10.0.0.2:1", "10.0.0.2", nil},
		{"10.0.0.2:1", "10.0.0.3", []string{"garbage, 10.0.0.3"}},
		{"not-an-ip", "not-an-ip", []string{"198.51.100.1"}},
	} {
		// request 是模拟登录请求。
		request := httptest.NewRequest("POST", "/", nil)
		request.RemoteAddr = tc.peer
		// header 是当前代理头。
		for _, header := range tc.headers {
			request.Header.Add("X-Forwarded-For", header)
		}
		// got 是识别出的来源。
		if got := loginClientIP(request, trusted); got != tc.want {
			t.Errorf("%s %v: got %s want %s", tc.peer, tc.headers, got, tc.want)
		}
	}
}

// TestLoginSuccessKeepsOtherFailures 验证登录成功只扣除本账号在本 IP 的失败，不能用已知账号重置对其他账号的猜测。
func TestLoginSuccessKeepsOtherFailures(t *testing.T) {
	// limiter 是 IP 上限为 5 的限流器。
	limiter := newLoginFailureLimiter()
	limiter.perIP = 5
	// now 是固定时钟。
	now := time.Unix(1000, 0)
	// victim 是被猜测的不同账号。
	for _, victim := range []string{"a", "b", "c", "d"} {
		limiter.failure("ip", victim, now)
	}
	limiter.failure("other-ip", "mine", now)
	limiter.success("ip", "mine")
	limiter.failure("ip", "mine", now)
	// allowed 证明 IP 累计仍包含其他账号的失败。
	if allowed, _ := limiter.allow("ip", "x", now); allowed {
		t.Fatal("登录成功不应清空其他账号造成的失败")
	}
	limiter.success("ip", "mine")
	// allowed 证明自己输错的次数会被扣除。
	if allowed, _ := limiter.allow("ip", "mine", now); !allowed {
		t.Fatal("本账号的失败应在成功后扣除")
	}
	// later 是 IP 窗口过期后的时刻，旧的组合计数不得带入新窗口。
	later := now.Add(limiter.window)
	limiter.failure("ip", "a", later)
	if limiter.buckets[pairKey("ip", "a")].count != 1 {
		t.Fatal("组合计数应随 IP 窗口过期")
	}
}

// TestLoginLimiterReserveIsAtomic 验证并发预占不超过上限，归还与成功清除都按预占对称处理。
func TestLoginLimiterReserveIsAtomic(t *testing.T) {
	// limiter 是待测限流器。
	limiter := newLoginFailureLimiter()
	// now 是固定时钟。
	now := time.Unix(1000, 0)
	// passed 统计放行次数；group 等待全部并发请求结束。
	var passed atomic.Int64
	// group 由本测试等待，保证 goroutine 全部退出。
	var group sync.WaitGroup
	for range 200 {
		group.Add(1)
		go func() {
			defer group.Done()
			// allowed 是本次预占结果。
			if allowed, _ := limiter.reserve("", "admin", now); allowed {
				passed.Add(1)
			}
		}()
	}
	group.Wait()
	if passed.Load() != loginFailuresPerPrincipal {
		t.Fatalf("并发放行 %d 次", passed.Load())
	}
	limiter.refund("", "admin")
	// allowed 证明归还后恰好可再尝试一次。
	if allowed, _ := limiter.reserve("", "admin", now); !allowed {
		t.Fatal("归还后应放行")
	}
	limiter.success("", "admin")
	limiter.reserve("ip", "admin", now)
	limiter.refund("ip", "admin")
	if len(limiter.buckets) != 0 {
		t.Fatalf("归还后残留计数: %v", limiter.buckets)
	}
}
