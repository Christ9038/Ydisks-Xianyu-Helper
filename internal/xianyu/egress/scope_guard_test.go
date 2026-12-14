package egress

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEveryCookieSessionEntryDeclaresAccountScope 是失败即停路由的漏标守护：
// 生产代码里凡是建立 Cookie 会话（WithCookieSnapshot / WithFlatCookieSession）的文件，必须同时调用 WithAccountScope。
// 否则一旦有账号绑定代理，该入口的所有请求都会被 ErrAccountScopeMissing 拒绝，且只有绑定首个代理后才会暴露。
func TestEveryCookieSessionEntryDeclaresAccountScope(t *testing.T) {
	// root 是仓库内 internal 目录（本测试位于 internal/xianyu/egress）。
	root := filepath.Join("..", "..")
	// missing 收集违反规则的文件。
	var missing []string
	// err 保存遍历错误。
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return walkErr
		}
		// slash 是统一为正斜杠的相对路径，用于判断白名单与报错展示。
		slash := filepath.ToSlash(path)
		// mtop 包自身定义这些函数，adapter/cookie_session.go 只是转发包装，二者不是业务入口。
		if strings.Contains(slash, "xianyu/mtop/") || strings.HasSuffix(slash, "adapter/cookie_session.go") || strings.Contains(slash, "webui/static") {
			return nil
		}
		// body 是文件全文。
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		// text 是文件全文，用字符串匹配检查 Cookie 会话入口与账号作用域声明。
		text := string(body)
		// usesSession 表示该文件是否建立了 Cookie 会话，建立了就必须声明账号作用域。
		usesSession := strings.Contains(text, "WithCookieSnapshot(") || strings.Contains(text, "WithFlatCookieSession(")
		if usesSession && !strings.Contains(text, "WithAccountScope(") {
			missing = append(missing, slash)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) > 0 {
		t.Fatalf("以下文件建立了 Cookie 会话却没有声明账号作用域（mtop.WithAccountScope）：%v", missing)
	}
}
