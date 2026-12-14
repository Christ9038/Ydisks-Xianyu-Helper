package composition

import (
	"fmt"

	"xianyu-go/internal/adapter"
	accountapp "xianyu-go/internal/application/account"
	"xianyu-go/internal/application/accountproxy"
)

// buildAccountProxyService 装配账号级 IP 代理用例；依赖中没有出站路由表（仅测试）时返回 nil。
//
// 变更生效顺序由服务固定为：写库 → 刷新路由 → 驱逐浏览器 → 经账号设置服务的转换锁重启受影响账号。
func buildAccountProxyService(dependencies Dependencies, settings *accountapp.SettingsService) (*accountproxy.Service, error) {
	if dependencies.Egress == nil {
		return nil, nil
	}
	// reloader 把数据库绑定整体刷新到进程内路由表；生产路径注入进程唯一实例，保证串行化与重试 worker 只有一份。
	reloader := dependencies.EgressReloader
	if reloader == nil {
		// reloaderErr 保存测试路径临时构造刷新器的错误。
		var reloaderErr error
		reloader, reloaderErr = dependencies.AccountDependencies.NewEgressRouteReloader(dependencies.Egress)
		if reloaderErr != nil {
			return nil, fmt.Errorf("构造出站路由刷新器失败: %w", reloaderErr)
		}
	}
	// service、err 是账号代理应用服务及其装配错误。
	service, err := accountproxy.NewService(
		dependencies.AccountDependencies.NewAccountProxyRepository(), reloader,
		adapter.NewBrowserAccountEvictor(dependencies.BrowserEvict), settings,
		adapter.NewEgressConnectivityChecker(dependencies.Egress),
	)
	if err != nil {
		return nil, fmt.Errorf("构造账号代理服务失败: %w", err)
	}
	return service, nil
}

// buildQRLoginApplication 装配扫码成功凭证持久化服务；存在账号代理服务时挂接代理绑定端口，
// 使代理标签页发起的扫码在运行时启动前完成绑定，绑定失败则不启动账号。
func buildQRLoginApplication(dependencies Dependencies, lifecycle accountapp.QRLoginLifecycle, proxies *accountproxy.Service) (*accountapp.QRLoginService, error) {
	// service、err 是扫码登录应用服务及其装配错误。
	service, err := accountapp.NewQRLoginService(dependencies.AccountDependencies.NewQRLoginRepository(), lifecycle)
	if err != nil {
		return nil, fmt.Errorf("构造扫码登录服务失败: %w", err)
	}
	if proxies != nil {
		service = service.WithProxyBinder(proxies)
	}
	return service, nil
}

// buildAccountSettingsAndProxy 装配账号设置用例与账号代理用例：代理变更后的账号重启复用设置服务的转换锁，因此二者必须一起构造。
func buildAccountSettingsAndProxy(dependencies Dependencies) (*accountapp.SettingsService, *accountproxy.Service, error) {
	// settingsRuntime 将运行时启停绑定到协调器 Context，避免把请求 Context 错误当成账号实例生命周期。
	settingsRuntime := accountapp.SettingsRuntime(settingsRuntimeTransport{manager: dependencies.Manager, lifecycleContext: dependencies.LifecycleContext})
	// settings、settingsErr 保存账号设置应用服务及其装配错误。
	settings, settingsErr := accountapp.NewSettingsService(dependencies.AccountDependencies.NewAccountSettingsRepository(), settingsRuntime)
	if settingsErr != nil {
		return nil, nil, fmt.Errorf("构造账号设置服务失败: %w", settingsErr)
	}
	// proxies、proxiesErr 保存账号代理应用服务及其装配错误。
	proxies, proxiesErr := buildAccountProxyService(dependencies, settings)
	if proxiesErr != nil {
		return nil, nil, proxiesErr
	}
	return settings, proxies, nil
}
