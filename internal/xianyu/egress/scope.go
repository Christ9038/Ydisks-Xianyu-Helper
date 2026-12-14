package egress

import (
	"context"
	"errors"
	"fmt"
)

// accountScopeKey 是上下文中携带本地账号 ID 的私有键，避免与其他包的键冲突。
type accountScopeKey struct{}

// ErrAccountScopeMissing 表示请求带有账号 Cookie 却没有声明所属账号，而当前存在代理绑定。
//
// 这类请求无法确认应走哪条出口，按失败即停拒绝，绝不直连；它同时满足 errors.Is(err, ErrProxyUnavailable)，
// 因此上层按“代理不可用”处理（不当作凭证失效）。出现该错误说明有调用点漏标账号作用域，应当修复调用点。
var ErrAccountScopeMissing = fmt.Errorf("%w: 请求未声明所属账号，无法确认出口", ErrProxyUnavailable)

// WithAccount 返回携带本地账号 ID（cookies.id）的上下文，出站路由据此选择该账号绑定的代理。
//
// accountID 为空时原样返回 ctx；已带账号标记的上下文被再次标记时以最内层为准。
func WithAccount(ctx context.Context, accountID string) context.Context {
	if accountID == "" {
		return ctx
	}
	return context.WithValue(ctx, accountScopeKey{}, accountID)
}

// AccountFrom 返回上下文声明的本地账号 ID；未声明时返回空串。
func AccountFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	// id 是上下文中保存的账号 ID。
	id, _ := ctx.Value(accountScopeKey{}).(string)
	return id
}

// blockedError 构造账号被隔离时的失败即停错误，文本只含固定原因类别，不含凭证。
func blockedError(reason string) error {
	return errors.Join(ErrProxyUnavailable, fmt.Errorf("账号出站已暂停: %s", reason))
}
