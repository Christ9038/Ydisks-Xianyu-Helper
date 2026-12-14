package egress

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// accountRoute 是单个账号的出站决定：可用端点或隔离原因。
type accountRoute struct {
	// endpoint 是账号绑定的代理；blocked 非空时无意义。
	endpoint Endpoint
	// blocked 是隔离原因类别；非空时该账号全部出站失败。
	blocked string
}

// Registry 是账号到代理端点的进程内路由表，并持有端点对应的 Transport 缓存和本地中继。
//
// 并发：mu 保护全部可变字段。锁内只做 map 与指针操作；Transport 关闭空闲连接、中继 Close（会等待 goroutine）
// 都在锁外执行，因此持锁期间不会发生网络 I/O。Replace、Block 与读取方法可并发调用。
type Registry struct {
	// ctx 是中继的生命周期来源，Close 时取消。
	ctx context.Context
	// cancel 取消 ctx。
	cancel context.CancelFunc
	// pool 缓存各端点的 Transport，自带锁。
	pool *Pool
	// mu 保护 accounts、relays 与 closed。
	mu sync.RWMutex
	// accounts 以本地账号 ID 为键；不在表内的账号直连。
	accounts map[string]accountRoute
	// relays 以端点指纹为键，保存已懒启动的本地中继。
	relays map[string]*relay
	// closed 标记注册表已关闭。
	closed bool
}

// NewRegistry 创建空路由表；调用方负责在进程退出时 Close。
func NewRegistry() *Registry {
	// ctx、cancel 是中继的共同父 Context。
	ctx, cancel := context.WithCancel(context.Background())
	return &Registry{ctx: ctx, cancel: cancel, pool: NewPool(), accounts: map[string]accountRoute{}, relays: map[string]*relay{}}
}

// Replace 以 routes 整体替换路由表，并释放不再被引用的 Transport 与本地中继。
//
// Blocked 非空或端点非法的路由会成为隔离项：该账号出站失败，不会被当作未绑定。关闭后调用为空操作。
func (r *Registry) Replace(routes []Route) {
	// accounts、keep 是新路由表及仍在使用的端点指纹集合。
	accounts := make(map[string]accountRoute, len(routes))
	// keep 保存仍被引用的端点指纹。
	keep := make(map[string]struct{}, len(routes))
	// route 是遍历 routes 时的当前元素，只在本次循环体内使用。
	for _, route := range routes {
		if route.AccountID == "" {
			continue
		}
		if route.Blocked != "" {
			accounts[route.AccountID] = accountRoute{blocked: route.Blocked}
			continue
		}
		if route.Endpoint.Validate() != nil {
			accounts[route.AccountID] = accountRoute{blocked: "代理参数无效"}
			continue
		}
		accounts[route.AccountID] = accountRoute{endpoint: route.Endpoint}
		keep[route.Endpoint.Fingerprint()] = struct{}{}
	}
	// stale 收集不再使用的中继，锁外关闭。
	var stale []*relay
	r.mu.Lock()
	if r.closed {
		// 关闭后不再接受新的路由，避免迟到的刷新重新创建连接。
		r.mu.Unlock()
		return
	}
	r.accounts = accounts
	// key、rel 是遍历 r.relays 时的当前元素，只在本次循环体内使用。
	for key, rel := range r.relays {
		// ok 表示该中继是否仍被路由表引用；不再引用的中继会被收集并在锁外关闭。
		if _, ok := keep[key]; !ok {
			stale = append(stale, rel)
			delete(r.relays, key)
		}
	}
	r.mu.Unlock()
	r.pool.Retain(keep)
	// rel 是遍历 stale 时的当前元素，只在本次循环体内使用。
	for _, rel := range stale {
		rel.Close()
	}
}

// Block 立即隔离指定账号（纯内存操作）：其后的全部出站失败，直到下一次成功的 Replace 重新给出路由。
func (r *Registry) Block(accountIDs []string, reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	// id 是遍历 accountIDs 时的当前元素。
	for _, id := range accountIDs {
		if id != "" {
			r.accounts[id] = accountRoute{blocked: reason}
		}
	}
}

// lookup 返回账号的路由项；ok 为 false 表示直连。
func (r *Registry) lookup(accountID string) (accountRoute, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	// route、ok 是账号的路由项及其是否存在。
	route, ok := r.accounts[accountID]
	return route, ok
}

// EndpointForAccount 返回账号绑定的可用代理；未绑定或被隔离返回 false。
func (r *Registry) EndpointForAccount(accountID string) (Endpoint, bool) {
	// route、ok 是账号路由项及其是否存在。
	route, ok := r.lookup(accountID)
	return route.endpoint, ok && route.blocked == ""
}

// AnyBound 报告是否存在任何绑定或隔离的账号。
func (r *Registry) AnyBound() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.accounts) > 0
}

// TransportForAccount 实现 TransportResolver：已绑定返回代理 Transport，被隔离或已关闭返回错误，未绑定返回 (nil,false,nil)。
func (r *Registry) TransportForAccount(accountID string) (http.RoundTripper, bool, error) {
	r.mu.RLock()
	// closed 是注册表是否已关闭。
	closed := r.closed
	r.mu.RUnlock()
	if closed {
		return nil, false, blockedError("出站路由已关闭")
	}
	// route、ok 是账号路由项及其是否存在。
	route, ok := r.lookup(accountID)
	if !ok {
		return nil, false, nil
	}
	if route.blocked != "" {
		return nil, false, blockedError(route.blocked)
	}
	return r.pool.Transport(route.endpoint), true, nil
}

// accountTransport 是固定账号的动态传输：每次请求按当前路由表选择代理、拒绝或直连，不缓存解析结果。
type accountTransport struct {
	// registry 是路由表。
	registry *Registry
	// accountID 是固定的账号。
	accountID string
	// direct 是账号未绑定代理时的直连传输。
	direct http.RoundTripper
}

// RoundTrip 按当前路由决定转发请求。
func (t accountTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// transport、bound、err 是该账号当前的路由决定。
	transport, bound, err := t.registry.TransportForAccount(t.accountID)
	if err != nil {
		return nil, err
	}
	if bound {
		return transport.RoundTrip(req)
	}
	return t.direct.RoundTrip(req)
}

// ClientForAccount 返回固定账号的动态 HTTP 客户端（永不为 nil）；bound 报告账号当前是否绑定或被隔离。
//
// 客户端每次请求都查最新路由，所以账号绑定变化或隔离解除后无需重建；timeout 为 0 表示不设整体超时。
func (r *Registry) ClientForAccount(accountID string, timeout time.Duration) (client *http.Client, bound bool) {
	_, bound = r.lookup(accountID)
	return &http.Client{Timeout: timeout, Transport: accountTransport{registry: r, accountID: accountID, direct: http.DefaultTransport}}, bound
}

// ClientForEndpoint 返回任意端点的一次性代理 HTTP 客户端（扫码会话、连通性测试使用），用完应调用 CloseIdleConnections。
func (r *Registry) ClientForEndpoint(ep Endpoint, timeout time.Duration) *http.Client {
	return NewEphemeralClient(ep, timeout)
}

// RelayAddrForEndpoint 返回端点对应的本地无认证中继地址（host:port），首次调用时懒启动。
func (r *Registry) RelayAddrForEndpoint(ep Endpoint) (string, error) {
	// key 是端点指纹，相同参数的账号共用一个中继。
	key := ep.Fingerprint()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "", errRelayClosed
	}
	// existing、ok 是该端点已启动的本地中继及其是否存在；存在则复用，相同参数的账号共用一个中继。
	if existing, ok := r.relays[key]; ok {
		return existing.addr(), nil
	}
	// rel、err 是新启动的中继；启动只是本地监听，不涉及外部 I/O，可持锁完成。
	rel, err := startRelay(r.ctx, ep)
	if err != nil {
		return "", err
	}
	r.relays[key] = rel
	return rel.addr(), nil
}

// RelayAddrForAccount 返回账号浏览器应使用的本地中继地址；未绑定时 ok 为 false。
func (r *Registry) RelayAddrForAccount(accountID string) (addr string, ok bool, err error) {
	r.mu.RLock()
	// closed 表示注册表是否已关闭；关闭后不得把账号当作直连。
	closed := r.closed
	r.mu.RUnlock()
	if closed {
		return "", true, blockedError("出站路由已关闭")
	}
	// route、found 是账号路由项及其是否存在。
	route, found := r.lookup(accountID)
	if !found {
		return "", false, nil
	}
	if route.blocked != "" {
		return "", true, blockedError(route.blocked)
	}
	// ep 是被测代理端点。
	ep := route.endpoint
	addr, err = r.RelayAddrForEndpoint(ep)
	return addr, err == nil, err
}

// Close 关闭全部中继与空闲连接；幂等。关闭后路由表被清空，不会再创建中继。
func (r *Registry) Close() {
	r.mu.Lock()
	r.closed = true
	// relays 是待关闭的中继快照。
	relays := make([]*relay, 0, len(r.relays))
	// rel 是遍历 r.relays 时的当前元素，只在本次循环体内使用。
	for _, rel := range r.relays {
		relays = append(relays, rel)
	}
	r.relays = map[string]*relay{}
	r.accounts = map[string]accountRoute{}
	r.mu.Unlock()
	r.cancel()
	r.pool.Retain(nil)
	// rel 是遍历 relays 时的当前元素，只在本次循环体内使用。
	for _, rel := range relays {
		rel.Close()
	}
}
