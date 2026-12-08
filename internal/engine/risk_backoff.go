package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

// 风控退避参数：
// 触发平台安全验证后，如果只依赖内存态记录冷却并在 60 秒后重启账号重试，
// 账号启停或短暂重连就会清零冷却状态并持续高频触发验证，进一步拉高风控评分。
//
// 本机制把冷却状态持久化到 system_settings：第 1 次失败静默冷却 30 分钟后再试，
// 连续第 2 次失败直接停用账号并推送告警交人工处理，不再继续自动重试。
const (
	// riskCooldownBase 首次风控失败后的冷却时长。
	riskCooldownBase = 30 * time.Minute
	// riskFailureCap 允许的连续风控失败次数，达到即停机等待人工介入。
	riskFailureCap = 2
	// riskStateKeyPrefix 冷却状态的设置键前缀，按账号隔离。
	riskStateKeyPrefix = "risk.token_cooldown."

	// riskStateReadTimeout 单次读取冷却状态的最长等待，避免拖慢连接主循环。
	riskStateReadTimeout = 3 * time.Second
)

// riskBackoffState 是持久化的 token 风控退避状态。
type riskBackoffState struct {
	// Fails 是连续风控失败次数，成功一次即清零。
	Fails int `json:"fails"`
	// LastAt 是最近一次风控失败的 Unix 秒。
	LastAt int64 `json:"last_at"`
	// NextTryAt 是允许再次请求 token 的 Unix 秒。
	NextTryAt int64 `json:"next_try_at"`
}

// riskDelayFor 返回第 fails 次风控失败后的冷却时长。
// 达到停机阈值返回 0，表示不再安排自动重试。
func riskDelayFor(fails int) time.Duration {
	if fails <= 0 || fails >= riskFailureCap {
		return 0
	}
	return riskCooldownBase
}

// riskStateKey 返回当前账号的冷却状态键。
func (a *Account) riskStateKey() string {
	return riskStateKeyPrefix + a.CookieID
}

// loadRiskBackoff 读取持久化冷却状态；读不到或解析失败时按零值处理，不阻断连接流程。
// ctx 必须由账号生命周期派生，本函数只在其上叠加有限读取预算。
func (a *Account) loadRiskBackoff(ctx context.Context) riskBackoffState {
	// st 是当前账号的冷却状态，默认零值表示从未失败。
	var st riskBackoffState
	if a == nil || a.store == nil || a.store.Settings == nil {
		return st
	}
	// readCtx、cancel 限制单次读取时长，避免数据库抖动拖住主循环。
	readCtx, cancel := context.WithTimeout(ctx, riskStateReadTimeout)
	defer cancel()
	// raw、err 保存数据库里序列化的冷却状态文本与读取错误。
	raw, err := a.store.Settings.Get(readCtx, a.riskStateKey())
	if err != nil || raw == "" {
		return st
	}
	if // jsonErr 保存退避状态 JSON 解析错误。
	jsonErr := json.Unmarshal([]byte(raw), &st); jsonErr != nil {
		return riskBackoffState{}
	}
	return st
}

// saveRiskBackoff 持久化冷却状态；失败只记录日志，不影响账号继续运行。
func (a *Account) saveRiskBackoff(ctx context.Context, st riskBackoffState) {
	if a == nil || a.store == nil || a.store.Settings == nil {
		return
	}
	// writeCtx、cancel 限制单次写入时长。
	writeCtx, cancel := context.WithTimeout(ctx, riskStateReadTimeout)
	defer cancel()
	// raw、err 保存退避状态编码结果与序列化错误。
	raw, err := json.Marshal(st)
	if err != nil {
		return
	}
	if // err 保存持久化风控冷却状态的写入错误。
	err := a.store.Settings.Set(writeCtx, a.riskStateKey(), string(raw)); err != nil {
		a.logger.Warn("保存 token 风控冷却状态失败", "account", a.CookieID, "err", err)
	}
}

// riskCooldownRemaining 返回距离下次允许请求 token 的剩余时长。
func (a *Account) riskCooldownRemaining(ctx context.Context) time.Duration {
	// st 保存已持久化的账号冷却快照。
	st := a.loadRiskBackoff(ctx)
	if st.NextTryAt <= 0 {
		return 0
	}
	// remaining 保存距离下次允许尝试 token 刷新的剩余时长。
	remaining := time.Until(time.Unix(st.NextTryAt, 0))
	if remaining < 0 {
		return 0
	}
	return remaining
}

// noteRiskFailure 记录一次风控失败并计算下一次允许尝试的时间。
// 返回累计失败次数与本次冷却时长。
func (a *Account) noteRiskFailure(ctx context.Context) (int, time.Duration) {
	// st 保存读取并累加前的账号冷却快照。
	st := a.loadRiskBackoff(ctx)
	st.Fails++
	st.LastAt = time.Now().Unix()
	// wait 保存本次失败对应的冷却等候时长。
	wait := riskDelayFor(st.Fails)
	st.NextTryAt = time.Now().Add(wait).Unix()
	a.saveRiskBackoff(ctx, st)
	return st.Fails, wait
}

// clearRiskBackoff 在 token 成功获取后清零冷却状态。
func (a *Account) clearRiskBackoff(ctx context.Context) {
	// st 保存清零前读取的现有冷却状态快照。
	st := a.loadRiskBackoff(ctx)
	if st.Fails == 0 && st.NextTryAt == 0 {
		return
	}
	a.saveRiskBackoff(ctx, riskBackoffState{})
}

// riskStopActive 报告账号是否已因风控连续失败被自动停用。
func (a *Account) riskStopActive() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.riskStopped
}

// resetRiskStop 清掉停机标记；只在账号被人工重新启用、准备重新连接时调用。
func (a *Account) resetRiskStop() {
	a.mu.Lock()
	// stopped 记录重置前账号是否曾处于风控停机态。
	stopped := a.riskStopped
	a.riskStopped = false
	a.mu.Unlock()
	if stopped {
		a.logger.Info("账号已被人工重新启用，重置风控停机标记", "account", a.CookieID)
	}
}

// stopForRisk 在风控连续失败达上限时停机：先停用账号再告警，
// 保证告警之后不会再有自动请求打向平台。冷却状态一并清空，
// 让下次人工启用按全新一轮处理，而不是被旧冷却挡住。
func (a *Account) stopForRisk(ctx context.Context, fails int) {
	a.mu.Lock()
	a.riskStopped = true
	a.mu.Unlock()
	// 先停用账号：后续任何启动入口都会被 enabled=0 拦住，不再申请凭证。
	if a.store != nil && a.store.Cookies != nil {
		if // err 保存风控停机时写库停用账号的错误。
		err := a.store.Cookies.SetStatusWithReason(ctx, a.CookieID, false, "risk"); err != nil {
			a.logger.Error("风控停机时停用账号失败", "account", a.CookieID, "err", err)
		}
	}
	a.clearRiskBackoff(ctx)
	a.setRuntimeState(RuntimeVerificationRequired,
		fmt.Sprintf("风控连续 %d 次，账号已自动停用，等待人工处理", fails))
	a.logger.Error("token 风控连续失败，已停用账号并停止自动重试",
		"account", a.CookieID, "fails", fails)
	a.alertEvent(ctx, EventSecurityVerification, AlertLevelCritical,
		fmt.Sprintf("账号 %s 已自动停用（风控连续 %d 次）", a.CookieID, fails),
		"闲鱼连续要求安全验证，系统已停止全部自动重试并停用该账号，不会再向平台发起任何请求。"+
			"请先用手机闲鱼 App 正常使用一段时间确认恢复，再到后台手动启用账号；启用后重新计数，再失败 2 次会再次停机。")
}

// errRiskWaitAborted 表示冷却等待期间账号被停用，调用方应干净退出主循环而不是当作错误上报。
var errRiskWaitAborted = errors.New("风控冷却等待被账号停用中断")

// riskWaitSlice 是冷却等待的单片时长；切片等待让取消与「停用账号」能在一分钟内生效。
const riskWaitSlice = time.Minute

// humanDuration 把时长格式化成便于阅读的中文描述，用于运行状态与日志。
func humanDuration(d time.Duration) string {
	if d <= 0 {
		return "0 秒"
	}
	if d >= time.Hour {
		// minutes 向上取整，避免出现「0 分钟」。
		minutes := int(math.Ceil(d.Minutes()))
		if minutes%60 == 0 {
			return fmt.Sprintf("%d 小时", minutes/60)
		}
		return fmt.Sprintf("%d 小时 %d 分钟", minutes/60, minutes%60)
	}
	return fmt.Sprintf("%d 分钟", int(math.Ceil(d.Minutes())))
}

// riskParkSleep 在冷却期内静默等待，不发起任何平台请求。
// 等待按分钟切片，每片结束后检查账号是否仍启用；ctx 取消或被停用时立即返回。
func (a *Account) riskParkSleep(ctx context.Context, wait time.Duration) error {
	if wait <= 0 {
		return nil
	}
	// deadline 是本轮风控冷却结束的目标时刻。
	deadline := time.Now().Add(wait)
	for {
		// 取消优先于停用判断，避免把上下文取消误报成账号停用。
		if err := ctx.Err(); err != nil {
			return err
		}
		// 先判账号状态再睡，已停用的账号无需白等一个切片。
		if a.store != nil && a.store.Cookies != nil && !a.store.Cookies.GetStatus(ctx, a.CookieID) {
			if // err 保存停用检查期间检测到的上下文取消原因。
			err := ctx.Err(); err != nil {
				return err
			}
			return errRiskWaitAborted
		}
		// remaining 保存距离冷却结束截止时刻的剩余等待时长。
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		// step 是本次切片等待的时间长度，受 riskWaitSlice 限制。
		step := remaining
		if step > riskWaitSlice {
			step = riskWaitSlice
		}
		if // err 保存本轮切片睡眠被上下文取消的原因。
		err := sleepCtx(ctx, step); err != nil {
			return err
		}
	}
}

// parkRiskCooldown 在风控冷却期内静默等待：只更新运行状态，不发起任何平台请求。
// 冷却期间运行状态保持 RuntimeVerificationRequired，让界面如实反映「需要人工验证」，
// 而不是被伪装成普通重连。
// 返回 errRiskWaitAborted 表示等待期间账号被停用，调用方应干净退出而不是报错。
func (a *Account) parkRiskCooldown(ctx context.Context, wait time.Duration, reason string) error {
	// 先按验证态上报一次，再进入静默等待；消息里带上预计自动重试时间。
	a.setRuntimeState(RuntimeVerificationRequired, fmt.Sprintf("%s，%s后自动重试", reason, humanDuration(wait)))
	a.logger.Info("风控冷却等待开始",
		"account", a.CookieID, "reason", reason, "wait", wait.Round(time.Second).String())
	// park 是实际等待实现；测试可替换为立即返回以便观察冷却时长。
	a.runtimeMu.Lock()
	// park 保存从运行时状态读取的冷却等待实现函数。
	park := a.riskParkFn
	a.runtimeMu.Unlock()
	if park == nil {
		park = a.riskParkSleep
	}
	// parkErr 保存等待被取消、超时或账号停用的原因。
	parkErr := park(ctx, wait)
	if parkErr == nil {
		a.setRuntimeState(RuntimeReconnecting, reason+"已结束，正在重新连接")
	}
	return parkErr
}
