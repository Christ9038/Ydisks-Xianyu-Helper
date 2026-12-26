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
	// recoverSession 在平台报告登录失效时请求账号自动续期，由页面查询与后台扫描共用。
	recoverSession := func(ctx context.Context, cookieID string, err error) {
		if sessionRecovery != nil {
			sessionRecovery(ctx, cookieID, err)
		}
	}
	// securityService 是安全中心只读查询应用服务。
	securityService := securityapp.NewService(dependencies.ItemDependencies.NewSecurityRepository(dependencies.MTopClient, dependencies.Logger, dependencies.UpdateRunningCookie, recoverSession, hold))
	// securityMonitor 是安全中心违规轮询 worker。
	securityMonitor := dependencies.ItemDependencies.NewSecurityMonitor(dependencies.MTopClient, dependencies.Notifier, dependencies.Logger, dependencies.UpdateRunningCookie, recoverSession, hold, 0)
	return securityService, securityMonitor
}
