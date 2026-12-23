package protocol

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
)

// rotatingCookieNames 是平台响应会自动轮换、不能证明用户已重新登录的 Cookie：MTOP 签名令牌、风控放行票据和设备指纹。
var rotatingCookieNames = []string{"_m_h5_c", "_m_h5_tk", "_m_h5_tk_enc", "x5sec", "x5secdata", "isg", "l", "tfstk", "cna", "mtop_partitioned_detect"}

// LoginStateDigest 返回 cookiesStr 中登录态 Cookie 的稳定摘要，忽略顺序和自动轮换项。
// 摘要不变表示账号没有重新登录或续期；结果不含凭证明文，只用于比较。
func LoginStateDigest(cookiesStr string) string {
	// values 是去掉自动轮换项后的登录态 Cookie。
	values := TransCookies(cookiesStr)
	// name 是不参与比较的 Cookie 名。
	for _, name := range rotatingCookieNames {
		delete(values, name)
	}
	// digest 按键名顺序累积名称与值；%q 使边界无歧义。
	digest := sha256.New()
	// name 是当前登录态 Cookie 名。
	for _, name := range slices.Sorted(maps.Keys(values)) {
		digest.Write(fmt.Appendf(nil, "%q=%q;", name, values[name]))
	}
	return fmt.Sprintf("%x", digest.Sum(nil))
}
