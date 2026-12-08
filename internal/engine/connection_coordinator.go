package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"xianyu-go/internal/logging"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/ws"
)

// connectionShutdownJoinTimeout 是连接协调器取消账号运行 Context 后等待自有 worker 退出的总预算。
// recorder 的单次数据库 I/O 已使用同一数量级的超时；该预算避免不响应取消的底层实现永久阻塞 Run。
const connectionShutdownJoinTimeout = WSRecordWriteTimeout

// connectionCoordinator 拥有单账号 WebSocket 拨号、注册、重连和会话轮换编排。
// account 是构造完成后固定的 facade；协调器不单独启动 goroutine，所有任务都继承
// Account.Run 创建的 Context，并在返回前使用有限预算等待 recorder 与迟到续期任务收束。
type connectionCoordinator struct {
	// account 是本协调器唯一服务的账号 facade，New 在对象对外可见前写入。
	account *Account
}

// run 阻塞执行单账号连接主循环，直到调用方取消、账号禁用或不可恢复的认证错误。
// parent 是 account.Manager 提供的运行上下文；返回值保留原 Account.Run 的错误语义。
func (c *connectionCoordinator) run(parent context.Context) error {
	// a 是当前连接协调器绑定的账号 facade；其状态与固定依赖均已在 New 中完成装配。
	a := c.account
	if a == nil {
		return errors.New("账号连接协调器未初始化")
	}
	// ctx、cancel 保存当前 Run 派生的可取消运行上下文及其取消函数。
	ctx, cancel := context.WithCancel(parent)
	// 账号标识挂到运行 ctx：Token 获取、续期等下游 MTOP/WS 日志无需逐处传参即可按账号检索。
	ctx = logging.With(ctx, slog.String("account", a.CookieID))
	defer func() {
		cancel()
		// shutdownCtx、shutdownCancel 提供独立于 parent 取消状态的有限 Join 预算；
		// 这样父 Context 已取消时仍优先收束正常 worker，而不响应取消的外部实现最多占用该预算。
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), connectionShutdownJoinTimeout)
		defer shutdownCancel()
		c.waitForOwnedWorkers(shutdownCtx)
	}()
	// shouldConnect、setupErr 分别表示账号是否仍可启动连接循环及启动准备失败原因。
	shouldConnect, setupErr := c.prepareRun(ctx, cancel)
	if setupErr != nil {
		return setupErr
	}
	if !shouldConnect {
		return nil
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// 账号是否被禁用。
		if !a.store.Cookies.GetStatus(ctx, a.CookieID) {
			a.logger.Info("账号已禁用，停止主循环")
			return nil
		}

		// 每次新建 IM 连接前吸收数据库中的最新 Cookie。健康连接不会被续期任务
		// 主动打断；Cookie 变化只会使本次重连放弃旧 token 并重新派生。
		a.reloadCookieFromDB(ctx)

		// 官网先完成原生 WebSocket 握手，再从 authTokenCallback 获取本次
		// 连接专用 token，最后发送 /reg。
		// conn、err 保存当前 WebSocket 连接及拨号或后续认证阶段的错误。
		conn, err := a.wsDialer.Dial(ctx, ws.Config{Recorder: a.wsRecorder(), ObserveOutgoing: a.outgoing.observePlatformSendResponse}, a.logger)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			a.logger.Error("WS 握手失败", "err", err)
			// retryErr 保存握手失败处理后的终止错误；非 nil 时连接循环必须退出。
			if retryErr := c.handleWSOpenFailure(ctx, err); retryErr != nil {
				return retryErr
			}
			continue
		}
		// The official web client calls
		// mtop.taobao.idlemessage.pc.login.token from authTokenCallback for every
		// loginV2/reConnect attempt. Do the same here: an access token belongs to
		// one connection attempt and must never be reused for a later /reg.
		// token、cookieStr、err 保存本次连接专用 Token、其绑定 Cookie 快照与获取错误。
		token, cookieStr, err := a.acquireFreshConnectionToken(ctx)
		if err != nil {
			// retry、failureErr 分别表示本轮应否重试及必须终止账号循环的错误。
			retry, failureErr := c.handleTokenAcquisitionFailure(ctx, conn, err)
			if failureErr != nil {
				return failureErr
			}
			if retry {
				continue
			}
			return nil
		}
		a.mu.Lock()
		a.currentToken = token
		a.CookieStr = cookieStr
		a.tokenFetchFailures = 0
		a.mu.Unlock()
		a.setRuntimeState(RuntimeConnecting, "登录凭证有效，正在连接消息服务")
		a.logger.Info("token 刷新成功")

		// 2) 使用刚获得的 token 注册已经打开的 WS。
		a.mu.Lock()
		// deviceID 是本次注册使用的页面生命周期设备标识快照。
		deviceID := a.deviceID
		// tokenCredentialFP 是本次 Token 绑定的完整凭证指纹快照。
		tokenCredentialFP := a.tokenCredentialFP
		a.mu.Unlock()
		// registerResult 是凭证快照复核与 WebSocket 注册的窄边界结果。
		registerResult := a.registerConnection(ctx, conn, deviceID, token, tokenCredentialFP)
		if !registerResult.Registered {
			_ = conn.Close()
			a.reloadCookieFromDB(ctx)
			continue
		}
		err = registerResult.Err
		if err != nil {
			_ = conn.Close()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			a.logger.Error("WS 注册失败", "err", err)
			// retryErr 保存注册失败处理后的终止错误；非 nil 时连接循环必须退出。
			if retryErr := c.handleWSOpenFailure(ctx, err); retryErr != nil {
				return retryErr
			}
			continue
		}
		c.markConnectionOnline(ctx, conn)

		// 3) 健康连接维持心跳和收包，并在服务端 Token 过期前主动关闭，
		// 进入下一轮连接以重新调用 Token API 和 /reg。
		// refreshAt 和 expiresAt 是本次连接 Token 的轮换时间与服务端过期时间快照。
		a.mu.Lock()
		// refreshAt 是本次已注册连接主动轮换 Token 的时间点。
		refreshAt := a.tokenRefreshAt
		// expiresAt 是服务端声明的 Token 过期时间，仅用于诊断日志。
		expiresAt := a.tokenExpiresAt
		a.mu.Unlock()
		// session 是本次已注册连接的心跳、接收和 Token 轮换收束结果。
		session := a.runConnectionSession(ctx, conn, refreshAt)
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// 连接结束：只有认证类失败才清 token。已经建立后的网络断线继续
		// 使用内存 token 与数据库缓存，避免无意义调用 Token API。
		if session.Rotated {
			a.logger.Info("WS Token 到达提前轮换时间，正在重新获取 Token", "expires_at", expiresAt, "remaining", time.Until(expiresAt).Round(time.Second))
			a.clearConnectionToken(ctx)
			a.setRuntimeState(RuntimeReconnecting, "WS Token 即将到期，正在主动轮换")
			continue
		}
		if ws.IsConnectLimitError(session.ReceiveErr) {
			a.clearConnectionToken(ctx)
			// reason 是服务端移除会话时记录给用户与通知的认证失效原因。
			reason := "消息会话已被服务端移除"
			a.setRuntimeState(RuntimeAuthExpired, reason)
			a.notifyOffline(ctx, reason)
			return nil
		}
		if ws.IsAuthenticationError(session.ReceiveErr) {
			// 官网把 /push/kickout 转成 UNCONNECTED，页面监听器随后立即
			// reConnect，并由 authTokenCallback 获取新的连接凭证。
			a.clearConnectionToken(ctx)
			a.setRuntimeState(RuntimeReconnecting, "消息会话被服务端踢下线，正在重新连接")
			continue
		}
		// 心跳失败会先关闭连接，ReceiveLoop 往往只观察到 context canceled。
		// 官网以心跳 Promise 的 reject 为真实断线原因并立即 reConnect。
		// receiveErr 是后续错误分类使用的本地副本；心跳错误优先于 context canceled。
		// receiveErr 是用于下方重连分类的最终接收错误。
		receiveErr := session.ReceiveErr
		if session.HeartbeatErr != nil && !errors.Is(session.HeartbeatErr, context.Canceled) &&
			(receiveErr == nil || errors.Is(receiveErr, context.Canceled)) {
			receiveErr = session.HeartbeatErr
		}

		// 正常 close 的 async-for 会直接进入下一轮，不计任何失败。
		if receiveErr == nil {
			a.clearConnectionToken(ctx)
			a.setRuntimeState(RuntimeReconnecting, "消息连接已结束，正在重新连接")
			continue
		}

		if isEstablishedNetworkError(receiveErr) || errors.Is(receiveErr, context.Canceled) {
			a.clearConnectionToken(ctx)
			a.setRuntimeState(RuntimeReconnecting, "网络连接已断开，正在重新连接")
			a.logger.Warn("WS 网络连接结束", "err", receiveErr, "connected_duration", session.ConnectedDuration.Round(time.Second), "heartbeat_err", session.HeartbeatErr)
			// 官网当前页面在 CONN_UNCONNECTED 事件后立即调用 reConnect。
			continue
		}

		// 其他已经建立后的非认证错误同样进入 UNCONNECTED；不升级为
		// 密码登录、指数退避或永久禁用。
		a.clearConnectionToken(ctx)
		a.setRuntimeState(RuntimeReconnecting, "消息连接已断开，正在重新连接")
		a.logger.Warn("WS 连接结束", "err", receiveErr, "heartbeat_err", session.HeartbeatErr)
	}
}

// handleWSOpenFailure 处理拨号或 /reg 阶段的失败：服务端明确的 RegError（Token 无效、鉴权失败、会话被移除）
// 仍交给 handleWSConnectFailure 终止账号；其余错误只可能是网络类瞬时故障，按递增退避重试，
// 不判为凭证失效。ctx 取消时返回其错误；返回 nil 表示调用方应继续下一轮连接。
func (c *connectionCoordinator) handleWSOpenFailure(ctx context.Context, openErr error) error {
	// a 是协调器拥有的账号 facade。
	a := c.account
	// regErr 保存 openErr 链中的服务端 /reg 拒绝；非 nil 说明凭证或会话被平台明确拒绝。
	var regErr *ws.RegError
	if errors.As(openErr, &regErr) {
		return a.handleWSConnectFailure(ctx, openErr)
	}
	a.clearConnectionToken(ctx)
	a.runtimeMu.Lock()
	a.connFailures++
	// failures 是含本次在内的连续失败次数，仅在第 3 次时发一次离线通知。
	failures := a.connFailures
	a.runtimeMu.Unlock()
	a.setRuntimeState(RuntimeReconnecting, "消息服务连接失败，正在自动重试")
	if failures == 3 {
		a.notifyDialRetrying(ctx, errString(openErr))
	}
	return sleepCtx(ctx, a.dialRetryDelay())
}

// prepareRun 建立账号生命周期、记录 worker 并执行首次 API 续期；返回 false 表示账号已禁用。
func (c *connectionCoordinator) prepareRun(ctx context.Context, cancel context.CancelFunc) (bool, error) {
	// a 是当前连接协调器绑定的账号 facade；生命周期只能在它完整构造后开始。
	a := c.account
	if !a.lifecycle.start(ctx, cancel) {
		return false, context.Canceled
	}
	if a.store != nil && a.store.Cookies != nil && !a.store.Cookies.GetStatus(ctx, a.CookieID) {
		a.logger.Info("账号在启动续期前已禁用")
		return false, nil
	}
	// 能走到这里说明账号是启用状态：清掉上次的停机标记，按全新一轮重新计数。
	a.resetRiskStop()
	// 风控冷却期内即使账号被重新拉起也不发起任何平台请求，避免重启把冷却状态清零后硬撞。
	// 冷却状态落在 system_settings，跨进程重启依然有效。
	if remaining := a.riskCooldownRemaining(ctx); remaining > 0 {
		a.logger.Warn("检测到 token 风控冷却未结束，启动阶段保持静默",
			"account", a.CookieID, "wait", remaining.Round(time.Second).String())
		if // parkErr 保存启动期风控冷却等待被取消或账号停用的原因。
		parkErr := a.parkRiskCooldown(ctx, remaining, "token 风控冷却中"); parkErr != nil {
			if errors.Is(parkErr, errRiskWaitAborted) {
				return false, nil
			}
			return false, parkErr
		}
	}
	a.startWSRecorder(ctx)
	if a.renewer != nil {
		if a.tryAPIRenew(ctx) {
			a.rotatePageDeviceID()
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
	}
	return true, nil
}

// markConnectionOnline 原子记录新连接并发布恢复事件，避免连接循环混入状态收口细节。
func (c *connectionCoordinator) markConnectionOnline(ctx context.Context, conn WSConn) {
	// a 是当前连接协调器绑定的账号 facade；shouldRecovered 和 offlineSince 是锁内采集的离线周期快照。
	a := c.account
	a.runtimeMu.Lock()
	a.conn = conn
	a.connStartedAt = time.Now()
	a.connFailures = 0
	a.networkFailures = 0
	a.authExpiredAlerted = false
	// shouldRecovered 表示本次连接是否结束了一个已经通知用户的离线周期。
	shouldRecovered := a.offlineNotified
	// offlineSince 保存该离线周期起始时间，用于恢复通知中的持续时长诊断。
	offlineSince := a.offlineSince
	a.offlineNotified = false
	a.offlineSince = time.Time{}
	a.lastOfflineReason = ""
	a.runtimeMu.Unlock()
	a.setRuntimeState(RuntimeOnline, "消息服务连接正常")
	a.notifyTransportReady(ctx)
	a.notifyInitialTransportReady()
	if shouldRecovered {
		a.alertEvent(ctx, EventAccountRecovered, AlertLevelInfo, "账号已恢复在线", fmt.Sprintf("账号 %s 已重新连接闲鱼消息服务。掉线开始时间：%s。", a.CookieID, formatTimeOrUnknown(offlineSince)))
	}
}

// handleTokenAcquisitionFailure 关闭 conn 并处理 tokenErr；ctx 控制退避取消，返回是否重连及终止错误。
// MTOP 客户端已执行 Token 内部刷新，耗尽后只退避；仅明确 Session 失效允许 c 的账号请求协议续期。
func (c *connectionCoordinator) handleTokenAcquisitionFailure(ctx context.Context, conn WSConn, tokenErr error) (bool, error) {
	// a 是协调器拥有的账号 facade；retry 为 true 时调用方必须重新执行一轮完整连接流程。
	a := c.account
	_ = conn.Close()
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	a.logger.Error("获取 token 失败", "err", tokenErr)
	a.mu.Lock()
	// status 是本次失败的分类快照；nonCounted 表示验证码和冷却不会污染网络失败计数。
	status := a.lastTokenStatus
	// nonCounted 表示本次失败是否应排除在连接 Token 的失败计数之外。
	nonCounted := tokenFailureIsNonCounted(status)
	if !nonCounted {
		a.tokenFetchFailures++
	}
	a.mu.Unlock()
	a.setRuntimeError(ctx, tokenErr)
	// 冷却期内的短路失败：refreshToken 没有发起平台请求，直接长等待到冷却结束。
	if errors.Is(tokenErr, errTokenCaptchaCooldown) {
		// 已因风控停机时不再等待，直接结束主循环，等待人工重新启用。
		if a.riskStopActive() {
			a.logger.Error("风控已停机，账号保持停用，等待人工处理", "account", a.CookieID)
			return false, nil
		}
		// wait 保存当前剩余的持久化冷却时长。
		wait := a.tokenCaptchaCooldownRemaining()
		if wait <= 0 {
			return true, nil
		}
		if // waitErr 保存风控冷却等待中断或上下文取消的原因。
		waitErr := a.parkRiskCooldown(ctx, wait, "token 风控冷却中"); waitErr != nil {
			if errors.Is(waitErr, errRiskWaitAborted) {
				return false, nil
			}
			return false, waitErr
		}
		return true, nil
	}
	if mtop.IsRiskVerificationErr(tokenErr) {
		// 连续 2 次风控失败即停机：stopForRisk 已停用账号并发出提醒，这里干净退出不再自动重试。
		if a.riskStopActive() {
			a.setRuntimeState(RuntimeVerificationRequired,
				fmt.Sprintf("风控连续 %d 次，账号已自动停用，等待人工处理", riskFailureCap))
			a.logger.Error("风控连续失败已达上限，账号已自动停用，等待人工处理", "account", a.CookieID)
			a.alertEvent(ctx, EventSecurityVerification, AlertLevelWarn, "风控停机等待人工处理",
				"账号触发闲鱼风控验证（滑块/人脸等），已自动停用；重新扫码无效，请在网页版闲鱼通过风控后，复制 token 请求里的 Cookie 粘贴到账号设置。")
			return false, nil
		}
		// 首次风控失败在循环内静默等待冷却结束，避免快速重连循环反复触发验证。
		wait := a.riskCooldownRemaining(ctx)
		if wait <= 0 {
			wait = riskCooldownBase
		}
		a.logger.Warn("闲鱼要求安全验证，进入静默冷却",
			"account", a.CookieID, "err", tokenErr, "wait", wait.Round(time.Second).String())
		if // waitErr 保存首次风控冷却等待中断的原因。
		waitErr := a.parkRiskCooldown(ctx, wait, "闲鱼要求安全验证"); waitErr != nil {
			if errors.Is(waitErr, errRiskWaitAborted) {
				a.logger.Info("风控冷却期间账号被停用，结束主循环", "account", a.CookieID)
				return false, nil
			}
			return false, waitErr
		}
		a.logger.Info("token 风控冷却结束，重新尝试获取消息凭证", "account", a.CookieID)
		return true, nil
	}
	if mtop.IsSessionExpiredErr(tokenErr) {
		// reason 是登录态恢复期间写入运行状态与通知的用户可见原因。
		reason := "登录凭证已失效，正在立即续期"
		a.logger.Warn("token API 检测到 Session 过期，停止重试并开始即时续期", "err", tokenErr)
		a.clearTokenCache(ctx)
		a.setRuntimeState(RuntimeReconnecting, reason)
		a.notifyOffline(ctx, reason+"："+errString(tokenErr))
		if a.handler != nil && a.handler.OnPasswordLoginRefresh(ctx, a.CookieID) {
			a.reloadCookieFromDB(ctx)
			a.clearCurrentToken()
			a.resetFailures()
			a.setRuntimeState(RuntimeConnecting, "Session 续期成功，正在重新连接")
			return true, nil
		}
		reason = "登录凭证已失效，自动续期失败，请重新扫码登录"
		a.setRuntimeState(RuntimeAuthExpired, reason)
		a.notifyOffline(ctx, reason+"："+errString(tokenErr))
		return false, tokenErr
	}
	a.setRuntimeState(RuntimeReconnecting, "获取消息凭证失败，正在重试")
	a.notifyDialRetrying(ctx, "获取消息凭证失败，正在自动重试："+errString(tokenErr))
	// sleepErr 保存退避等待被取消或超时的原因；该错误必须终止当前账号运行循环。
	if sleepErr := sleepCtx(ctx, a.tokenRetryDelay()); sleepErr != nil {
		return false, sleepErr
	}
	return true, nil
}

// waitForOwnedWorkers 在 shutdownCtx 的总预算内等待连接协调器启动的 recorder 与迟到续期任务。
// 两类任务都继承 Account.Run 的 Context；本方法只观察各自完成信号，不创建新的等待 goroutine。
func (c *connectionCoordinator) waitForOwnedWorkers(shutdownCtx context.Context) {
	// a 是当前连接协调器绑定的账号 facade；run 已在调用本方法前校验其非空。
	a := c.account
	if a == nil {
		return
	}
	if a.recorder != nil && !a.recorder.waitContext(shutdownCtx) {
		a.logger.Warn("等待账号 WS 记录 worker 退出超时")
	}
	if !a.pendingRenewal.waitContext(shutdownCtx) {
		a.logger.Warn("等待账号迟到续期任务退出超时")
	}
}
