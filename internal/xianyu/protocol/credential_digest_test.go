package protocol

import (
	"testing"

	"xianyu-go/internal/xianyu/cookierefresh"
)

// TestCredentialDigestUsesSnapshot 验证其他域的放行票据和仅快照凭证参与比较，签名令牌轮换不参与。
func TestCredentialDigestUsesSnapshot(t *testing.T) {
	// snapshot 构造含登录态、签名令牌和 h5api 域放行票据的快照元数据。
	snapshot := func(login, token, ticket string) string {
		return cookierefresh.MetadataWithSnapshot("", []cookierefresh.BrowserCookie{
			{Name: "cookie2", Value: login, Domain: ".goofish.com", Path: "/"},
			{Name: "_m_h5_tk", Value: token, Domain: ".goofish.com", Path: "/"},
			{Name: "x5sec", Value: ticket, Domain: "h5api.m.goofish.com", Path: "/"},
		})
	}
	// base 是阻断时的快照。
	base := snapshot("a", "t1", "old")
	// value 依次覆盖有 Cookie 头和仅有快照两种凭证。
	for _, value := range []string{"cookie2=a", ""} {
		if RiskCredentialDigest(value, base) != RiskCredentialDigest(value, snapshot("a", "t2", "old")) {
			t.Errorf("value=%q：签名令牌轮换不应改变风控摘要", value)
		}
		if RiskCredentialDigest(value, base) == RiskCredentialDigest(value, snapshot("a", "t1", "new")) {
			t.Errorf("value=%q：其他域的放行票据更新应改变风控摘要", value)
		}
		if LoginCredentialDigest(value, base) != LoginCredentialDigest(value, snapshot("a", "t2", "new")) {
			t.Errorf("value=%q：令牌和票据轮换不应改变登录摘要", value)
		}
	}
	if LoginCredentialDigest("", base) == LoginCredentialDigest("", snapshot("b", "t1", "old")) {
		t.Error("仅快照账号重新登录应改变登录摘要")
	}
	if RiskCredentialDigest("cookie2=a", "") == RiskCredentialDigest("cookie2=b", "") {
		t.Error("没有快照时 Cookie 头更新应改变风控摘要")
	}
}
