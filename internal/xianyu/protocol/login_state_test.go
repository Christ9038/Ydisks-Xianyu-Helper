package protocol

import (
	"slices"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/cookierefresh"
)

// evidenceSnapshot 由“域 名称=值”形式的条目构造快照元数据。
func evidenceSnapshot(entries ...string) string {
	// cookies 是解析后的快照 Cookie。
	var cookies []cookierefresh.BrowserCookie
	// entry 是单个条目。
	for _, entry := range entries {
		// domain、pair 是条目的域与键值。
		domain, pair, _ := strings.Cut(entry, " ")
		// name、value 是 Cookie 名称与值。
		name, value, _ := strings.Cut(pair, "=")
		cookies = append(cookies, cookierefresh.BrowserCookie{Name: name, Value: value, Domain: domain, Path: "/"})
	}
	return cookierefresh.MetadataWithSnapshot("", cookies)
}

// TestEvidenceUpdated 验证只有出现新的有效凭证才算更新，令牌轮换、删除、重排、快照增减和其他域 Cookie 都不算。
func TestEvidenceUpdated(t *testing.T) {
	// full 是仅有快照的账号凭证。
	full := []string{".goofish.com cookie2=a", ".goofish.com _m_h5_tk=t1", "h5api.m.goofish.com x5sec=old", ".taobao.com cookie2=other"}
	// reversed 是同一凭证的倒序。
	reversed := slices.Clone(full)
	slices.Reverse(reversed)
	// testCase 是登记时与当前的凭证及预期结果。
	for _, testCase := range []struct {
		// name 是用例名称。
		name string
		// oldValue、oldMetadata 是登记时的 Cookie 头与元数据。
		oldValue, oldMetadata string
		// newValue、newMetadata 是当前的 Cookie 头与元数据。
		newValue, newMetadata string
		// risk、login 是风控与登录失效口径下是否算更新。
		risk, login bool
	}{
		{"签名令牌轮换", "cookie2=a; _m_h5_tk=t1", "", "_m_h5_tk=t2; cookie2=a", "", false, false},
		{"失败续期写回 CSRF", "cookie2=a", "", "cookie2=a; XSRF-TOKEN=n", "", false, false},
		{"失败续期写回疲劳时间", "cookie2=a", "", "cookie2=a; sdkSilent=9; isg=n; x5secdata=p", "", false, false},
		{"登录 Cookie 被清除", "cookie2=a; unb=1", evidenceSnapshot(full...), "unb=1", evidenceSnapshot(full...), false, false},
		{"快照被移除", "cookie2=a", evidenceSnapshot(full...), "cookie2=a", "", false, false},
		{"快照重排", "", evidenceSnapshot(full...), "", evidenceSnapshot(reversed...), false, false},
		{"通过验证", "cookie2=a; x5sec=old", "", "cookie2=a; x5sec=new", "", true, false},
		{"其他域放行票据", "cookie2=a", evidenceSnapshot(full...), "cookie2=a", evidenceSnapshot("h5api.m.goofish.com x5sec=new"), true, false},
		{"登录 Cookie 被平台换发", "cookie2=a; sgcookie=1", "", "cookie2=b; sgcookie=2", "", false, false},
		{"长登录 Cookie 被平台换发", "cookie2=a; havana_lgc2_77=x", "", "cookie2=a; havana_lgc2_77=y", "", false, false},
		{"放行票据从无到有", "", "", "x5sec=new", "", true, false},
	} {
		if // got 是风控口径结果。
		got := EvidenceUpdated(RiskEvidence(CredentialState{Value: testCase.oldValue, MetadataJSON: testCase.oldMetadata}), RiskEvidence(CredentialState{Value: testCase.newValue, MetadataJSON: testCase.newMetadata})); got != testCase.risk {
			t.Errorf("%s：风控更新=%v，应为 %v", testCase.name, got, testCase.risk)
		}
		if // got 是登录口径结果。
		got := EvidenceUpdated(LoginEvidence(CredentialState{Value: testCase.oldValue, MetadataJSON: testCase.oldMetadata}), LoginEvidence(CredentialState{Value: testCase.newValue, MetadataJSON: testCase.newMetadata})); got != testCase.login {
			t.Errorf("%s：登录更新=%v，应为 %v", testCase.name, got, testCase.login)
		}
	}
}

// TestEvidenceTimes 验证续期成功与用户重新登录都算作登录失效和风控的恢复证据。
func TestEvidenceTimes(t *testing.T) {
	// base 是登记阻断时的状态；之后的状态 Cookie 均未变化。
	base := CredentialState{Value: "cookie2=a", SessionRenewedAt: 1, ManualUpdatedAt: 1}
	// renewed 是续期成功后的状态。
	renewed := base
	renewed.SessionRenewedAt = 2
	// saved 是用户重新登录后的状态。
	saved := base
	saved.ManualUpdatedAt = 2
	if !EvidenceUpdated(LoginEvidence(base), LoginEvidence(renewed)) || !EvidenceUpdated(RiskEvidence(base), RiskEvidence(renewed)) {
		t.Fatal("续期成功应解除登录失效与风控阻断")
	}
	if !EvidenceUpdated(LoginEvidence(base), LoginEvidence(saved)) || !EvidenceUpdated(RiskEvidence(base), RiskEvidence(saved)) {
		t.Fatal("用户重新登录应解除登录失效与风控阻断")
	}
}

// TestLoginConfirmedAndAsOf 验证请求开始后的记录不进入阻断基准，且只有最短时长之后发起的登录检查才算登录恢复。
func TestLoginConfirmedAndAsOf(t *testing.T) {
	// current 含请求前的续期与请求期间的登录。
	current := CredentialState{SessionRenewedAt: 9, ManualUpdatedAt: 10}
	// base 是请求在时间 10 开始时的基准。
	base := current.AsOf(time.Unix(0, 10))
	if base != (CredentialState{SessionRenewedAt: 9}) {
		t.Fatalf("基准应只保留请求开始前的记录: %+v", base)
	}
	// evidence 是没有新登录时的指纹。
	evidence := LoginEvidence(base)
	// confirmedAt 是登录检查发起时间，最短时长在时间 20 结束；want 表示是否算恢复。
	for confirmedAt, want := range map[int64]bool{0: false, 19: false, 20: true} {
		// got 是附加登录检查后的判断。
		if got := EvidenceUpdated(evidence, WithLoginConfirmed(evidence, confirmedAt, time.Unix(0, 20))); got != want {
			t.Errorf("检查发起于 %d：恢复=%v，应为 %v", confirmedAt, got, want)
		}
	}
}
