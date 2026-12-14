package composition

import (
	"os"
	"testing"

	"xianyu-go/internal/xianyu/egress/egresstest"
)

// TestMain 安装严格出站解析器：本包测试覆盖的生产路径若漏标账号作用域，请求会以 ErrAccountScopeMissing 失败。
func TestMain(m *testing.M) {
	egresstest.InstallStrict()
	os.Exit(m.Run())
}
