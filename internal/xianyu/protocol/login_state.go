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

// isLoginCookie 判断 name 是否为登录会话或长登录凭证；只有重新登录或续期成功才会换发新值。
func isLoginCookie(name string) bool {
	return name == "unb" || name == "cookie2" || name == "sgcookie" ||
		strings.HasPrefix(name, "havana_lgc") || strings.HasPrefix(name, "cookie3_bak")
}

// RiskEvidence 返回能证明风控已处理的凭证指纹：安全验证放行票据（含 metadata 快照中的各域）与登录凭证。
// 其他 Cookie 会被平台自行换发或由失败的续期写回，不参与比较。
// value 是 Cookie 头，为空时使用快照中的闲鱼 Cookie。结果供 EvidenceUpdated 比较，不含明文。
func RiskEvidence(value, metadata string) string {
	// items 是登录凭证与各处放行票据的摘要。
	items := loginCookieEvidence(value, metadata)
	items = appendEvidence(items, verificationCookieName, TransCookies(value)[verificationCookieName])
	// cookie 是快照中的单个 Cookie；放行票据可能只发给接口域，因此不限制域。
	for _, cookie := range cookierefresh.SnapshotFromMetadata(metadata) {
		if cookie.Name == verificationCookieName {
			items = appendEvidence(items, cookie.Name, cookie.Value)
		}
	}
	return joinEvidence(items)
}

// LoginEvidence 返回能证明重新登录或续期成功的凭证指纹：登录凭证，以及 metadata 记录的成功续期时间。
// 参数与结果含义同 RiskEvidence。
func LoginEvidence(value, metadata string) string {
	return joinEvidence(appendEvidence(loginCookieEvidence(value, metadata), "session_renewed_at", cookierefresh.RenewedAtFromMetadata(metadata)))
}

// EvidenceUpdated 判断 current 是否出现了 base 没有的凭证；凭证被删除、重排或快照缺失都不算更新。
func EvidenceUpdated(base, current string) bool {
	// known 是登记时已有的凭证指纹。
	known := strings.Split(base, ",")
	return slices.ContainsFunc(strings.Split(current, ","), func(item string) bool {
		return !slices.Contains(known, item)
	})
}

// loginCookieEvidence 返回登录凭证的摘要；value 为空时取快照中闲鱼域的 Cookie，其他域的同名 Cookie 不是闲鱼登录凭证。
func loginCookieEvidence(value, metadata string) []string {
	// items 是各登录凭证的摘要。
	var items []string
	if strings.TrimSpace(value) != "" {
		// name、cookieValue 是 Cookie 头中的名称与值。
		for name, cookieValue := range TransCookies(value) {
			if isLoginCookie(name) {
				items = appendEvidence(items, name, cookieValue)
			}
		}
		return items
	}
	// cookie 是快照中的单个 Cookie。
	for _, cookie := range cookierefresh.SnapshotFromMetadata(metadata) {
		if isLoginCookie(cookie.Name) && strings.HasSuffix("."+strings.TrimPrefix(cookie.Domain, "."), ".goofish.com") {
			items = appendEvidence(items, cookie.Name, cookie.Value)
		}
	}
	return items
}

// appendEvidence 把非空凭证的摘要追加到 items；%q 使名称与值的边界无歧义。
func appendEvidence(items []string, name, value string) []string {
	if value == "" {
		return items
	}
	return append(items, fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%q=%q", name, value))))
}

// joinEvidence 将摘要去重排序后以逗号连接；固定首项使没有相关凭证时也不为空串，与读取失败区分。
func joinEvidence(items []string) string {
	slices.Sort(items)
	return strings.Join(append([]string{"v1"}, slices.Compact(items)...), ",")
}
