package protocol

import "testing"

// TestLoginStateDigestIgnoresRotation 验证令牌轮换和顺序变化不影响摘要，登录态变化才会改变摘要。
func TestLoginStateDigestIgnoresRotation(t *testing.T) {
	// base 是初始登录态的摘要。
	base := LoginStateDigest("unb=1; cookie2=a; _m_h5_tk=old_1; x5sec=p")
	if // rotated 是仅令牌轮换和顺序变化后的摘要。
	rotated := LoginStateDigest("_m_h5_tk=new_2; cookie2=a; unb=1"); rotated != base {
		t.Fatal("签名令牌与风控票据轮换不应改变登录态摘要")
	}
	if // renewed 是登录态更新后的摘要。
	renewed := LoginStateDigest("unb=1; cookie2=b; _m_h5_tk=old_1"); renewed == base {
		t.Fatal("登录态 Cookie 更新必须改变摘要")
	}
}
