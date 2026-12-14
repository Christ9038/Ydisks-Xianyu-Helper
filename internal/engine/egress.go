package engine

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// EgressResolver 为账号提供出站 HTTP 客户端。
//
// 返回的客户端按请求动态解析账号当前的路由：绑定代理则经代理，被隔离则失败，未绑定则直连；
// 因此绑定变化、隔离解除后无需重建运行时即可生效。bound 只报告账号当前是否绑定或被隔离，客户端不为空时即可使用。
// 绑定了代理的账号在代理故障时必须得到网络错误，不能回落直连。实现必须并发安全。
type EgressResolver interface {
	// ClientForAccount 返回账号的出站 HTTP 客户端；timeout 为 0 表示不设整体超时（WebSocket 使用）。
	ClientForAccount(accountID string, timeout time.Duration) (client *http.Client, bound bool)
}

// proxyUnavailableState 是账号绑定代理不可用时展示的运行状态文案。
const proxyUnavailableState = "账号绑定的代理不可用，已暂停连接（不会回落直连），正在等待代理恢复"

// notifyProxyUnavailable 为账号代理故障发送一次专用告警（与离线通知共用去重，连接恢复后复位）。
//
// proxyErr 是出站层返回的 ErrProxyUnavailable 包装错误，其文本只含脱敏代理地址，不含凭证。
func (a *Account) notifyProxyUnavailable(ctx context.Context, proxyErr error) {
	if !a.markOfflineNotified(errString(proxyErr)) {
		return
	}
	a.alertEvent(ctx, EventAccountOffline, AlertLevelWarn, "账号代理不可用，已暂停连接",
		fmt.Sprintf("账号 %s 绑定的 IP 代理无法连接：%s。为避免暴露本机 IP，系统不会回落直连，也不会把它当作登录失效；请检查代理服务，或把账号转到其他代理后重启。恢复后将自动重新上线。", a.CookieID, errString(proxyErr)))
}

// accountEgressClients 返回账号的 WebSocket 客户端（无整体超时）与续期客户端（30 秒超时）；未配置解析器时均为 nil（默认直连）。
func accountEgressClients(resolver EgressResolver, cookieID string) (wsClient, renewClient *http.Client) {
	if resolver == nil {
		return nil, nil
	}
	// 解析器返回动态客户端：未绑定账号走直连传输，绑定或被隔离的账号按当前路由处理。
	wsClient, _ = resolver.ClientForAccount(cookieID, 0)
	renewClient, _ = resolver.ClientForAccount(cookieID, 30*time.Second)
	return wsClient, renewClient
}
