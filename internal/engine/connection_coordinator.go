package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/logging"
	"xianyu-go/internal/xianyu/egress"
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
	ctx = mtop.WithAccountScope(ctx, a.CookieID) // 声明出站账号作用域：派生的 MTOP/续期请求按该账号绑定的代理出站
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
		// enabled、statusErr 是账号当前启用状态及等待被取消的原因；数据库瞬时故障不会被当成“已禁用”。
		enabled, statusErr := c.waitAccountStatus(ctx)
		if statusErr != nil {
			return statusErr
		}
		if !enabled {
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

		// endErr 是连接结束处理结果：errStopConnectionLoop 表示正常退出，其余非 nil 为等待被取消。
		if endErr := c.handleSessionEnd(ctx, session, expiresAt); endErr != nil {
			if errors.Is(endErr, errStopConnectionLoop) {
				return nil
			}
			return endErr
		}
	}
}

// handleSessionEnd 按已注册连接 session 的结束原因更新状态并在重连前退避；expiresAt 仅用于轮换日志。
// 返回 nil 表示调用方应立即开始下一轮连接；errStopConnectionLoop 表示账号循环正常退出；
// 其他错误是退避等待被取消的原因。
func (c *connectionCoordinator) handleSessionEnd(ctx context.Context, session connectionSessionResult, expiresAt time.Time) error {
	// a 是协调器拥有的账号 facade。
	a := c.account
	// 连接结束：每一轮都会清掉本次连接专用 token，下一轮重新调用 Token API。
	// 只有主动轮换立即重连；其余结束都按连接持续时间退避，避免互踢或服务端
	// 反复断开时形成高频登录请求。
	if session.Rotated {
		a.logger.Info("WS Token 到达提前轮换时间，正在重新获取 Token", "expires_at", expiresAt, "remaining", time.Until(expiresAt).Round(time.Second))
		a.clearConnectionToken(ctx)
		a.setRuntimeState(RuntimeReconnecting, "WS Token 即将到期，正在主动轮换")
		return nil
	}
	if ws.IsConnectLimitError(session.ReceiveErr) {
		a.clearConnectionToken(ctx)
		// reason 是服务端移除会话时记录给用户与通知的认证失效原因。
		reason := "消息会话已被服务端移除"
		a.setRuntimeState(RuntimeAuthExpired, reason)
		a.notifyOffline(ctx, reason)
		return errStopConnectionLoop
	}
	if ws.IsAuthenticationError(session.ReceiveErr) {
		// 官网把 /push/kickout 转成 UNCONNECTED，页面监听器随后立即
		// reConnect，并由 authTokenCallback 获取新的连接凭证。
		a.clearConnectionToken(ctx)
		a.setRuntimeState(RuntimeReconnecting, "消息会话被服务端踢下线，正在重新连接")
		a.logger.Warn("WS 会话被服务端踢下线", "err", session.ReceiveErr, "connected_duration", session.ConnectedDuration.Round(time.Second))
		return a.waitBeforeSessionReconnect(ctx, session.ConnectedDuration)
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
		return a.waitBeforeSessionReconnect(ctx, session.ConnectedDuration)
	}

	if isEstablishedNetworkError(receiveErr) || errors.Is(receiveErr, context.Canceled) {
		a.clearConnectionToken(ctx)
		a.setRuntimeState(RuntimeReconnecting, "网络连接已断开，正在重新连接")
		a.logger.Warn("WS 网络连接结束", "err", receiveErr, "connected_duration", session.ConnectedDuration.Round(time.Second), "heartbeat_err", session.HeartbeatErr)
		// 官网页面在 CONN_UNCONNECTED 后立即 reConnect；这里对过早断开的连接
		// 额外退避，稳定连接只等待约 1 秒。
		return a.waitBeforeSessionReconnect(ctx, session.ConnectedDuration)
	}

	// 其他已经建立后的非认证错误同样进入 UNCONNECTED；不升级为
	// 密码登录或永久禁用，只按连接持续时间退避。
	a.clearConnectionToken(ctx)
	a.setRuntimeState(RuntimeReconnecting, "消息连接已断开，正在重新连接")
	a.logger.Warn("WS 连接结束", "err", receiveErr, "heartbeat_err", session.HeartbeatErr)
	return a.waitBeforeSessionReconnect(ctx, session.ConnectedDuration)
}

// errStopConnectionLoop 表示连接结束后账号循环应正常退出（如服务端移除会话）。
var errStopConnectionLoop = errors.New("停止账号连接循环")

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
	if errors.Is(openErr, egress.ErrProxyUnavailable) && ctx.Err() == nil { // 账号被停止或重启时的取消不是代理故障，不发告警
		// 账号绑定的代理不可用：不回落直连，也不当作凭证失效；立即发一次专用告警后按拨号退避重试。
		a.setRuntimeState(RuntimeReconnecting, proxyUnavailableState)
		a.notifyProxyUnavailable(ctx, openErr)
		return sleepCtx(ctx, a.dialRetryDelay())
	}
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

// waitAccountStatus 读取账号启用状态；账号不存在按停用处理。数据库读取失败时按拨号退避持续重试，
// 避免一次瞬时故障让启用中的账号永久退出连接循环；仅 ctx 取消时返回错误。
func (c *connectionCoordinator) waitAccountStatus(ctx context.Context) (bool, error) {
	// a 是当前连接协调器绑定的账号 facade。
	a := c.account
	for // failures 是本次等待内连续读取失败的次数，决定退避时长。
	failures := 1; ; failures++ {
		// enabled、err 保存启用状态及读取失败原因。
		enabled, err := a.store.Cookies.Status(ctx, a.CookieID)
		if err == nil {
			return enabled, nil
		}
		if errors.Is(err, db.ErrNotFound) {
			return false, nil
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		a.logger.Warn("读取账号启用状态失败，稍后重试", "failures", failures, "err", err)
		// sleepErr 表示退避等待被账号停止取消。
		if sleepErr := sleepCtx(ctx, a.statusRetryDelay(failures)); sleepErr != nil {
			return false, sleepErr
		}
	}
}

// prepareRun 建立账号生命周期、记录 worker 并执行首次 API 续期；返回 false 表示账号已禁用。
func (c *connectionCoordinator) prepareRun(ctx context.Context, cancel context.CancelFunc) (bool, error) {
	// a 是当前连接协调器绑定的账号 facade；生命周期只能在它完整构造后开始。
	a := c.account
	if !a.lifecycle.start(ctx, cancel) {
		return false, context.Canceled
	}
	if a.store != nil && a.store.Cookies != nil {
		// enabled、statusErr 是账号启用状态及等待被取消的原因。
		enabled, statusErr := c.waitAccountStatus(ctx)
		if statusErr != nil {
			return false, statusErr
		}
		if !enabled {
			a.logger.Info("账号在启动续期前已禁用")
			return false, nil
		}
	}
	// 风控阻断必须在启动续期和 Token 请求之前检查：续期后重启、进程重启都不得再次请求平台。
	if blockMessage := a.tokenRiskBlockMessage(ctx, time.Now()); blockMessage != "" {
		a.logger.Warn("消息 Token 风控阻断未解除，本次启动不请求平台", "reason", blockMessage)
		a.setRuntimeState(RuntimeVerificationRequired, blockMessage)
		return false, nil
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
	a.loginRequiredNotified = false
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
	if mtop.IsRiskVerificationErr(tokenErr) {
		a.logger.Warn("闲鱼要求安全验证，停止本次消息登录", "err", tokenErr)
		// risk、recorded 是持久化后的阻断记录；未装配或写入失败时沿用原有提示，不影响本次退出。
		risk, recorded := a.recordTokenRiskFailure(ctx, time.Now())
		if recorded && risk.HardBlocked {
			// message 同时用于运行状态与严重告警，说明阻断原因和解除方式。
			message := fmt.Sprintf("闲鱼连续 %d 次要求安全验证，已停止自动重连。请在网页版闲鱼通过验证后更新 Cookie，或扫码登录，或停用后重新启用账号", risk.Fails)
			a.setRuntimeState(RuntimeVerificationRequired, message)
			a.alertEvent(ctx, EventSecurityVerification, AlertLevelCritical, "风控连续失败，已停止自动重连", message+"。在此之前续期和服务重启都不会再请求闲鱼。")
			return false, tokenErr
		}
		// body 是首次风控的提醒正文；持久化成功时补充冷却期内不会自动重试的说明。
		body := "账号触发闲鱼风控验证（滑块/人脸等），重新扫码无效；请在网页版闲鱼通过风控后，复制 token 请求里的 Cookie 粘贴到账号设置。"
		if recorded {
			body += fmt.Sprintf("%d 分钟内续期和服务重启都不会自动重连；再次触发风控将停止自动重连，直到你手动处理。", int(tokenRiskCooldown/time.Minute))
		}
		a.alertEvent(ctx, EventSecurityVerification, AlertLevelWarn, "闲鱼要求安全验证", body)
		return false, tokenErr
	}
	if mtop.IsSessionExpiredErr(tokenErr) {
		// reason 是登录态恢复期间写入运行状态与通知的用户可见原因。
		reason := "登录凭证已失效，正在立即续期"
		a.logger.Warn("token API 检测到 Session 过期，停止重试并开始即时续期", "err", tokenErr)
		a.clearTokenCache(ctx)
		a.setRuntimeState(RuntimeReconnecting, reason)
		a.notifyRecoveringOffline(ctx, reason+"："+errString(tokenErr))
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
	if errors.Is(tokenErr, egress.ErrProxyUnavailable) && ctx.Err() == nil { // 账号被停止或重启时的取消不是代理故障，不发告警
		// 代理故障与 Cookie 无关：保留凭证，不触发续期或重新扫码，等待代理恢复。
		a.setRuntimeState(RuntimeReconnecting, proxyUnavailableState)
		a.notifyProxyUnavailable(ctx, tokenErr)
		// sleepErr 保存 sleepCtx 的返回值。
		if sleepErr := sleepCtx(ctx, a.tokenRetryDelay()); sleepErr != nil {
			return false, sleepErr
		}
		return true, nil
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
