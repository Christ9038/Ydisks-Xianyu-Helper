package server

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// loginFailureWindow 用于本次流程后续判断的登录FailureWindow
const (
	loginFailureWindow        = 5 * time.Minute
	loginFailuresPerIP        = 30
	loginFailuresPerPrincipal = 10
)

// loginFailureBucket 用于本次流程后续判断的登录FailureBucket
type loginFailureBucket struct {
	count   int
	expires time.Time
}

// loginFailureLimiter 仅记录失败登录。IP 和账号两个维度同时限制，避免攻击者
// 通过轮换账号绕过 IP 限制，或通过轮换 IP 集中爆破单个账号。
// loginFailureLimiter 用于本次流程后续判断的登录FailureLimiter
type loginFailureLimiter struct {
	mu           sync.Mutex
	buckets      map[string]loginFailureBucket
	window       time.Duration
	perIP        int
	perPrincipal int
}

// newLoginFailureLimiter 封装new登录FailureLimiter业务协调。
func newLoginFailureLimiter() *loginFailureLimiter {
	return &loginFailureLimiter{
		buckets:      make(map[string]loginFailureBucket),
		window:       loginFailureWindow,
		perIP:        loginFailuresPerIP,
		perPrincipal: loginFailuresPerPrincipal,
	}
}

// loginClientIP 返回登录限流使用的客户端地址。只有直连对端属于 trusted 时才读取 X-Forwarded-For，
// 并从右向左跳过可信代理取第一个非可信地址；左侧内容可由客户端伪造，不得采用。
func loginClientIP(r *http.Request, trusted []netip.Prefix) string {
	// peer 是 TCP 对端地址文本，可能不含端口。
	peer := r.RemoteAddr
	// host、err 是拆出的对端主机及格式错误。
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		peer = host
	}
	if !trustedProxy(peer, trusted) {
		return peer
	}
	// hops 是全部代理头按出现顺序合并后的地址链。
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	// index 从最靠近本服务的一跳向左移动。
	for index := len(hops) - 1; index >= 0; index-- {
		// addr、err 是当前一跳地址及解析错误；无法解析时停在已确认的上一跳。
		addr, err := netip.ParseAddr(strings.TrimSpace(hops[index]))
		if err != nil {
			return peer
		}
		peer = addr.Unmap().String()
		if !trustedProxy(peer, trusted) {
			return peer
		}
	}
	return peer
}

// trustedProxy 判断地址文本 host 是否属于 trusted 网段；无法解析时视为不可信。
func trustedProxy(host string, trusted []netip.Prefix) bool {
	// addr、err 是解析后的地址及格式错误。
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	// prefix 是当前可信网段。
	for _, prefix := range trusted {
		if prefix.Contains(addr.Unmap().WithZone("")) {
			return true
		}
	}
	return false
}

// loginPrincipal 封装登录Principal业务协调。
func loginPrincipal(username, email string) string {
	if // value 用于本次流程后续判断的值
	value := strings.TrimSpace(username); value != "" {
		return strings.ToLower(value)
	}
	return strings.ToLower(strings.TrimSpace(email))
}

// limiterKeys 返回本次计数涉及的桶；ip 为空表示只按账号限制，不建立任何共享 IP 桶。
func limiterKeys(ip, principal string) []string {
	if ip == "" {
		return []string{"principal:" + principal}
	}
	return []string{"ip:" + ip, "principal:" + principal}
}

// reserve 原子地检查上限并预占一次失败名额，避免并发请求在计数前同时通过；
// 验证成功调用 success 清除，内部故障调用 refund 归还，验证失败则保留。返回是否放行及剩余限制时长。
func (l *loginFailureLimiter) reserve(ip, principal string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// allowed、retry 是当前是否未达上限及剩余限制时长。
	allowed, retry := l.allowedLocked(ip, principal, now)
	if allowed {
		l.countLocked(ip, principal, now)
	}
	return allowed, retry
}

// refund 归还 reserve 为 ip 与 principal 预占的一次名额，用于与密码是否正确无关的失败。
func (l *loginFailureLimiter) refund(ip, principal string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// keys 是预占时计数的全部桶。
	keys := limiterKeys(ip, principal)
	if ip != "" {
		keys = append(keys, pairKey(ip, principal))
	}
	// key 是待归还的桶。
	for _, key := range keys {
		// bucket 是当前计数；归零后删除。
		bucket := l.buckets[key]
		bucket.count--
		if bucket.count <= 0 {
			delete(l.buckets, key)
			continue
		}
		l.buckets[key] = bucket
	}
}

// allowedLocked 判断 ip 与 principal 是否都未达上限；调用方必须持有 l.mu。
func (l *loginFailureLimiter) allowedLocked(ip, principal string, now time.Time) (bool, time.Duration) {
	// retry 用于本次流程后续判断的重试
	var retry time.Duration
	// key 表示当前遍历过程中的key
	for _, key := range limiterKeys(ip, principal) {
		// bucket、ok 用于本次流程后续判断的bucket、ok
		bucket, ok := l.buckets[key]
		if !ok || !now.Before(bucket.expires) {
			continue
		}
		// limit 用于本次流程后续判断的上限
		limit := l.perPrincipal
		if strings.HasPrefix(key, "ip:") {
			limit = l.perIP
		}
		if bucket.count >= limit && bucket.expires.Sub(now) > retry {
			retry = bucket.expires.Sub(now)
		}
	}
	return retry == 0, retry
}

// countLocked 为 ip 与 principal 各记一次失败并清理过期桶；调用方必须持有 l.mu。
func (l *loginFailureLimiter) countLocked(ip, principal string, now time.Time) {
	// key 表示当前遍历过程中的key
	for _, key := range limiterKeys(ip, principal) {
		// bucket 用于本次流程后续判断的bucket
		bucket := l.buckets[key]
		if !now.Before(bucket.expires) {
			bucket = loginFailureBucket{expires: now.Add(l.window)}
		}
		bucket.count++
		l.buckets[key] = bucket
	}
	if ip != "" {
		// pair 记录该账号在该 IP 上的失败次数，随 IP 窗口同时过期；登录成功时只扣除这部分，不抹掉其他账号的失败。
		pair := l.buckets[pairKey(ip, principal)]
		if !now.Before(pair.expires) {
			pair = loginFailureBucket{expires: l.buckets["ip:"+ip].expires}
		}
		pair.count++
		l.buckets[pairKey(ip, principal)] = pair
	}
	if len(l.buckets) > 2048 {
		// key、bucket 表示当前遍历过程中的key、bucket
		for key, bucket := range l.buckets {
			if !now.Before(bucket.expires) {
				delete(l.buckets, key)
			}
		}
	}
}

// pairKey 返回同一 IP 与账号组合的计数键。
func pairKey(ip, principal string) string { return "pair:" + ip + "|" + principal }

// success 在验证成功后清除 principal 的失败计数，并从 ip 计数中只扣除该账号自己的失败；
// 不清空整个 IP，避免用一个已知账号反复登录来重置对其他账号的猜测次数。
func (l *loginFailureLimiter) success(ip, principal string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.buckets, "principal:"+principal)
	// pair 是该账号在本 IP 上的失败次数。
	pair := l.buckets[pairKey(ip, principal)]
	delete(l.buckets, pairKey(ip, principal))
	// bucket、found 是该 IP 的累计失败。
	bucket, found := l.buckets["ip:"+ip]
	if !found {
		return
	}
	bucket.count -= pair.count
	if bucket.count <= 0 {
		delete(l.buckets, "ip:"+ip)
		return
	}
	l.buckets["ip:"+ip] = bucket
}
