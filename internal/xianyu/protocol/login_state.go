package protocol

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
)

// rotatingCookieNames 是平台响应会自动轮换、不能证明用户已重新登录的 Cookie：MTOP 签名令牌、风控放行票据和设备指纹。
var rotatingCookieNames = []string{"_m_h5_c", "_m_h5_tk", "_m_h5_tk_enc", "x5sec", "x5secdata", "isg", "l", "tfstk", "cna", "mtop_partitioned_detect"}

// signingCookieNames 是 MTOP 响应会自行换发的签名令牌及附属 Cookie；它们变化不代表用户处理过风控。
var signingCookieNames = []string{"_m_h5_c", "_m_h5_tk", "_m_h5_tk_enc", "mtop_partitioned_detect"}

// RiskStateDigest 返回 cookiesStr 忽略签名令牌轮换后的稳定摘要，用于判断风控后凭证是否真的更新。
// 与 LoginStateDigest 不同，风控放行票据（x5sec）和设备指纹参与比较：通过验证后更新 Cookie 应能改变摘要。
func RiskStateDigest(cookiesStr string) string {
	return cookieDigestWithout(cookiesStr, signingCookieNames)
}

// LoginStateDigest 返回 cookiesStr 中登录态 Cookie 的稳定摘要，忽略顺序和自动轮换项。
// 摘要不变表示账号没有重新登录或续期；结果不含凭证明文，只用于比较。
func LoginStateDigest(cookiesStr string) string {
	return cookieDigestWithout(cookiesStr, rotatingCookieNames)
}

// cookieDigestWithout 返回 cookiesStr 去掉 ignored 中的 Cookie 后的稳定摘要，忽略顺序且不含明文。
func cookieDigestWithout(cookiesStr string, ignored []string) string {
	// values 是去掉忽略项后参与比较的 Cookie。
	values := TransCookies(cookiesStr)
	// name 是不参与比较的 Cookie 名。
	for _, name := range ignored {
		delete(values, name)
	}
	// digest 按键名顺序累积名称与值；%q 使边界无歧义。
	digest := sha256.New()
	// name 是当前参与摘要的 Cookie 名。
	for _, name := range slices.Sorted(maps.Keys(values)) {
		digest.Write(fmt.Appendf(nil, "%q=%q;", name, values[name]))
	}
	return fmt.Sprintf("%x", digest.Sum(nil))
}
