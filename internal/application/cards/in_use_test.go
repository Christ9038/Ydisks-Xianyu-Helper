package cards

import "testing"

// TestInUseErrorMessage 经 t 验证两类引用分别生成提示，且可组合。
func TestInUseErrorMessage(t *testing.T) {
	// testCase 枚举仅可见、仅已删除和两者并存的引用。
	for _, testCase := range []struct {
		// err 是待格式化的引用冲突。
		err InUseError
		// want 是完整的用户提示。
		want string
	}{
		{InUseError{ActiveRules: 2}, "该卡密仍被 2 条自动化规则引用，请先在自动化规则中移除"},
		{InUseError{DeletedRules: 1}, "有 1 条已随商品删除的规则仍有待处理运行引用该卡密，请在自动化规则页的“需要人工处理”中终止后再删除（进行中的运行可能需要几分钟才会出现）"},
		{InUseError{ActiveRules: 1, DeletedRules: 1}, "该卡密仍被 1 条自动化规则引用，请先在自动化规则中移除；有 1 条已随商品删除的规则仍有待处理运行引用该卡密，请在自动化规则页的“需要人工处理”中终止后再删除（进行中的运行可能需要几分钟才会出现）"},
	} {
		// got 是实际提示。
		if got := testCase.err.Error(); got != testCase.want {
			t.Fatalf("got=%q want=%q", got, testCase.want)
		}
	}
}
