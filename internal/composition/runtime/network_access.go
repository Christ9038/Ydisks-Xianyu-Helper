package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"xianyu-go/internal/adapter"
	apikeyapp "xianyu-go/internal/application/apikey"
	settingsapp "xianyu-go/internal/application/settings"
	"xianyu-go/internal/auth"
	"xianyu-go/internal/server"
)

// networkAccessStartupTimeout 限制监听前读取开关与初始化状态的时长。
const networkAccessStartupTimeout = 10 * time.Second

// buildHTTPDependencies 构造只依赖数据库与启动选项的 HTTP transport 基础依赖，监听地址取局域网开关决定后的结果。
func buildHTTPDependencies(options RuntimeOptions, infrastructure RuntimeInfrastructure, databaseHealth server.DatabaseHealthPort) (HTTPDependencies, error) {
	// apiAccessTokens、err 是基于已迁移数据库仓储构造的访问令牌管理用例及错误。
	apiAccessTokens, err := apikeyapp.NewService(adapter.NewAPIAccessTokenRepository(infrastructure.Store.APIAccessTokens))
	if err != nil {
		return HTTPDependencies{}, fmt.Errorf("构造 API 访问令牌服务失败: %w", err)
	}
	// listenAddr、networkAccess、networkAccessErr 是按开关决定的监听地址、对应用例及构造错误。
	listenAddr, networkAccess, networkAccessErr := buildNetworkAccess(options, infrastructure)
	if networkAccessErr != nil {
		return HTTPDependencies{}, networkAccessErr
	}
	return HTTPDependencies{
		Auth:            &auth.Service{Store: infrastructure.Store, Logger: infrastructure.Logger, Secure: options.SecureCookie},
		APIAccessTokens: apiAccessTokens, NetworkAccess: networkAccess, WebDir: options.WebDir, Addr: listenAddr, TrustedProxies: options.TrustedProxies,
		Logger: infrastructure.Logger, DatabaseHealth: databaseHealth,
	}, nil
}

// buildNetworkAccess 在监听前决定实际监听地址，并构造绑定该事实的局域网访问用例。
// 只有 options.LANAccessSetting 为 true 且原地址仅限本机时才开放开关；
// 读取失败或系统尚未初始化管理员时保持仅本机监听，避免局域网内他人抢先完成初始化。
func buildNetworkAccess(options RuntimeOptions, infrastructure RuntimeInfrastructure) (string, *settingsapp.NetworkAccessService, error) {
	// repository 读写已保存的开关。
	repository := adapter.NewSettingsRepository(infrastructure.Store)
	// facts 是本进程启动后不再变化的监听事实。
	facts := settingsapp.NetworkAccessRuntime{ListenAddress: options.Addr}
	if options.LANAccessSetting {
		if settingsapp.IsLoopbackListenAddress(options.Addr) {
			facts.Configurable = true
			facts.ListenAddress = resolveLANListenAddress(options.Addr, repository, infrastructure, infrastructure.Logger)
		} else {
			infrastructure.Logger.Warn("-lan-access-setting 只支持本机回环监听地址，已忽略", "addr", options.Addr)
		}
	}
	// service、err 是局域网访问用例及其构造错误。
	service, err := settingsapp.NewNetworkAccessService(repository, facts)
	if err != nil {
		return "", nil, fmt.Errorf("构造局域网访问服务失败: %w", err)
	}
	return facts.ListenAddress, service, nil
}

// resolveLANListenAddress 读取开关与初始化状态，返回应监听的地址；任何读取失败都返回原仅本机地址。
func resolveLANListenAddress(address string, repository settingsapp.NetworkAccessRepository, infrastructure RuntimeInfrastructure, logger *slog.Logger) string {
	// ctx、cancel 限制启动期数据库读取。
	ctx, cancel := context.WithTimeout(context.Background(), networkAccessStartupTimeout)
	defer cancel()
	// stored、err 是已保存的开关文本与读取错误。
	stored, err := repository.GetSystem(ctx, settingsapp.AllowLANAccessKey)
	if err != nil {
		logger.Warn("读取局域网访问开关失败，保持仅本机监听", "err", err)
		return address
	}
	// resolved 是按开关值决定的地址。
	resolved := settingsapp.ResolveListenAddress(address, stored)
	if resolved == address {
		return address
	}
	// initialized、initErr 表示管理员是否已创建及查询错误。
	initialized, initErr := infrastructure.Store.Users.IsSystemInitialized(ctx)
	if initErr != nil || !initialized {
		logger.Warn("无法确认管理员已初始化，暂不开放局域网访问", "err", initErr)
		return address
	}
	logger.Info("已按管理页设置开放局域网访问", "addr", resolved)
	return resolved
}
