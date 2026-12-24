package browser

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
)

// TestTokenCaptchaCookieSnapshotOmitsSessionCookies 用真实 Chromium 固定平台事实：重新打开浏览器配置后，
// 注入的登录 Cookie 已丢失，只剩带有效期的 Cookie，因此读取结果不能整体替换账号凭证。
func TestTokenCaptchaCookieSnapshotOmitsSessionCookies(t *testing.T) {
	if os.Getenv("RUN_BROWSER_INTEGRATION") != "1" {
		t.Skip("设置 RUN_BROWSER_INTEGRATION=1 后使用本地 Chromium 验证")
	}
	t.Chdir(t.TempDir())
	// ctx 限制本用例的浏览器操作总时长。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// manager 是本用例独占的浏览器管理器。
	manager := NewManager(nil)
	defer func() { _ = manager.Close() }()
	// bctx、release、err 是注入虚构登录 Cookie 的浏览器上下文、释放函数及启动错误。
	bctx, release, err := manager.newPersistentRenewContext(ctx, "snapshot-account", "unb=1; cookie2=fake", nil, true, true)
	if err != nil {
		t.Fatal(err)
	}
	// addErr 是写入模拟放行 Cookie 的错误；该 Cookie 带有效期，会落盘。
	addErr := bctx.AddCookies([]playwright.OptionalCookie{{
		Name: "x5sec", Value: "fake", Domain: playwright.String(goofishDot), Path: playwright.String("/"),
		Expires: playwright.Float(float64(time.Now().Add(time.Hour).Unix())),
	}})
	release()
	if addErr != nil {
		t.Fatal(addErr)
	}
	// cookies、snapshot、readErr 是重新打开同一配置后的 Cookie、快照及读取错误。
	cookies, snapshot, readErr := manager.TokenCaptchaCookieSnapshot(ctx, "snapshot-account", true)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if cookies != "x5sec=fake" || len(snapshot) != 1 {
		t.Fatalf("重新打开后应只剩带有效期的 Cookie: cookies=%q count=%d", cookies, len(snapshot))
	}
}
