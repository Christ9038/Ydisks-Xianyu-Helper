package protocol

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"xianyu-go/internal/xianyu/cookierefresh"
)

// verificationCookieName 是通过平台安全验证后换发的放行票据。
const verificationCookieName = "x5sec"

// nonVerificationCookieNames 是平台响应会自行换发、不能证明用户处理过风控的 Cookie：MTOP 签名令牌、附属 Cookie 与 CSRF 令牌。
var nonVerificationCookieNames = []string{"_m_h5_c", "_m_h5_tk", "_m_h5_tk_enc", "mtop_partitioned_detect", "XSRF-TOKEN"}

// RiskEvidence 返回能证明用户处理过风控的凭证指纹：除签名令牌外的 Cookie，以及 metadata 快照中各域的放行票据。
// value 是 Cookie 头，为空时使用快照中的闲鱼 Cookie。结果供 EvidenceUpdated 比较，不含明文。
func RiskEvidence(value, metadata string) string {
	return credentialEvidence(value, metadata, func(name string) bool {
		return !slices.Contains(nonVerificationCookieNames, name)
	}, true)
}

// LoginEvidence 返回能证明重新登录或续期成功的凭证指纹：登录会话与长登录凭证。
// 失败的续期也会写回其他 Cookie，它们不参与比较。参数与结果含义同 RiskEvidence。
func LoginEvidence(value, metadata string) string {
	return credentialEvidence(value, metadata, func(name string) bool {
		return name == "unb" || name == "cookie2" || name == "sgcookie" ||
			strings.HasPrefix(name, "havana_lgc") || strings.HasPrefix(name, "cookie3_bak")
	}, false)
}

// EvidenceUpdated 判断 current 是否出现了 base 没有的凭证；凭证被删除、重排或快照缺失都不算更新。
func EvidenceUpdated(base, current string) bool {
	// known 是登记时已有的凭证指纹。
	known := strings.Split(base, ",")
	return slices.ContainsFunc(strings.Split(current, ","), func(item string) bool {
		return !slices.Contains(known, item)
	})
}

// credentialEvidence 汇总 accept 接受的非空 Cookie 的摘要，去重排序后以逗号连接；tickets 为 true 时附加快照各域的放行票据。
// 结果始终含固定首项，因此读取成功但没有相关 Cookie 时也不为空串。
func credentialEvidence(value, metadata string, accept func(string) bool, tickets bool) string {
	// items 是各 Cookie 的摘要；同名同值在不同域只算一项。
	var items []string
	// add 登记一个非空 Cookie 的摘要。
	add := func(name, cookieValue string) {
		if cookieValue != "" {
			items = append(items, fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%q=%q", name, cookieValue))))
		}
	}
	// name、cookieValue 是 Cookie 头中的名称与值。
	for name, cookieValue := range TransCookies(value) {
		if accept(name) {
			add(name, cookieValue)
		}
	}
	// snapshotOnly 表示账号只有快照凭证。
	snapshotOnly := strings.TrimSpace(value) == ""
	// cookie 是快照中的单个 Cookie。
	for _, cookie := range cookierefresh.SnapshotFromMetadata(metadata) {
		// goofish 表示 Cookie 属于闲鱼域；其他域的同名 Cookie 不是闲鱼登录凭证。
		goofish := strings.HasSuffix("."+strings.TrimPrefix(cookie.Domain, "."), ".goofish.com")
		if snapshotOnly && goofish && accept(cookie.Name) || tickets && cookie.Name == verificationCookieName {
			add(cookie.Name, cookie.Value)
		}
	}
	slices.Sort(items)
	return strings.Join(append([]string{"v1"}, slices.Compact(items)...), ",")
}
