package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// AccountTokenRisk 是单个账号消息 Token 风控阻断的持久化事实；不包含任何 Cookie、Token 或凭证内容。
type AccountTokenRisk struct {
	// CookieID 是被阻断的账号标识。
	CookieID string
	// Fails 是自上次成功获取消息 Token 以来连续触发风控验证的次数。
	Fails int
	// LastFailedAt 是最近一次风控失败的 Unix 秒。
	LastFailedAt int64
	// NextTryAt 是自动启动允许再次请求消息 Token 的最早 Unix 秒；0 表示没有时间冷却。
	NextTryAt int64
	// HardBlocked 表示连续风控已达上限，只有用户手动操作（启用、更新 Cookie、扫码登录）才能解除。
	HardBlocked bool
}

// AccountTokenRisks 读写 account_token_risk 表；只供账号运行时和用户主动操作的解除路径使用。
// 同一账号的写入由该账号唯一的运行实例串行完成，解除操作在重启前执行，因此不需要额外的行锁。
type AccountTokenRisks struct {
	// DB 是与其他仓储共享的数据库连接池，生命周期由 Store 拥有。
	DB *sql.DB
	// Dialect 决定 upsert 子句的方言写法。
	Dialect Dialect
}

// Get 返回账号当前的风控阻断记录；没有记录时 found 为 false，表示从未阻断或已解除。
func (r *AccountTokenRisks) Get(ctx context.Context, cookieID string) (AccountTokenRisk, bool, error) {
	// risk 保存查询到的阻断记录；hardBlocked 以整数读取以兼容三种方言的布尔表示。
	risk := AccountTokenRisk{CookieID: cookieID}
	// hardBlocked 是数据库中 0/1 形式的硬阻断标记。
	var hardBlocked int
	// err 保存单行查询错误；sql.ErrNoRows 表示没有阻断记录。
	err := r.DB.QueryRowContext(ctx,
		`SELECT fails, last_failed_at, next_try_at, hard_blocked FROM account_token_risk WHERE cookie_id=?`,
		cookieID).Scan(&risk.Fails, &risk.LastFailedAt, &risk.NextTryAt, &hardBlocked)
	if errors.Is(err, sql.ErrNoRows) {
		return AccountTokenRisk{}, false, nil
	}
	if err != nil {
		return AccountTokenRisk{}, false, err
	}
	risk.HardBlocked = hardBlocked != 0
	return risk, true, nil
}

// Save 覆盖写入账号的风控阻断记录；账号不存在时由外键拒绝写入。
func (r *AccountTokenRisks) Save(ctx context.Context, risk AccountTokenRisk) error {
	if strings.TrimSpace(risk.CookieID) == "" {
		return errors.New("cookie_id 不能为空")
	}
	// hardBlocked 把布尔标记转换为三种方言都支持的 0/1 整数。
	hardBlocked := 0
	if risk.HardBlocked {
		hardBlocked = 1
	}
	// err 保存 upsert 执行错误。
	_, err := r.DB.ExecContext(ctx,
		`INSERT INTO account_token_risk (cookie_id, fails, last_failed_at, next_try_at, hard_blocked, updated_at)
		 VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP)`+
			dialectUpsert(r.Dialect, []string{"cookie_id"}, map[string]string{
				"fails":          "excluded.fails",
				"last_failed_at": "excluded.last_failed_at",
				"next_try_at":    "excluded.next_try_at",
				"hard_blocked":   "excluded.hard_blocked",
				"updated_at":     "CURRENT_TIMESTAMP",
			}),
		risk.CookieID, risk.Fails, risk.LastFailedAt, risk.NextTryAt, hardBlocked)
	return err
}

// Clear 删除账号的风控阻断记录；记录不存在时同样视为成功，便于成功获取 Token 和用户解除时幂等调用。
func (r *AccountTokenRisks) Clear(ctx context.Context, cookieID string) error {
	// err 保存删除语句执行错误。
	_, err := r.DB.ExecContext(ctx, `DELETE FROM account_token_risk WHERE cookie_id=?`, cookieID)
	return err
}
