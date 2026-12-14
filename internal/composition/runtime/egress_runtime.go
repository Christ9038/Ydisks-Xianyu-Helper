package runtime

import (
	"fmt"

	"xianyu-go/internal/adapter"
	"xianyu-go/internal/browser"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/egress"
)

// egressRuntime 汇总账号代理出站层在运行时装配阶段创建的对象。
type egressRuntime struct {
	// registry 是进程级账号代理路由表：所有出站链路都按本地账号 ID 取路由。
	registry *egress.Registry
	// reloader 在启动时和代理变更后把数据库绑定载入路由表；刷新失败时隔离账号并后台重试，由 lifecycle 的 egress 组件启停。
	reloader *adapter.EgressRouteReloader
	// browserEvict 在代理变更后驱逐账号浏览器缓存；禁用浏览器时为空。
	browserEvict func([]string)
}

// newEgressRuntime 创建路由表、安装 MTOP 路由解析器并把代理解析接入浏览器管理器（可为空）。
func newEgressRuntime(store *db.Store, browserManager *browser.Manager) (egressRuntime, error) {
	// registry 是新建的进程级路由表。
	registry := egress.NewRegistry()
	egress.InstallResolver(registry)
	// evict 是浏览器缓存驱逐函数；禁用浏览器时没有缓存可驱逐。
	var evict func([]string)
	if browserManager != nil {
		browserManager.UseAccountProxies(registry)
		evict = browserManager.EvictAccounts
	}
	// reloader、err 是路由刷新器及其装配错误。
	reloader, err := adapter.NewEgressRouteReloader(store, registry, nil)
	if err != nil {
		return egressRuntime{}, fmt.Errorf("构造出站路由刷新器失败: %w", err)
	}
	return egressRuntime{registry: registry, reloader: reloader, browserEvict: evict}, nil
}
