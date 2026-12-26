package protocol

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/xianyu/cookierefresh"
)

// verificationCookieName 是通过平台安全验证后换发的放行票据。
const verificationCookieName = "x5sec"

// CredentialState 是判断平台阻断能否解除所需的账号凭证状态，含明文，只在内存中短暂使用。
type CredentialState struct {
	// Value 是 Cookie 头。
	Value string
	// MetadataJSON 是可能含完整 Cookie 快照的元数据。
	MetadataJSON string
	// SessionRenewedAt、ManualUpdatedAt 是最近一次续期成功与用户重新登录（扫码或手动保存 Cookie）的 Unix 纳秒时间，0 表示没有记录。
	SessionRenewedAt, ManualUpdatedAt int64
}

// AsOf 返回去掉 at 及之后各时间记录的状态（部分系统时钟只精确到微秒，相等时按之后处理），作为阻断基准：请求开始后才完成的登录或续期不会被基准吸收，之后仍算更新。
func (s CredentialState) AsOf(at time.Time) CredentialState {
	// recorded 逐个指向时间记录。
	for _, recorded := range []*int64{&s.SessionRenewedAt, &s.ManualUpdatedAt} {
		if *recorded >= at.UnixNano() {
			*recorded = 0
		}
	}
	return s
}

// RiskEvidence 返回能证明风控可以重试的凭证指纹：用户重新登录与续期成功时间，以及安全验证放行票据（含 metadata 快照中的各域）。
// 自动续期成功也算，使账号无需人工处理即可恢复；最短保持时长由各阻断登记负责。结果供 EvidenceUpdated 比较，不含明文。
func RiskEvidence(state CredentialState) string {
	// items 是登录恢复时间与各处放行票据的摘要。
	items := appendEvidence(loginEvidenceItems(state), verificationCookieName, TransCookies(state.Value)[verificationCookieName])
	// cookie 是快照中的单个 Cookie；放行票据可能只发给接口域，因此不限制域。
	for _, cookie := range cookierefresh.SnapshotFromMetadata(state.MetadataJSON) {
		if cookie.Name == verificationCookieName {
			items = appendEvidence(items, cookie.Name, cookie.Value)
		}
	}
	return joinEvidence(items)
}

// LoginEvidence 返回能证明登录已恢复的凭证指纹：用户重新登录与续期成功时间。
// Cookie 变化本身（包括 cookie2 等登录 Cookie）不算：平台会自行换发，失败的续期也会写回。
func LoginEvidence(state CredentialState) string {
	return joinEvidence(loginEvidenceItems(state))
}

// WithLoginConfirmed 在登录失效阻断的当前指纹 evidence 中附加登录检查结论，使 EvidenceUpdated 视其为更新；只用于解除判断，不得用于登记基准或风控。
// confirmedAt 是最近一次确认登录有效的检查的发起时间。登录检查正常不能证明报错的接口已恢复，
// 因此只接受阻断满最短时长（earliest）之后发起的检查，避免失败与放行反复循环。
func WithLoginConfirmed(evidence string, confirmedAt int64, earliest time.Time) string {
	if confirmedAt == 0 || confirmedAt < earliest.UnixNano() {
		return evidence
	}
	return evidence + ",login_confirmed"
}

// loginEvidenceItems 返回用户重新登录时间与续期成功时间的摘要。
func loginEvidenceItems(state CredentialState) []string {
	// items 是用户重新登录时间的摘要。
	items := appendEvidence(nil, "manual_updated_at", evidenceTime(state.ManualUpdatedAt))
	return appendEvidence(items, "session_renewed_at", evidenceTime(state.SessionRenewedAt))
}

// EvidenceUpdated 判断 current 是否出现了 base 没有的凭证；凭证被删除、重排或快照缺失都不算更新。
func EvidenceUpdated(base, current string) bool {
	// known 是登记时已有的凭证指纹。
	known := strings.Split(base, ",")
	return slices.ContainsFunc(strings.Split(current, ","), func(item string) bool {
		return !slices.Contains(known, item)
	})
}

// evidenceTime 把时间转为参与摘要的文本；没有记录时返回空串，不参与比较。
func evidenceTime(at int64) string {
	if at == 0 {
		return ""
	}
	return strconv.FormatInt(at, 10)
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
