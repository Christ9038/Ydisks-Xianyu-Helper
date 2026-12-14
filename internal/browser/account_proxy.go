package browser

import (
	"fmt"
	"strings"
)

// AccountProxyResolver 解析账号绑定代理的本地中继地址。
//
// 中继是绑定 127.0.0.1 的无认证 HTTP CONNECT 入口，代理凭证只存在于中继进程内，
// 因此浏览器启动参数里永远不会出现代理密码，带认证的 SOCKS5 也能被 Chromium 使用。
type AccountProxyResolver interface {
	// RelayAddrForAccount 返回账号浏览器应使用的中继地址（host:port）；ok 为 false 表示账号直连。
	// 账号已绑定代理但中继无法启动时必须返回错误，调用方不得改为直连。
	RelayAddrForAccount(accountID string) (addr string, ok bool, err error)
}

// accountProxyHolder 包装解析器接口，便于放入 atomic.Pointer。
type accountProxyHolder struct {
	// resolver 是已安装的账号代理解析器。
	resolver AccountProxyResolver
}

// UseAccountProxies 在管理器对外使用前安装账号代理解析器；传 nil 表示全部直连。
//
// 这是可选运行时配置而非必需依赖：未安装时行为与升级前完全一致。组合根只在启动阶段调用一次。
func (m *Manager) UseAccountProxies(resolver AccountProxyResolver) {
	if resolver == nil {
		m.accountProxies.Store(nil)
		return
	}
	m.accountProxies.Store(&accountProxyHolder{resolver: resolver})
}

// launchArgsFor 返回账号浏览器的 Chromium 启动参数：账号绑定了代理时，用其本地中继覆盖环境代理；
// 未绑定时与 chromiumLaunchArgs 完全相同。
//
// 账号绑定了代理却无法取得中继时返回错误，调用方必须放弃启动而不是直连。
func (m *Manager) launchArgsFor(cookieID string) ([]string, error) {
	// args 保存 chromiumLaunchArgs 的返回值。
	args := chromiumLaunchArgs()
	// relay 保存 m.accountProxyServer 的返回值；err 保存其失败原因，非空表示 m.accountProxyServer 调用失败。
	relay, err := m.accountProxyServer(cookieID)
	if err != nil || relay == "" {
		return args, err
	}
	return withProxyServer(args, relay), nil
}

// accountProxyServer 返回账号浏览器的 --proxy-server 取值（http://127.0.0.1:端口）；未绑定代理时返回空串。
func (m *Manager) accountProxyServer(cookieID string) (string, error) {
	// holder 是当前安装的解析器快照，未安装表示全部直连。
	holder := m.accountProxies.Load()
	if holder == nil || cookieID == "" {
		return "", nil
	}
	// addr、ok、err 是中继地址、是否绑定代理与启动错误。
	addr, ok, err := holder.resolver.RelayAddrForAccount(cookieID)
	if err != nil {
		return "", fmt.Errorf("账号代理中继不可用: %w", err)
	}
	if !ok {
		return "", nil
	}
	return "http://" + addr, nil
}

// withProxyServer 返回把 --proxy-server 设置为 server 的参数副本：先移除已有的同名参数，再追加；
// 若参数末尾是位置参数（如 about:blank）则保持其在最后。
func withProxyServer(args []string, server string) []string {
	// result 是过滤掉旧 --proxy-server 之后的参数副本。
	result := make([]string, 0, len(args)+1)
	// arg 是遍历 args 时的当前元素，只在本次循环体内使用。
	for _, arg := range args {
		if !strings.HasPrefix(arg, "--proxy-server=") {
			result = append(result, arg)
		}
	}
	// flag 是账号代理参数。
	flag := "--proxy-server=" + server
	// n 保存 len 的返回值。
	if n := len(result); n > 0 && !strings.HasPrefix(result[n-1], "-") {
		return append(result[:n-1], flag, result[n-1])
	}
	return append(result, flag)
}

// EvictAccounts 强制关闭并移除这些账号的缓存浏览器，使下一次浏览器操作按新的代理绑定重新启动。
//
// 与空闲淘汰不同，它不会因为条目仍有租约而跳过：旧条目继续使用旧代理会让账号暴露错误的出口 IP。
// 持久化 Profile 的续期上下文是一次性的，不在池内，无需处理。
func (m *Manager) EvictAccounts(accountIDs []string) {
	// stale 收集被移出池的条目，锁外关闭浏览器。
	var stale []*poolEntry
	m.mu.Lock()
	// id 是遍历 accountIDs 时的当前元素，只在本次循环体内使用。
	for _, id := range accountIDs {
		// entry、ok 是连接池中该账号的缓存条目及是否存在；不存在的账号无需驱逐。
		if entry, ok := m.pool[id]; ok {
			delete(m.pool, id)
			stale = append(stale, entry)
		}
	}
	m.mu.Unlock()
	// entry 是遍历 stale 时的当前元素，只在本次循环体内使用。
	for _, entry := range stale {
		closeEntry(entry, m.logger)
	}
}
