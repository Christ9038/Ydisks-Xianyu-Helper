package egress

import "context"

// dialHintKey 是请求上下文里保存拨号地址覆盖的私有键，避免与其他包的上下文键冲突。
type dialHintKey struct{}

// dialHint 描述只对某一个目标地址生效的拨号替换。
type dialHint struct {
	// target 是传输层计算出的原始目标地址（host:port）。
	target string
	// dial 是实际要连接的地址（IP:port）；TLS 的 ServerName 仍取原始目标的域名，因此证书校验不受影响。
	dial string
}

// WithDialHint 返回一个上下文：当传输层需要拨号 target 时改为连接 dial。
//
// 用途是同一域名的主线地址连接失败后改连该域名的其他 IP，出口线路、账号代理选择和出口 IP 都不变；
// 只影响拨号目标，不改变 Host 头、SNI、Cookie 或节流节拍。
func WithDialHint(ctx context.Context, target, dial string) context.Context {
	if target == "" || dial == "" {
		return ctx
	}
	return context.WithValue(ctx, dialHintKey{}, dialHint{target: target, dial: dial})
}

// DialAddress 返回 ctx 中对 target 的拨号覆盖地址；没有覆盖或目标不匹配时返回空串，调用方按原地址拨号。
func DialAddress(ctx context.Context, target string) string {
	// hint、ok 是当前上下文里的拨号覆盖及其是否存在。
	hint, ok := ctx.Value(dialHintKey{}).(dialHint)
	if !ok || hint.target != target {
		return ""
	}
	return hint.dial
}
