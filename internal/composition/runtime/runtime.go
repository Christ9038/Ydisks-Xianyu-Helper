package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"

	"xianyu-go/internal/adapter"
	accountapp "xianyu-go/internal/application/account"
	"xianyu-go/internal/application/lifecycle"
	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/automation"
	"xianyu-go/internal/browser"
	composition "xianyu-go/internal/composition"
	"xianyu-go/internal/db"
	"xianyu-go/internal/logging"
	"xianyu-go/internal/netguard"
	"xianyu-go/internal/renewal"
	"xianyu-go/internal/server"
	"xianyu-go/internal/xianyu"
)

// RuntimeOptions 是 cmd 已解析后交给组合根的运行时配置。
type RuntimeOptions struct {
	// NoBrowser 表示操作者显式禁用浏览器自动化。
	NoBrowser bool
	// SecureCookie 控制 HTTP 会话 Cookie 的 Secure 属性。
	SecureCookie bool
	// WebDir 是前端静态资源路径。
	WebDir string
	// Addr 是 HTTP 监听地址。
	Addr string
	// LANAccessSetting 表示本进程由桌面安装包启动，监听范围可由管理页开关决定。
	LANAccessSetting bool
	// PublicBaseURL 是用户访问管理后台的对外根地址，用于通知中的查看链接；空值表示不生成链接。
	PublicBaseURL string
	// TrustedProxies 是已校验的可信反向代理网段，用于登录限流识别真实来源；空值表示不读取代理头。
	TrustedProxies []netip.Prefix
}

// RuntimeInfrastructure 是 cmd 打开后交给组合根的基础设施资源。
type RuntimeInfrastructure struct {
	// Store 是已迁移并完成敏感字段升级的数据库仓储入口。
	Store *db.Store
	// Logger 是进程级脱敏结构化日志器。
	Logger *slog.Logger
}

// Runtime 是由组合根创建并由 cmd 启动、等待和关闭的完整进程运行时。
type Runtime struct {
	// HTTPServer 是只持有 transport Port 的 HTTP 服务。
	HTTPServer *server.Server
	// Lifecycle 是 cmd 独占启动和关闭的后台组件协调器。
	Lifecycle *lifecycle.Coordinator
}

// BuildRuntime 构造全部基础设施适配器、应用服务和生命周期组件，但不启动任何 worker。
func BuildRuntime(options RuntimeOptions, infrastructure RuntimeInfrastructure) (Runtime, error) {
	if infrastructure.Store == nil || infrastructure.Logger == nil {
		return Runtime{}, fmt.Errorf("组合根基础设施不完整")
	}
	// services 在全部组合完成前保持 nil；首次连接回调只会在生命周期启动后触发，因此不会观察到半初始化服务。
	var services *composition.Services
	// initialOrderSync 是账号首次消息传输就绪后的订单同步回调，失败交给 Adapter 记录，不影响连接。
	initialOrderSync := func(ctx context.Context, accountID string) error {
		if services == nil {
			return fmt.Errorf("订单运行时同步服务尚未完成装配")
		}
		return services.RefreshRuntimeAccount(ctx, accountID)
	}
	// browserManager 是可选 Chromium 生命周期拥有者；禁用浏览器时启用静态兜底 UA 指纹。
	browserManager := newRuntimeBrowserManager(options.NoBrowser, infrastructure.Logger)
	// egressRuntime 持有进程级账号代理路由表、路由刷新器和浏览器驱逐函数；解析器在此安装。
	egressRuntime, egressErr := newEgressRuntime(infrastructure.Store, browserManager)
	if egressErr != nil {
		return Runtime{}, egressErr
	}
	// runtimeBundle、bundleErr 分别是账号运行时依赖集合及其构造失败原因；对外地址只影响通知链接生成。
	runtimeBundle, bundleErr := adapter.NewRuntimeBundle(infrastructure.Store, browserManager, infrastructure.Logger, initialOrderSync,
		adapter.RuntimeBundleOptions{Egress: egressRuntime.registry, PublicBaseURL: options.PublicBaseURL, SoldItemRelist: func(ctx context.Context, accountID, itemID, orderID string) {
			services.RelistSoldItem(ctx, accountID, itemID, orderID) // services 为 nil（尚未装配）时方法直接返回
		}})
	if bundleErr != nil {
		return Runtime{}, fmt.Errorf("构造账号运行时依赖失败: %w", bundleErr)
	}
	// lifecycleCoordinator 由 cmd 最终拥有，用于按顺序启动并逆序关闭后台组件。
	lifecycleCoordinator := lifecycle.NewCoordinator()
	if browserManager != nil {
		// addErr 是浏览器组件登记失败原因，失败时运行时不得继续暴露。
		if addErr := lifecycleCoordinator.Add(lifecycle.NamedComponent{Name: "browser", Component: lifecycle.FuncComponent{StartFunc: browserManager.InitializeContext, CloseFunc: browserManager.CloseContext}}); addErr != nil {
			return Runtime{}, fmt.Errorf("登记浏览器生命周期组件失败: %w", addErr)
		}
	}
	// automationScheduler、renewalScheduler 分别负责自动化延迟任务和凭证续期扫描。
	automationScheduler := automation.NewScheduler(runtimeBundle.Automation)
	// renewalScheduler 负责账号凭证的定期续期，其运行与停止由生命周期协调器统一拥有。
	renewalScheduler := renewal.NewScheduler(infrastructure.Store, runtimeBundle.Manager, runtimeBundle.Adapter, infrastructure.Logger, runtimeBundle.Notifier)
	// pendingVerifications 是调度器（登记）与 HTTP 验证用例（取走）共享的内存登记表，进程重启后清空；
	// 调度器在 Run 之前设置，之后只读，不构成运行期 setter。
	pendingVerifications := accountapp.NewPendingVerificationRegistry()
	renewalScheduler.SetVerificationRegistry(pendingVerifications)
	// component 是按依赖顺序登记的基础后台组件，协调器负责后续取消和等待。
	for _, component := range backgroundComponents(runtimeBundle, egressRuntime, automationScheduler, renewalScheduler) {
		// addErr 是当前后台组件登记失败原因。
		if addErr := lifecycleCoordinator.Add(component); addErr != nil {
			return Runtime{}, fmt.Errorf("登记生命周期组件 %q 失败: %w", component.Name, addErr)
		}
	}
	// orderDependencies、orderErr 分别是订单应用服务的仓储适配器及其构造错误。
	orderDependencies, orderErr := adapter.NewOrderDependencies(infrastructure.Store)
	if orderErr != nil {
		return Runtime{}, fmt.Errorf("构造订单基础设施依赖失败: %w", orderErr)
	}
	// accountDependencies、accountErr 分别是账号应用服务的仓储适配器及其构造错误。
	accountDependencies, accountErr := adapter.NewAccountDependencies(infrastructure.Store)
	if accountErr != nil {
		return Runtime{}, fmt.Errorf("构造账号基础设施依赖失败: %w", accountErr)
	}
	// itemDependencies、itemErr 分别是商品应用服务的仓储适配器及其构造错误。
	itemDependencies, itemErr := adapter.NewItemDependencies(infrastructure.Store)
	if itemErr != nil {
		return Runtime{}, fmt.Errorf("构造商品基础设施依赖失败: %w", itemErr)
	}
	// automationDependencies、automationErr 分别是自动化应用服务的仓储适配器及其构造错误。
	automationDependencies, automationErr := adapter.NewAutomationDependencies(infrastructure.Store)
	if automationErr != nil {
		return Runtime{}, fmt.Errorf("构造自动化基础设施依赖失败: %w", automationErr)
	}
	// miscDependencies、miscErr 分别是通知、分析和卡券服务的仓储适配器及其构造错误。
	miscDependencies, miscErr := adapter.NewMiscDependencies(infrastructure.Store)
	if miscErr != nil {
		return Runtime{}, fmt.Errorf("构造通知分析卡券基础设施依赖失败: %w", miscErr)
	}
	// adminSettingsDependencies、chatDependencies、systemDependencies 分别提供管理设置、聊天和系统探测适配器。
	adminSettingsDependencies := adapter.NewAdminSettingsDependencies(infrastructure.Store)
	// chatDependencies 提供聊天用例需要的持久化和平台适配能力。
	chatDependencies := adapter.NewChatDependencies(infrastructure.Store)
	// systemDependencies 提供健康检查和订单补偿等系统级窄适配能力。
	systemDependencies := adapter.NewSystemDependencies(infrastructure.Store)
	if adminSettingsDependencies == nil || chatDependencies == nil || systemDependencies == nil {
		return Runtime{}, fmt.Errorf("构造 transport 基础设施依赖失败")
	}
	// orderReconciliationRecovery、reconciliationErr 分别是订单补偿协调器及其构造错误。
	orderReconciliationRecovery, reconciliationErr := orderapp.NewReconciliationRecoveryCoordinator(systemDependencies.NewReconciliationService(infrastructure.Logger))
	if reconciliationErr != nil {
		return Runtime{}, fmt.Errorf("构造订单补偿恢复协调器失败: %w", reconciliationErr)
	}
	// databaseHealth 是 HTTP 健康检查使用的窄数据库探测 Port。
	databaseHealth := systemDependencies.NewDatabaseHealth()
	if databaseHealth == nil {
		return Runtime{}, fmt.Errorf("构造数据库健康检查端口失败")
	}
	// platformDependencies、platformErr 分别是平台协议适配器集合及其构造错误，仅组合层可持有。
	platformDependencies, platformErr := adapter.NewDefaultPlatformDependencies(infrastructure.Logger)
	if platformErr != nil {
		return Runtime{}, fmt.Errorf("构造平台基础设施依赖失败: %w", platformErr)
	}
	// qrLifecycle 是二维码平台管理器可选的进程生命周期能力；HTTP Port 仍只暴露二维码用例。
	qrLifecycle, qrLifecycleEnabled := platformDependencies.QRLoginService().(interface {
		Start(context.Context) error
		CloseContext(context.Context) error
	})
	if qrLifecycleEnabled {
		// addErr 是二维码后台会话管理器登记失败原因；其关闭发生在 HTTP 停止之后，由协调器统一等待任务退出。
		if addErr := lifecycleCoordinator.Add(lifecycle.NamedComponent{Name: "qr-login-manager", Component: lifecycle.FuncComponent{StartFunc: qrLifecycle.Start, CloseFunc: qrLifecycle.CloseContext}}); addErr != nil {
			return Runtime{}, fmt.Errorf("登记二维码生命周期组件失败: %w", addErr)
		}
	}
	// transportApplications、transportErr 分别是通知等共享应用服务集合及其构造错误。
	transportApplications, transportErr := adapter.NewTransportApplicationServices(adapter.TransportApplicationServiceOptions{
		AutomationDependencies: automationDependencies, MiscDependencies: miscDependencies, AdminSettingsDependencies: adminSettingsDependencies,
		AdminRuntime: runtimeBundle.Manager, AccountTaskRunner: adapter.NewAccountTaskRunner(runtimeBundle.Automation), ChannelSender: runtimeBundle.Notifier, ModelClient: adapter.NewAIModelClient(), OutboundPolicy: netguard.DefaultPolicy(),
		RuntimeLogSource: adapter.NewRuntimeLogSource(logging.CurrentRuntimeBuffer()),
	})
	if transportErr != nil {
		return Runtime{}, fmt.Errorf("构造 transport 应用服务失败: %w", transportErr)
	}
	// updateRunningCookie 将平台返回的新 Cookie 同步到运行时；值不记录到日志。
	updateRunningCookie := func(ctx context.Context, accountID, value string) {
		if services == nil {
			return
		}
		// updateErr 是 Cookie 写回账号运行时失败原因，不包含 Cookie 明文。
		if updateErr := services.UpdateRunningCookie(ctx, accountID, value); updateErr != nil {
			infrastructure.Logger.Warn("Cookie 更新后同步账号运行时失败", "cookie_id", accountID, "err", updateErr)
		}
	}
	// sessionRecovery 仅把确认的会话失效交给已构造的账号应用服务恢复。
	sessionRecovery := adapter.NewSessionRecoveryHandler(infrastructure.Logger, func(ctx context.Context, accountID string) bool {
		return services != nil && services.RecoverExpiredCredential(ctx, accountID)
	})
	// services、buildErr 分别是完成装配的应用服务集合及其构造错误。
	services, buildErr := composition.New(composition.Dependencies{
		OrderDependencies: orderDependencies, AccountDependencies: accountDependencies, ItemDependencies: itemDependencies,
		ChatDependencies: chatDependencies, AutomationDependencies: automationDependencies, TransportApplications: transportApplications,
		OrderReconciliationRecovery: orderReconciliationRecovery, Manager: runtimeBundle.Manager, Automation: runtimeBundle.Automation, OrderDetails: runtimeBundle.OrderDetails,
		Notifier: runtimeBundle.Notifier, Chat: runtimeBundle.Chat, ChatApplication: runtimeBundle.ChatApplication, Logger: infrastructure.Logger,
		MTopClient: platformDependencies.MTOPClient, LongLoginClient: platformDependencies.LongLoginClient, QRLogin: platformDependencies.QRLoginService(),
		PendingVerifications: pendingVerifications,
		UpdateRunningCookie:  updateRunningCookie, SessionRecovery: sessionRecovery, LifecycleContext: lifecycleCoordinator.Context,
		Egress: egressRuntime.registry, EgressReloader: egressRuntime.reloader, BrowserEvict: egressRuntime.browserEvict,
	})
	if buildErr != nil {
		return Runtime{}, fmt.Errorf("构造应用服务集合失败: %w", buildErr)
	}
	// httpBase、httpBaseErr 是不依赖应用服务集合的 HTTP transport 基础依赖及其构造错误。
	httpBase, httpBaseErr := buildHTTPDependencies(options, infrastructure, databaseHealth)
	if httpBaseErr != nil {
		return Runtime{}, httpBaseErr
	}
	// serverDependencies、dependenciesErr 分别是投影给 HTTP transport 的依赖快照及其构造错误。
	serverDependencies, dependenciesErr := ServerDependencies(services, httpBase, sessionRecovery)
	if dependenciesErr != nil {
		return Runtime{}, dependenciesErr
	}
	// httpServer、serverErr 分别是纯 HTTP transport 实例及其构造错误。
	httpServer, serverErr := server.New(serverDependencies)
	if serverErr != nil {
		return Runtime{}, fmt.Errorf("构造 HTTP 服务失败: %w", serverErr)
	}
	// component 是应用服务返回的 worker 生命周期组件，由协调器而非 Server 登记。
	for _, component := range services.LifecycleComponents() {
		// addErr 是应用 worker 组件登记失败原因。
		if addErr := lifecycleCoordinator.Add(component); addErr != nil {
			return Runtime{}, fmt.Errorf("登记应用 worker 生命周期组件 %q 失败: %w", component.Name, addErr)
		}
	}
	return Runtime{HTTPServer: httpServer, Lifecycle: lifecycleCoordinator}, nil
}

// newRuntimeBrowserManager 按启动模式返回浏览器管理器；禁用浏览器模式时写入静态兜底 UA 指纹，
// 避免 WS /reg 等协议请求因无 Chromium 运行时指纹而触发 request.ua.empty。
func newRuntimeBrowserManager(noBrowser bool, logger *slog.Logger) *browser.Manager {
	if !noBrowser {
		return browser.NewManager(logger)
	}
	xianyu.SetNoBrowserFallbackFingerprint()
	if logger != nil {
		logger.Info("无浏览器模式：已启用静态兜底浏览器指纹", "user_agent", xianyu.CurrentBrowserFingerprint().UserAgent)
	}
	return nil
}

// backgroundComponents 按启动顺序返回基础后台组件；关闭顺序由生命周期协调器决定。
func backgroundComponents(runtimeBundle *adapter.RuntimeBundle, egressRuntime egressRuntime, automationScheduler *automation.Scheduler, renewalScheduler *renewal.Scheduler) []lifecycle.NamedComponent {
	return []lifecycle.NamedComponent{
		// egress 必须先于账号运行时启动：路由载入失败时整个启动失败，避免绑定了代理的账号以本机 IP 连接（失败即停）。
		{Name: "egress", Component: lifecycle.FuncComponent{StartFunc: egressRuntime.reloader.Start, CloseFunc: egressRuntime.reloader.Close}},
		{Name: "order-refund-notifications", Component: lifecycle.FuncComponent{StartFunc: runtimeBundle.OrderRefunds.Start, CloseFunc: runtimeBundle.OrderRefunds.WaitContext}},
		{Name: "notifier", Component: lifecycle.FuncComponent{StartFunc: func(ctx context.Context) error { runtimeBundle.Notifier.Start(ctx); return nil }, CloseFunc: runtimeBundle.Notifier.WaitContext}},
		{Name: "chat-identity-lookups", Component: lifecycle.FuncComponent{StartFunc: runtimeBundle.ChatApplication.StartIdentityLookups, CloseFunc: runtimeBundle.ChatApplication.WaitIdentityLookups}},
		{Name: "account-manager", Component: lifecycle.FuncComponent{StartFunc: runtimeBundle.Manager.StartAll, CloseFunc: runtimeBundle.Manager.StopAllContext}},
		{Name: "automation-scheduler", Component: lifecycle.FuncComponent{StartFunc: func(ctx context.Context) error { go automationScheduler.Run(ctx); return nil }, CloseFunc: automationScheduler.WaitContext}},
		{Name: "renewal-scheduler", Component: lifecycle.FuncComponent{StartFunc: func(ctx context.Context) error { go renewalScheduler.Run(ctx); return nil }, CloseFunc: renewalScheduler.StopContext}},
	}
}
