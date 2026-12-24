package adapter

import (
	"strings"
	"time"

	"xianyu-go/internal/xianyu/cookierefresh"
)

const (
	// captchaCookieDocumentURL 是扁平登录 Cookie 对应的网页地址，用于从浏览器快照中挑出该页面实际会发送的 Cookie。
	captchaCookieDocumentURL = "https://www.goofish.com/im"
	// captchaCookiePartitionKey 是网页版顶级站点的分区键，与浏览器层生成 Cookie 头时一致。
	captchaCookiePartitionKey = "https://goofish.com"
	// captchaClearanceCookie 是滑块通过后平台签发的放行 Cookie 名称。
	captchaClearanceCookie = "x5sec"
)

// captchaCookieIdentity 是浏览器区分两条 Cookie 的完整身份；同名但作用域不同的 Cookie 互不覆盖。
type captchaCookieIdentity struct {
	// name 是区分大小写的 Cookie 名称。
	name string
	// domain 是小写的作用域名。
	domain string
	// path 是作用路径，空值已归一化为根路径。
	path string
	// partition 是分区 Cookie 的顶级站点，普通 Cookie 为空。
	partition string
}

// captchaIdentityOf 返回已归一化 cookie 的完整身份。
func captchaIdentityOf(cookie cookierefresh.BrowserCookie) captchaCookieIdentity {
	return captchaCookieIdentity{name: cookie.Name, domain: strings.ToLower(cookie.Domain), path: cookie.Path, partition: cookie.PartitionKey}
}

// mergeCaptchaCookies 以验证前的完整凭证为底，合并滑块验证产生的 Cookie。
// metadataJSON 是验证前的账号 metadata；engineCookies 是滑块引擎返回的“原登录 Cookie + 新 x5sec”；
// profileSnapshot 是重新打开浏览器配置后读到的 Cookie，读取失败时为 nil。
// 注入的登录 Cookie 没有有效期，浏览器关闭后即丢弃，因此 profileSnapshot 只能补充或更新，缺少某个 Cookie 不代表它已失效。
// 返回扁平 Cookie、作用域快照以及快照是否可作为完整 Cookie Jar 保存。
func mergeCaptchaCookies(metadataJSON, engineCookies string, profileSnapshot []cookierefresh.BrowserCookie) (string, []cookierefresh.BrowserCookie, bool) {
	// profile 是确认属于本次验证的浏览器 Cookie；不可信时为空，只使用引擎返回值。
	profile := cookierefresh.NormalizeSnapshot(profileSnapshot)
	// profileUsable 表示浏览器配置里确实保存了本次验证的结果。
	profileUsable := captchaProfileIsCurrent(profile, engineCookies)
	if !profileUsable {
		profile = nil
	}
	// existing、complete 是验证前保存的作用域快照及其是否存在。
	existing, complete := cookierefresh.SnapshotFromMetadataOK(metadataJSON)
	if !complete && !profileUsable {
		return engineCookies, nil, false
	}
	// profileHeader 是网页版页面会发送的浏览器 Cookie，用于更新扁平凭证。
	profileHeader, _ := cookierefresh.ScopedCookieHeaderForRequest(profile, captchaCookieDocumentURL, captchaCookiePartitionKey, time.Now())
	return cookierefresh.MergeOriginalFields(engineCookies, profileHeader),
		overlayCaptchaSnapshot(captchaBaseSnapshot(existing, engineCookies), profile), true
}

// captchaProfileIsCurrent 判断 profile 是否含有与 engineCookies 相同的 x5sec。
// 备用引擎会直接结束 Chromium 进程，本次 Cookie 可能尚未落盘；此时读到的是更早的内容，不能用来覆盖当前凭证。
func captchaProfileIsCurrent(profile []cookierefresh.BrowserCookie, engineCookies string) bool {
	// clearance 是引擎本次取得的放行值，仅在内存中比较，不写日志。
	clearance := cookierefresh.ParseCookieString(engineCookies)[captchaClearanceCookie]
	if clearance == "" {
		return false
	}
	// cookie 是浏览器配置中保存的一条 Cookie。
	for _, cookie := range profile {
		if cookie.Name == captchaClearanceCookie && cookie.Value == clearance {
			return true
		}
	}
	return false
}

// captchaBaseSnapshot 把 engineCookies 的值写入验证前的 existing 快照。
// 扁平 Cookie 只覆盖网页版页面的作用域，未出现在其中的其他域名 Cookie 必须原样保留。
func captchaBaseSnapshot(existing []cookierefresh.BrowserCookie, engineCookies string) []cookierefresh.BrowserCookie {
	// base 是按名称更新后的快照，其中不含扁平 Cookie 未提及的条目。
	base := cookierefresh.ReconcileSnapshotWithCookieString(existing, engineCookies)
	// values 是引擎返回的扁平 Cookie，用于找出上一步略去的条目。
	values := cookierefresh.ParseCookieString(engineCookies)
	// cookie 是验证前保存的一条 Cookie。
	for _, cookie := range cookierefresh.NormalizeSnapshot(existing) {
		// mentioned 表示该名称已由上一步处理。
		if _, mentioned := values[cookie.Name]; !mentioned {
			base = append(base, cookie)
		}
	}
	return base
}

// overlayCaptchaSnapshot 用 profile 中的 Cookie 更新 base 里身份相同的条目并追加新条目，保持原有顺序。
// 平台重新签发的 x5 系列 Cookie 会先移除闲鱼域名下的同名旧值，避免新旧放行值一起发送。
func overlayCaptchaSnapshot(base, profile []cookierefresh.BrowserCookie) []cookierefresh.BrowserCookie {
	// updates 按身份索引浏览器 Cookie；写入结果后删除，剩余的即为新增条目。
	updates := make(map[captchaCookieIdentity]cookierefresh.BrowserCookie, len(profile))
	// renewedX5 记录浏览器重新给出的 x5 系列 Cookie 名称。
	renewedX5 := make(map[string]bool)
	// cookie 是浏览器配置中的一条 Cookie。
	for _, cookie := range profile {
		updates[captchaIdentityOf(cookie)] = cookie
		if strings.HasPrefix(cookie.Name, "x5") {
			renewedX5[cookie.Name] = true
		}
	}
	// merged 是合并后的完整快照。
	merged := make([]cookierefresh.BrowserCookie, 0, len(base)+len(profile))
	// cookie 是验证前凭证中的一条 Cookie。
	for _, cookie := range base {
		// identity 是当前条目的完整身份。
		identity := captchaIdentityOf(cookie)
		// update、found 是浏览器给出的新条目及其是否存在。
		if update, found := updates[identity]; found {
			merged = append(merged, update)
			delete(updates, identity)
			continue
		}
		if renewedX5[cookie.Name] && strings.HasSuffix("."+strings.TrimPrefix(identity.domain, "."), ".goofish.com") {
			continue
		}
		merged = append(merged, cookie)
	}
	// cookie 是浏览器配置中的一条 Cookie；按原顺序追加尚未写入的条目。
	for _, cookie := range profile {
		// identity 是当前条目的完整身份。
		identity := captchaIdentityOf(cookie)
		// update、pending 是待追加条目及其是否尚未写入。
		if update, pending := updates[identity]; pending {
			merged = append(merged, update)
			delete(updates, identity)
		}
	}
	return merged
}
