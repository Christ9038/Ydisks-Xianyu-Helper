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

// TestLoginConfirmedAndAsOf 验证平台确认登录有效只解除登录失效，且请求开始后的记录不进入阻断基准。
func TestLoginConfirmedAndAsOf(t *testing.T) {
	// started 是请求开始时间；current 含请求前的续期与请求期间的登录、确认。
	started := time.Unix(0, 10)
	// current 是请求失败时读到的状态。
	current := CredentialState{SessionRenewedAt: 9, ManualUpdatedAt: 10, LoginConfirmedAt: 12}
	// want 是请求开始时的状态。
	if want := (CredentialState{SessionRenewedAt: 9}); current.AsOf(started) != want {
		t.Fatalf("基准应只保留请求开始前的记录: %+v", current.AsOf(started))
	}
	// confirmed 是只新增登录确认的状态。
	confirmed := CredentialState{LoginConfirmedAt: 12}
	if !EvidenceUpdated(LoginEvidence(CredentialState{}), LoginEvidence(confirmed)) || EvidenceUpdated(RiskEvidence(CredentialState{}), RiskEvidence(confirmed)) {
		t.Fatal("平台确认登录有效应只解除登录失效阻断")
	}
}
