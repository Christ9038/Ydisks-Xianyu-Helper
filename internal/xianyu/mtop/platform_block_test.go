package mtop

import "testing"

// TestPlatformBlockCode 验证只有风控与会话失效声明停止语义。
func TestPlatformBlockCode(t *testing.T) {
	// nilError 覆盖空指针接收者。
	var nilError *MTopResponseError
	// cases 将错误实例映射为期望错误码。
	cases := []struct {
		got  string
		want string
	}{
		{(&MTopResponseError{Kind: MTopErrorRiskVerification}).PlatformBlockCode(), platformBlockRisk},
		{(&MTopResponseError{Kind: MTopErrorSessionExpired}).PlatformBlockCode(), platformBlockSession},
		{(&MTopResponseError{Kind: MTopErrorBusiness}).PlatformBlockCode(), ""},
		{nilError.PlatformBlockCode(), ""},
		{(&RiskVerificationError{}).PlatformBlockCode(), platformBlockRisk},
		{(&SessionExpiredError{}).PlatformBlockCode(), platformBlockSession},
	}
	// index、item 遍历用例。
	for index, item := range cases {
		if item.got != item.want {
			t.Errorf("用例 %d: got=%q want=%q", index, item.got, item.want)
		}
	}
}
