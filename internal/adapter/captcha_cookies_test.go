package adapter

import (
	"context"
	"testing"
	"time"

	"xianyu-go/internal/xianyu/cookierefresh"
)

// captchaSnapshotValues 把 snapshot 转为“名称@域名 → 值”，便于按作用域断言；重复身份会使测试失败。
func captchaSnapshotValues(t *testing.T, snapshot []cookierefresh.BrowserCookie) map[string]string {
	t.Helper()
	// values 是按名称与域名索引的 Cookie 值。
	values := make(map[string]string, len(snapshot))
	// cookie 是快照中的一条 Cookie。
	for _, cookie := range snapshot {
		// key 由名称和域名组成，本文件的用例不使用多路径。
		key := cookie.Name + "@" + cookie.Domain
		// duplicated 表示同一身份已出现过，合并结果不应发生。
		if _, duplicated := values[key]; duplicated {
			t.Fatalf("快照出现重复 Cookie: %s", key)
		}
		values[key] = cookie.Value
	}
	return values
}

// captchaLoginMetadata 返回验证前的 metadata：两条登录 Cookie、一条旧放行 Cookie 和一条淘宝域名 Cookie。
func captchaLoginMetadata() string {
	return cookierefresh.MetadataWithSnapshot(`{"note":"keep"}`, []cookierefresh.BrowserCookie{
		{Name: "unb", Value: "1", Domain: ".goofish.com", Path: "/", HTTPOnly: true},
		{Name: "cookie2", Value: "login", Domain: ".goofish.com", Path: "/", HTTPOnly: true},
		{Name: "x5sec", Value: "old", Domain: ".goofish.com", Path: "/"},
		{Name: "tb_only", Value: "taobao", Domain: ".taobao.com", Path: "/"},
	})
}

// TestOnTokenCaptchaVerificationKeepsLoginCookies 验证浏览器重新打开后只剩 x5sec 时，数据库里的登录凭证不会被清掉。
func TestOnTokenCaptchaVerificationKeepsLoginCookies(t *testing.T) {
	// store、cleanup 是隔离的测试数据库及其清理函数。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// ctx 是本用例的调用上下文。
	ctx := context.Background()
	// loginCookies 是验证前的扁平登录凭证。
	const loginCookies = "cookie2=login; unb=1; x5sec=old"
	// err 是写入验证前凭证的错误。
	if err := store.Cookies.UpdateRenewalCookie(ctx, "cid", loginCookies, captchaLoginMetadata(), time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	// expires 是平台为新放行 Cookie 设置的有效期。
	expires := float64(time.Now().Add(time.Hour).Unix())
	// adapter 使用只返回持久 Cookie 的浏览器桩，与真实 Chromium 重新打开配置后的结果一致。
	adapter := New(store, nil, nil)
	adapter.SetBrowser(&fakeSnapshotBrowser{
		fakeBrowser:     fakeBrowser{tokenCaptchaResult: "cookie2=login; unb=1; x5sec=fresh"},
		snapshotCookies: "x5sec=fresh",
		snapshot:        []cookierefresh.BrowserCookie{{Name: "x5sec", Value: "fresh", Domain: ".goofish.com", Path: "/", HTTPOnly: true, Expires: expires}},
	})
	// result、ok 是验证结果及是否恢复成功。
	result, ok := adapter.OnTokenCaptchaVerification(ctx, "cid", loginCookies, "https://passport.goofish.com/punish", "device")
	if !ok || result == nil || !result.CookieSnapshotComplete {
		t.Fatalf("验证未恢复: ok=%v", ok)
	}
	// detail、err 是写回后的账号凭证及读取错误。
	detail, err := store.Cookies.GetDetails(ctx, "cid")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Value != "cookie2=login; unb=1; x5sec=fresh" || result.UpdatedCookies != detail.Value {
		t.Fatalf("登录凭证未完整保留: %q", detail.Value)
	}
	// saved、complete 是写回后的作用域快照及其是否存在。
	saved, complete := cookierefresh.SnapshotFromMetadataOK(detail.MetadataJSON)
	// values 是按作用域索引的快照值。
	values := captchaSnapshotValues(t, saved)
	if !complete || len(values) != 4 || values["unb@.goofish.com"] != "1" || values["cookie2@.goofish.com"] != "login" ||
		values["x5sec@.goofish.com"] != "fresh" || values["tb_only@.taobao.com"] != "taobao" {
		t.Fatalf("快照合并错误: complete=%v values=%v", complete, values)
	}
	// cookie 是写回快照中的一条 Cookie，用于核对放行 Cookie 的精确属性。
	for _, cookie := range saved {
		if cookie.Name == "x5sec" && (!cookie.HTTPOnly || cookie.Expires != expires) {
			t.Fatalf("x5sec 属性未采用浏览器结果: httpOnly=%v expires=%v", cookie.HTTPOnly, cookie.Expires)
		}
	}
}

// TestMergeCaptchaCookies 覆盖刷新登录 Cookie、旧浏览器配置、读取失败、无历史快照和放行 Cookie 换域名。
func TestMergeCaptchaCookies(t *testing.T) {
	// engineCookies 是引擎返回的完整凭证，含本次新放行值。
	const engineCookies = "cookie2=login; unb=1; x5sec=fresh"
	// fresh 是与引擎结果一致的浏览器放行 Cookie。
	fresh := cookierefresh.BrowserCookie{Name: "x5sec", Value: "fresh", Domain: ".goofish.com", Path: "/"}
	// cases 列出各合并分支的输入与预期。
	cases := []struct {
		// name 是用例名称。
		name string
		// metadata 是验证前的账号 metadata。
		metadata string
		// engine 是引擎返回的扁平 Cookie。
		engine string
		// profile 是重新打开浏览器配置后读到的 Cookie。
		profile []cookierefresh.BrowserCookie
		// wantCookies 是预期的扁平 Cookie。
		wantCookies string
		// wantValues 是预期的作用域快照，nil 表示不应生成快照。
		wantValues map[string]string
	}{
		{"验证页刷新了登录 Cookie", captchaLoginMetadata(), engineCookies,
			[]cookierefresh.BrowserCookie{fresh, {Name: "cookie2", Value: "renewed", Domain: ".goofish.com", Path: "/"}, {Name: "added", Value: "new", Domain: "www.goofish.com"}},
			"added=new; cookie2=renewed; unb=1; x5sec=fresh",
			map[string]string{"unb@.goofish.com": "1", "cookie2@.goofish.com": "renewed", "x5sec@.goofish.com": "fresh", "tb_only@.taobao.com": "taobao", "added@www.goofish.com": "new"}},
		{"浏览器配置仍是更早的内容", captchaLoginMetadata(), engineCookies,
			[]cookierefresh.BrowserCookie{{Name: "x5sec", Value: "stale", Domain: ".goofish.com"}, {Name: "cookie2", Value: "stale", Domain: ".goofish.com"}},
			engineCookies,
			map[string]string{"unb@.goofish.com": "1", "cookie2@.goofish.com": "login", "x5sec@.goofish.com": "fresh", "tb_only@.taobao.com": "taobao"}},
		{"读取浏览器配置失败", captchaLoginMetadata(), engineCookies, nil, engineCookies,
			map[string]string{"unb@.goofish.com": "1", "cookie2@.goofish.com": "login", "x5sec@.goofish.com": "fresh", "tb_only@.taobao.com": "taobao"}},
		{"没有历史快照", "", engineCookies, []cookierefresh.BrowserCookie{fresh}, engineCookies,
			map[string]string{"unb@.goofish.com": "1", "cookie2@.goofish.com": "login", "x5sec@.goofish.com": "fresh"}},
		{"没有历史快照且浏览器配置不可用", "", engineCookies, nil, engineCookies, nil},
		{"引擎未返回放行 Cookie", "", "unb=1", []cookierefresh.BrowserCookie{fresh}, "unb=1", nil},
		{"放行 Cookie 换到子域名", captchaLoginMetadata(), engineCookies,
			[]cookierefresh.BrowserCookie{{Name: "x5sec", Value: "fresh", Domain: "www.goofish.com", Path: "/"}}, engineCookies,
			map[string]string{"unb@.goofish.com": "1", "cookie2@.goofish.com": "login", "x5sec@www.goofish.com": "fresh", "tb_only@.taobao.com": "taobao"}},
	}
	// tc 是当前合并用例。
	for _, tc := range cases {
		// t 是当前子用例的测试句柄。
		t.Run(tc.name, func(t *testing.T) {
			// cookies、snapshot、complete 是合并得到的扁平 Cookie、快照及其完整性。
			cookies, snapshot, complete := mergeCaptchaCookies(tc.metadata, tc.engine, tc.profile)
			if cookies != tc.wantCookies || complete != (tc.wantValues != nil) {
				t.Fatalf("cookies=%q complete=%v", cookies, complete)
			}
			// values 是按作用域索引的实际快照。
			values := captchaSnapshotValues(t, snapshot)
			if len(values) != len(tc.wantValues) {
				t.Fatalf("快照=%v 预期=%v", values, tc.wantValues)
			}
			// key、want 是预期的作用域键与值。
			for key, want := range tc.wantValues {
				if values[key] != want {
					t.Fatalf("%s=%q 预期=%q", key, values[key], want)
				}
			}
		})
	}
}
