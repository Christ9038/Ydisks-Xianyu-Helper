package engine

import (
	"sync"
	"time"
)

// accountRuntimeState 保存账号连接状态及其诊断计数。
// runtimeMu 只保护本组件字段；调用方不得持有该锁执行数据库、网络或通知 I/O。

// accountRuntimeState 是账号连接运行状态组件。
type accountRuntimeState struct {
	// runtimeMu 保护连接、失败计数和离线告警字段。
	runtimeMu sync.Mutex

	// connFailures 是连续连接或认证失败次数。
	connFailures int
	// networkFailures 是网络断线累计次数。
	networkFailures int
	// dialRetryDelayFn 仅供测试覆盖拨号失败退避时长，参数为连续失败次数；生产环境保持 nil 并使用 dialBackoff。
	dialRetryDelayFn func(failures int) time.Duration
	// shortDisconnects 保存短连接断开的时间窗口。
	shortDisconnects []time.Time
	// sessionRetryDelayFn 仅供测试覆盖已注册连接结束后的重连等待，参数为窗口内短连接次数与是否频繁断线；生产环境保持 nil。
	sessionRetryDelayFn func(shortCount int, frequent bool) time.Duration
	// frequentDisconnectAlerted 表示当前这段频繁断线期是否已经提醒过；连接稳定运行后清零。
	frequentDisconnectAlerted bool
	// lastMsgReceived 是最近收到平台消息的时间。
	lastMsgReceived time.Time
	// runtimeState 是当前账号运行状态枚举。
	runtimeState string
	// runtimeMessage 是当前运行状态给用户展示的说明。
	runtimeMessage string
	// runtimeUpdatedAt 是最近一次状态变更时间。
	runtimeUpdatedAt time.Time
	// conn 是当前已注册的 WebSocket 连接。
	conn WSConn
	// connStartedAt 是当前 WebSocket 连接建立时间。
	connStartedAt time.Time
	// authExpiredAlerted 表示当前凭证失效是否已经发送过告警。
	authExpiredAlerted bool
	// offlineNotified 表示当前离线周期是否已经发送过离线通知。
	offlineNotified bool
	// loginRequiredNotified 表示当前离线周期是否已经发送过“需要重新登录”的终态通知；
	// 与 offlineNotified 分开记录，先前的“正在重试”通知不会压掉需要人工处理的终态通知。
	loginRequiredNotified bool
	// offlineSince 是当前离线周期的起始时间。
	offlineSince time.Time
	// lastOfflineReason 是当前离线周期最后一次记录的原因。
	lastOfflineReason string
}
