package composition

import (
	"context"

	"xianyu-go/internal/adapter"
	securityapp "xianyu-go/internal/application/security"
)

// buildSecurityServices 构造安全中心只读查询服务与违规轮询 worker。
func buildSecurityServices(dependencies Dependencies, sessionRecovery adapter.SessionRecoveryHandler) (*securityapp.Service, *adapter.SecurityMonitor) {
	// securityService 是安全中心只读查询应用服务。
	securityService := securityapp.NewService(dependencies.ItemDependencies.NewSecurityRepository(dependencies.MTopClient, dependencies.Logger, dependencies.UpdateRunningCookie, func(ctx context.Context, cookieID string, err error) {
		if sessionRecovery != nil {
			sessionRecovery(ctx, cookieID, err)
		}
	}))
	// securityMonitor 是安全中心违规轮询 worker。
	securityMonitor := dependencies.ItemDependencies.NewSecurityMonitor(dependencies.MTopClient, dependencies.Notifier, dependencies.Logger, dependencies.UpdateRunningCookie, 0)
	return securityService, securityMonitor
}
