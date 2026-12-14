package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"xianyu-go/internal/application/accountproxy"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/egress"
)

// accountProxyProbeURL 是连通性测试访问的中立出口 IP 查询地址；只返回调用方的出口 IP，不涉及闲鱼接口。
// 测试可替换。
var accountProxyProbeURL = "https://api.ipify.org?format=json"

// accountProxyProbeTimeout 是单次连通性探测的总超时。
const accountProxyProbeTimeout = 15 * time.Second

// AccountProxyRepository 把数据库代理仓储转换为应用层 Port。
type AccountProxyRepository struct {
	// store 是仓储聚合入口，仅在适配器内部使用。
	store *db.Store
}

// NewAccountProxyRepository 构造代理数据库适配器。
func NewAccountProxyRepository(store *db.Store) *AccountProxyRepository {
	return &AccountProxyRepository{store: store}
}

// validate 校验适配器已装配。
func (r *AccountProxyRepository) validate() error {
	if r == nil || r.store == nil || r.store.AccountProxies == nil {
		return errors.New("账号代理仓储未初始化")
	}
	return nil
}

// mapAccountProxyError 把数据库错误映射为应用层稳定错误。
func mapAccountProxyError(err error) error {
	switch {
	case errors.Is(err, db.ErrNotFound):
		return accountproxy.ErrNotFound
	case errors.Is(err, db.ErrForbidden):
		return accountproxy.ErrForbidden
	case errors.Is(err, db.ErrAccountProxyInUse):
		return accountproxy.ErrInUse
	case errors.Is(err, db.ErrAccountProxyNameTaken):
		return accountproxy.ErrNameTaken
	default:
		return err
	}
}

// accountProxyModel 把数据库视图转换为应用层模型（不含密码）。
func accountProxyModel(item db.AccountProxy) accountproxy.Proxy {
	return accountproxy.Proxy{
		ID: item.ID, Name: item.Name, Scheme: item.Scheme, Host: item.Host, Port: item.Port, Username: item.Username,
		HasPassword: item.HasPassword, AccountCount: item.AccountCount, AccountIDs: item.AccountIDs, LastCheckAt: item.LastCheckAt,
		LastCheck: accountproxy.CheckResult{OK: item.LastCheckOK, IP: item.LastCheckIP, LatencyMS: item.LastCheckLatencyMS, Error: item.LastCheckError},
	}
}

// accountProxyDBInput 把应用层输入转换为数据库输入。
func accountProxyDBInput(input accountproxy.Input) db.AccountProxyInput {
	return db.AccountProxyInput{UserID: input.UserID, Name: input.Name, Scheme: input.Scheme, Host: input.Host, Port: input.Port, Username: input.Username, Password: input.Password, ClearPassword: input.ClearPassword}
}

// List 返回用户的全部代理。
func (r *AccountProxyRepository) List(ctx context.Context, userID int64) ([]accountproxy.Proxy, error) {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// items 保存 r.store.AccountProxies.List 的返回值；err 保存其失败原因，非空表示 r.store.AccountProxies.List 调用失败。
	items, err := r.store.AccountProxies.List(ctx, userID)
	if err != nil {
		return nil, mapAccountProxyError(err)
	}
	// result 保存 make 的返回值。
	result := make([]accountproxy.Proxy, 0, len(items))
	// item 是遍历 items 时的当前元素，只在本次循环体内使用。
	for _, item := range items {
		result = append(result, accountProxyModel(item))
	}
	return result, nil
}

// Create 新建代理并转入账号。
func (r *AccountProxyRepository) Create(ctx context.Context, input accountproxy.Input, accountIDs []string) (accountproxy.Proxy, error) {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return accountproxy.Proxy{}, err
	}
	// item 保存 r.store.AccountProxies.Create 的返回值；err 保存其失败原因，非空表示 r.store.AccountProxies.Create 调用失败。
	item, err := r.store.AccountProxies.Create(ctx, accountProxyDBInput(input), accountIDs)
	if err != nil {
		return accountproxy.Proxy{}, mapAccountProxyError(err)
	}
	return accountProxyModel(item), nil
}

// Update 更新代理。
func (r *AccountProxyRepository) Update(ctx context.Context, proxyID int64, input accountproxy.Input) (accountproxy.Proxy, error) {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return accountproxy.Proxy{}, err
	}
	// item 保存 r.store.AccountProxies.Update 的返回值；err 保存其失败原因，非空表示 r.store.AccountProxies.Update 调用失败。
	item, err := r.store.AccountProxies.Update(ctx, proxyID, accountProxyDBInput(input))
	if err != nil {
		return accountproxy.Proxy{}, mapAccountProxyError(err)
	}
	return accountProxyModel(item), nil
}

// Delete 删除空代理。
func (r *AccountProxyRepository) Delete(ctx context.Context, userID, proxyID int64) error {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return err
	}
	return mapAccountProxyError(r.store.AccountProxies.Delete(ctx, userID, proxyID))
}

// AssignAccounts 批量绑定账号。
func (r *AccountProxyRepository) AssignAccounts(ctx context.Context, userID int64, accountIDs []string, proxyID *int64) ([]string, error) {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// changed 保存 r.store.AccountProxies.AssignAccounts 的返回值；err 保存其失败原因，非空表示 r.store.AccountProxies.AssignAccounts 调用失败。
	changed, err := r.store.AccountProxies.AssignAccounts(ctx, userID, accountIDs, proxyID)
	return changed, mapAccountProxyError(err)
}

// AccountIDsForProxy 返回绑定在代理上的账号。
func (r *AccountProxyRepository) AccountIDsForProxy(ctx context.Context, userID, proxyID int64) ([]string, error) {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// ids 保存 r.store.AccountProxies.AccountIDsForProxy 的返回值；err 保存其失败原因，非空表示 r.store.AccountProxies.AccountIDsForProxy 调用失败。
	ids, err := r.store.AccountProxies.AccountIDsForProxy(ctx, userID, proxyID)
	return ids, mapAccountProxyError(err)
}

// Endpoint 返回含密码的连接参数，仅用于连通性测试和扫码会话客户端。
func (r *AccountProxyRepository) Endpoint(ctx context.Context, userID, proxyID int64) (accountproxy.Endpoint, error) {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return accountproxy.Endpoint{}, err
	}
	// route 保存 r.store.AccountProxies.Endpoint 的返回值；err 保存其失败原因，非空表示 r.store.AccountProxies.Endpoint 调用失败。
	route, err := r.store.AccountProxies.Endpoint(ctx, userID, proxyID)
	if err != nil {
		return accountproxy.Endpoint{}, mapAccountProxyError(err)
	}
	return accountproxy.Endpoint{Scheme: route.Scheme, Host: route.Host, Port: route.Port, Username: route.Username, Password: route.Password}, nil
}

// RecordCheck 保存测试结果并返回更新后的代理。
func (r *AccountProxyRepository) RecordCheck(ctx context.Context, userID, proxyID int64, check accountproxy.CheckResult) (accountproxy.Proxy, error) {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return accountproxy.Proxy{}, err
	}
	// err 保存其失败原因，非空表示 r.store.AccountProxies.RecordCheck 调用失败。
	if err := r.store.AccountProxies.RecordCheck(ctx, userID, proxyID, db.AccountProxyCheck{OK: check.OK, IP: check.IP, LatencyMS: check.LatencyMS, Error: check.Error}); err != nil {
		return accountproxy.Proxy{}, mapAccountProxyError(err)
	}
	// item 保存 r.store.AccountProxies.Get 的返回值；err 保存其失败原因，非空表示 r.store.AccountProxies.Get 调用失败。
	item, err := r.store.AccountProxies.Get(ctx, userID, proxyID)
	if err != nil {
		return accountproxy.Proxy{}, mapAccountProxyError(err)
	}
	return accountProxyModel(item), nil
}

// ProxyIDForAccount 返回账号绑定的代理（不读取凭证），供账号详情展示。
func (r *AccountProxyRepository) ProxyIDForAccount(ctx context.Context, userID int64, accountID string) (*int64, error) {
	// err 保存其失败原因，非空表示 r.validate 调用失败。
	if err := r.validate(); err != nil {
		return nil, err
	}
	// id 保存 r.store.AccountProxies.ProxyIDForAccount 的返回值；err 保存其失败原因，非空表示 r.store.AccountProxies.ProxyIDForAccount 调用失败。
	id, err := r.store.AccountProxies.ProxyIDForAccount(ctx, userID, accountID)
	return id, mapAccountProxyError(err)
}

// EgressConnectivityChecker 通过代理访问中立出口 IP 查询地址。
type EgressConnectivityChecker struct {
	// registry 提供按端点构造的代理客户端。
	registry *egress.Registry
}

// NewEgressConnectivityChecker 构造连通性探测器。
func NewEgressConnectivityChecker(registry *egress.Registry) *EgressConnectivityChecker {
	return &EgressConnectivityChecker{registry: registry}
}

// Check 通过 endpoint 发起一次 HTTPS GET 并解析出口 IP；失败信息不含凭证。
func (c *EgressConnectivityChecker) Check(ctx context.Context, endpoint accountproxy.Endpoint) accountproxy.CheckResult {
	// ep 是构造出的 egress.Endpoint 值，供后续调用与断言使用。
	ep := egress.Endpoint{Scheme: endpoint.Scheme, Host: endpoint.Host, Port: endpoint.Port, Username: endpoint.Username, Password: endpoint.Password}
	// err 保存其失败原因，非空表示 ep.Validate 调用失败。
	if err := ep.Validate(); err != nil {
		return accountproxy.CheckResult{Error: "代理参数无效"}
	}
	// cancel、probeCtx 保存 context.WithTimeout 的返回值。
	probeCtx, cancel := context.WithTimeout(ctx, accountProxyProbeTimeout)
	defer cancel()
	// req 保存 http.NewRequestWithContext 的返回值；err 保存其失败原因，非空表示 http.NewRequestWithContext 调用失败。
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, accountProxyProbeURL, nil)
	if err != nil {
		return accountproxy.CheckResult{Error: "构造探测请求失败"}
	}
	// started 保存 time.Now 的返回值。
	started := time.Now()
	// resp 保存 c.registry.ClientForEndpoint 的返回值；err 保存其失败原因，非空表示 c.registry.ClientForEndpoint 调用失败。
	probeClient := c.registry.ClientForEndpoint(ep, accountProxyProbeTimeout)
	// 一次性客户端用完立即释放空闲连接，不残留到下一次路由刷新。
	defer probeClient.CloseIdleConnections()
	// err 保存本语句调用的失败原因，非空时走失败路径（测试中用于断言）。 resp 是 HTTP 响应，使用后必须关闭 Body。
	resp, err := probeClient.Do(req)
	if err != nil {
		return accountproxy.CheckResult{Error: sanitizeProbeError(err)}
	}
	defer resp.Body.Close()
	// body 保存 io.ReadAll 的返回值。
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	// latency 保存 int 的返回值。
	latency := int(time.Since(started) / time.Millisecond)
	if resp.StatusCode != http.StatusOK {
		return accountproxy.CheckResult{LatencyMS: latency, Error: fmt.Sprintf("出口 IP 查询返回 HTTP %d", resp.StatusCode)}
	}
	// payload 解析 {"ip":"x.x.x.x"}；兼容纯文本 IP。
	var payload struct {
		IP string `json:"ip"`
	}
	// ip 保存 strings.TrimSpace 的返回值。
	ip := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &payload) == nil && payload.IP != "" {
		ip = payload.IP
	}
	if ip == "" || len(ip) > 64 {
		return accountproxy.CheckResult{LatencyMS: latency, Error: "未能解析出口 IP"}
	}
	return accountproxy.CheckResult{OK: true, IP: ip, LatencyMS: latency}
}

// sanitizeProbeError 把探测错误归类为固定文本：不回传底层错误原文，避免连通性测试被用作内网端口探测，也不落库任何主机细节。
func sanitizeProbeError(err error) string {
	// proxyErr 是出站层的代理错误；Stage 说明失败发生的阶段。
	var proxyErr *egress.ProxyError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "连接超时"
	case strings.Contains(err.Error(), "代理地址不被允许"):
		return "代理地址不被允许"
	case errors.As(err, &proxyErr):
		switch proxyErr.Stage {
		case "connect-auth", "socks5-auth":
			return "代理认证失败"
		case "dial":
			return "无法连接代理"
		default:
			return "代理握手失败"
		}
	default:
		return "出口 IP 查询失败"
	}
}

// browserAccountEvictor 把浏览器管理器适配为 accountproxy.BrowserEvictor；管理器为空（禁用浏览器）时是空操作。
type browserAccountEvictor struct {
	// evict 是浏览器管理器的驱逐函数，可为空。
	evict func([]string)
}

// NewBrowserAccountEvictor 构造浏览器驱逐适配器；evict 为空表示无浏览器。
func NewBrowserAccountEvictor(evict func([]string)) accountproxy.BrowserEvictor {
	return browserAccountEvictor{evict: evict}
}

// EvictAccounts 转发驱逐请求。
func (e browserAccountEvictor) EvictAccounts(accountIDs []string) {
	if e.evict != nil {
		e.evict(accountIDs)
	}
}
