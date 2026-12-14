// Package egresstest 提供只供测试使用的出站路由夹具：安装一个“存在代理绑定”的严格解析器，
// 使生产路径上任何漏标账号作用域（egress.WithAccount / mtop.WithAccountScope）的 Cookie 请求在现有测试中立即失败。
package egresstest

import (
	"net/http"

	"xianyu-go/internal/xianyu/egress"
)

// strictResolver 声称存在代理绑定，但所有带账号标记的请求都按未绑定处理（直连）；用于暴露漏标而不改变其他行为。
type strictResolver struct{}

// TransportForAccount 把任何账号都视为未绑定，请求继续走直连（或测试注入的传输）。
func (strictResolver) TransportForAccount(string) (http.RoundTripper, bool, error) {
	return nil, false, nil
}

// AnyBound 恒为 true：使“带 Cookie 却未声明账号”的请求被拒绝。
func (strictResolver) AnyBound() bool { return true }

// InstallStrict 安装严格解析器；在包的 TestMain 中调用，进程内全部测试共享。
func InstallStrict() { egress.InstallResolver(strictResolver{}) }
