package engine

import (
	"context"
	"fmt"
	"time"
)

// FrequentDisconnectCooldown 是窗口内短连接次数达到 FrequentDisconnectLimit 后暂停重连的时长。
const FrequentDisconnectCooldown = 5 * time.Minute

// longSessionReconnectDelay 是稳定连接结束后重连前的基础等待；加抖动避免多账号同一秒重连。
const longSessionReconnectDelay = time.Second

// shortSessionBackoffSteps 是已注册连接过早结束后，按窗口内短连接次数递增的等待序列。
// 被其他网页版登录互踢或服务端反复断开时，立即重连会形成高频登录请求并放大风控风险。
var shortSessionBackoffSteps = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}

// shortSessionBackoff 返回窗口内第 shortCount 次短连接后的等待时长；frequent 为 true 时进入冷却。
// shortCount 为 0 表示本次连接已经稳定运行，只做短暂带抖动的等待。
func shortSessionBackoff(shortCount int, frequent bool) time.Duration {
	if frequent {
		return withRetryJitter(FrequentDisconnectCooldown)
	}
	if shortCount < 1 {
		return withRetryJitter(longSessionReconnectDelay)
	}
	if shortCount > len(shortSessionBackoffSteps) {
		shortCount = len(shortSessionBackoffSteps)
	}
	return withRetryJitter(shortSessionBackoffSteps[shortCount-1])
}

// sessionEndBackoff 记录一次已注册连接的结束，返回重连前的等待时长、窗口内短连接次数，
// 以及本次是否刚进入频繁断线状态（每段频繁断线期只返回一次 true，供调用方只提醒一次）。
// connected 是本次连接从注册成功到结束的持续时间；连接稳定运行后频繁断线状态清零。
func (a *Account) sessionEndBackoff(connected time.Duration) (time.Duration, int, bool) {
	// frequent 表示 FrequentDisconnectWindow 内的短连接次数已达到上限。
	frequent := a.recordShortDisconnect(connected)
	a.runtimeMu.Lock()
	// shortCount 是窗口内保留的短连接次数；稳定连接后为 0。
	shortCount := len(a.shortDisconnects)
	// override 是测试注入的重连等待函数快照。
	override := a.sessionRetryDelayFn
	// alert 表示本次刚进入频繁断线状态，需要发出唯一一次提醒。
	alert := false
	if connected >= ShortConnectionThreshold {
		a.frequentDisconnectAlerted = false
	} else if frequent && !a.frequentDisconnectAlerted {
		a.frequentDisconnectAlerted = true
		alert = true
	}
	a.runtimeMu.Unlock()
	if override != nil {
		return override(shortCount, frequent), shortCount, alert
	}
	return shortSessionBackoff(shortCount, frequent), shortCount, alert
}

// waitBeforeSessionReconnect 在已注册连接结束后按短连接次数退避；ctx 取消时返回其错误。
// 频繁断线首次达到上限时更新运行状态并发一次提醒；提醒不进入离线周期，避免每次重连都触发恢复通知。
func (a *Account) waitBeforeSessionReconnect(ctx context.Context, connected time.Duration) error {
	// delay、shortCount、alert 分别是本次等待时长、窗口内短连接次数与是否需要提醒。
	delay, shortCount, alert := a.sessionEndBackoff(connected)
	if shortCount >= FrequentDisconnectLimit {
		a.setRuntimeState(RuntimeReconnecting, fmt.Sprintf("消息连接频繁断开，暂停 %d 分钟后自动重连", int(FrequentDisconnectCooldown/time.Minute)))
		a.logger.Warn("WS 连接频繁过早断开，进入重连冷却", "short_disconnects", shortCount, "window", FrequentDisconnectWindow, "cooldown", delay.Round(time.Second))
	} else if shortCount > 0 {
		a.logger.Info("WS 连接过早断开，退避后重连", "short_disconnects", shortCount, "delay", delay.Round(time.Millisecond))
	}
	if alert {
		a.alertEvent(ctx, EventAccountOffline, AlertLevelWarn, "账号消息连接频繁断开，已暂停重连",
			fmt.Sprintf("账号 %s 的闲鱼消息连接在 %d 分钟内有 %d 次不到 %d 秒就断开。常见原因是同一账号在网页版闲鱼或其他工具里同时打开了消息，彼此互相顶下线；也可能是网络不稳定。系统会暂停 %d 分钟后继续自动重连，连接稳定后不再重复提醒。",
				a.CookieID, int(FrequentDisconnectWindow/time.Minute), shortCount, int(ShortConnectionThreshold/time.Second), int(FrequentDisconnectCooldown/time.Minute)))
	}
	return sleepCtx(ctx, delay)
}
