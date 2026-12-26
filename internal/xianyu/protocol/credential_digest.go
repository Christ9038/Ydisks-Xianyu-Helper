package protocol

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"xianyu-go/internal/xianyu/cookierefresh"
)

// verificationCookieName 是通过平台安全验证后换发的放行票据。
const verificationCookieName = "x5sec"

// RiskCredentialDigest 返回风控阻断比较用的凭证摘要：value 是 Cookie 头，metadata 可含完整 Cookie 快照。
// value 只覆盖 www.goofish.com，因此另外比较快照中各域的放行票据；value 为空时比较整个快照。
func RiskCredentialDigest(value, metadata string) string {
	return credentialDigest(value, metadata, RiskStateDigest, true)
}

// LoginCredentialDigest 返回登录失效阻断比较用的凭证摘要；value 为空时改用 metadata 中的 Cookie 快照。
func LoginCredentialDigest(value, metadata string) string {
	return credentialDigest(value, metadata, LoginStateDigest, false)
}

// credentialDigest 用 digest 计算凭证摘要；verification 为 true 时附加快照中各域的放行票据。结果不含明文。
func credentialDigest(value, metadata string, digest func(string) string, verification bool) string {
	// snapshotOnly 表示账号只有快照凭证。
	snapshotOnly := strings.TrimSpace(value) == ""
	if !snapshotOnly && !verification {
		return digest(value)
	}
	// sum 累积主凭证与快照部分；快照已按固定顺序归一化。
	sum := sha256.New()
	sum.Write([]byte(digest(value)))
	// cookies 是完整快照；没有快照时为空。
	cookies, _ := cookierefresh.SnapshotFromMetadataOK(metadata)
	// cookie 是快照中的单个 Cookie。
	for _, cookie := range cookies {
		if !snapshotOnly && cookie.Name != verificationCookieName {
			continue
		}
		// part 是单个 Cookie 的摘要；被忽略的轮换项与空凭证摘要相同，不参与比较。
		if part := digest(cookie.Name + "=" + cookie.Value); part != digest("") {
			sum.Write(fmt.Appendf(nil, "%q%q%s;", cookie.Domain, cookie.Path, part))
		}
	}
	return fmt.Sprintf("%x", sum.Sum(nil))
}
