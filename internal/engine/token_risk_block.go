// token_risk_block.go 持久化消息 Token 风控阻断（#172）。
//
// 首次风控后账号运行实例照旧退出；此外把阻断写入 account_token_risk，使 30 分钟内的
// 续期后重启、进程重启等自动启动在任何平台请求之前直接结束，不再撞风控。冷却过后自动启动
// 允许再试一次；自上次成功获取 Token 以来连续第 2 次风控即硬阻断，自动启动全部放弃，
// 只有用户手动启用账号、更新 Cookie 或扫码登录才会解除（见 account.Manager.RestartForUser）。

package engine

import (
	"context"
	"fmt"
	"math"
	"time"

	"xianyu-go/internal/db"
)

const (
	// tokenRiskCooldown 是首次风控后禁止自动启动再次请求消息 Token 的时长。
	tokenRiskCooldown = 30 * time.Minute
	// tokenRiskHardBlockFails 是进入硬阻断所需的连续风控次数。
	tokenRiskHardBlockFails = 2
	// tokenRiskStoreTimeout 是单次读写阻断记录的数据库预算，避免数据库抖动拖住账号启动或退出。
	tokenRiskStoreTimeout = 3 * time.Second
)

// tokenRiskStore 返回风控阻断仓储；离线测试或未装配数据库时返回 nil，此时阻断功能整体跳过。
func (a *Account) tokenRiskStore() *db.AccountTokenRisks {
	if a == nil || a.store == nil {
		return nil
	}
	return a.store.TokenRisks
}

// tokenRiskBlockMessage 在账号启动前读取阻断记录；返回非空文本表示本次自动启动必须放弃，文本用于运行状态展示。
// 读库失败时放行并记录日志：数据库不可用时账号其他功能同样无法工作，不应因此永久卡住启动。
func (a *Account) tokenRiskBlockMessage(ctx context.Context, now time.Time) string {
	// risks 是阻断仓储；为空表示未装配持久化。
	risks := a.tokenRiskStore()
	if risks == nil {
		return ""
	}
	// readCtx、cancel 为本次读取叠加有限预算，ctx 取消时同样立即返回。
	readCtx, cancel := context.WithTimeout(ctx, tokenRiskStoreTimeout)
	defer cancel()
	// risk、found、err 是阻断记录、是否存在与读取错误。
	risk, found, err := risks.Get(readCtx, a.CookieID)
	if err != nil {
		a.logger.Warn("读取消息 Token 风控阻断记录失败，按未阻断处理", "err", err)
		return ""
	}
	if !found {
		return ""
	}
	if risk.HardBlocked {
		return fmt.Sprintf("闲鱼连续 %d 次要求安全验证，已停止自动重连。请在网页版闲鱼通过验证后更新 Cookie，或扫码登录，或停用后重新启用账号", risk.Fails)
	}
	// nextTry 是允许自动启动再次请求 Token 的时刻。
	nextTry := time.Unix(risk.NextTryAt, 0)
	if now.Before(nextTry) {
		// minutes 是向上取整的剩余冷却分钟数；用相对时长展示，避免服务端时区与用户不一致。
		minutes := int(math.Ceil(nextTry.Sub(now).Minutes()))
		return fmt.Sprintf("闲鱼要求安全验证，风控冷却中，约 %d 分钟内不会自动重连。通过验证后更新 Cookie、扫码登录或重新启用账号可立即重试", minutes)
	}
	return ""
}

// recordTokenRiskFailure 记录一次消息 Token 风控失败并返回更新后的记录；未装配持久化或写入失败时 ok 为 false。
// 调用方只在账号运行循环内调用，同一账号同一时刻最多一个写入者。
func (a *Account) recordTokenRiskFailure(ctx context.Context, now time.Time) (db.AccountTokenRisk, bool) {
	// risks 是阻断仓储；为空表示未装配持久化。
	risks := a.tokenRiskStore()
	if risks == nil {
		return db.AccountTokenRisk{}, false
	}
	// storeCtx、cancel 为读改写叠加有限预算。
	storeCtx, cancel := context.WithTimeout(ctx, tokenRiskStoreTimeout)
	defer cancel()
	// risk、err 是已有记录与读取错误；读取失败时无法判断是否连续，按首次处理以免误判硬阻断。
	risk, _, err := risks.Get(storeCtx, a.CookieID)
	if err != nil {
		a.logger.Warn("读取消息 Token 风控阻断记录失败，按首次风控记录", "err", err)
		risk = db.AccountTokenRisk{}
	}
	risk.CookieID = a.CookieID
	risk.Fails++
	risk.LastFailedAt = now.Unix()
	if risk.Fails >= tokenRiskHardBlockFails {
		risk.HardBlocked = true
		risk.NextTryAt = 0
	} else {
		risk.NextTryAt = now.Add(tokenRiskCooldown).Unix()
	}
	if // saveErr 是写入阻断记录失败的原因。
	saveErr := risks.Save(storeCtx, risk); saveErr != nil {
		a.logger.Warn("保存消息 Token 风控阻断记录失败", "err", saveErr)
		return db.AccountTokenRisk{}, false
	}
	return risk, true
}

// clearTokenRiskBlock 在成功获取消息 Token 后删除阻断记录，使下一次风控重新从第 1 次计数。
func (a *Account) clearTokenRiskBlock(ctx context.Context) {
	// risks 是阻断仓储；为空表示未装配持久化。
	risks := a.tokenRiskStore()
	if risks == nil {
		return
	}
	// clearCtx、cancel 为删除叠加有限预算。
	clearCtx, cancel := context.WithTimeout(ctx, tokenRiskStoreTimeout)
	defer cancel()
	if // err 是删除阻断记录失败的原因；失败只记日志，下次成功获取 Token 时会再次尝试删除。
	err := risks.Clear(clearCtx, a.CookieID); err != nil {
		a.logger.Warn("清除消息 Token 风控阻断记录失败", "err", err)
	}
}
