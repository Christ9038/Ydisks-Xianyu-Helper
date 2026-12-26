package composition

import (
	"context"

	"xianyu-go/internal/adapter"
	securityapp "xianyu-go/internal/application/security"
)

// buildSecurityServices 构造安全中心只读查询服务与违规轮询 worker。
func buildSecurityServices(dependencies Dependencies, sessionRecovery adapter.SessionRecoveryHandler) (*securityapp.Service, *adapter.SecurityMonitor) {
	// hold 是页面查询与后台轮询共用的账号阻断记录：任一方遇到风控，另一方也停止请求。
	hold := dependencies.ItemDependencies.NewSecurityHold()
	// recovery 在平台报告登录失效时后台请求账号续期，由页面查询与后台扫描共用，随 securityMonitor 关闭。
	recovery := dependencies.ItemDependencies.NewSecurityRecovery(hold, func(ctx context.Context, cookieID string, err error) bool {
		return sessionRecovery != nil && sessionRecovery(ctx, cookieID, err)
	})
	// securityService 是安全中心只读查询应用服务。
	securityService := securityapp.NewService(dependencies.ItemDependencies.NewSecurityRepository(dependencies.MTopClient, dependencies.Logger, dependencies.UpdateRunningCookie, recovery, hold))
	// securityMonitor 是安全中心违规轮询 worker。
	securityMonitor := dependencies.ItemDependencies.NewSecurityMonitor(dependencies.MTopClient, dependencies.Notifier, dependencies.Logger, dependencies.UpdateRunningCookie, recovery, hold, 0)
	return securityService, securityMonitor
}
