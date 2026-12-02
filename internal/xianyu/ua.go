package xianyu

import (
	"net/http"
	"strings"
	"sync"
)

// noBrowserFingerprint 是 -no-browser 模式的兜底浏览器指纹，与镜像内置
// Chromium（Chrome for Testing 149.0.7827.55, linux64）的 UA 完全一致：
// 该参数下没有 Chromium 可读取运行时指纹，但 WS 注册等协议请求仍要求
// 携带 UA（request.ua.empty 会被平台拒绝）。使用镜像同款 UA 保证与
// 浏览器模式下同一部署的指纹连续，不引入新的浏览器版本。
var noBrowserFingerprint = BrowserFingerprint{
	UserAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36",
	SecChUA:   `"Chromium";v="149", "Not?A_Brand";v="24", "Google Chrome";v="149"`,
	Platform:  "Linux",
	Mobile:    "?0",
}

// SetNoBrowserFallbackFingerprint 在无浏览器模式初始化兜底指纹：仅当当前
// 指纹为空（Chromium 尚未提供运行时指纹）时写入，不覆盖任何实测值。
func SetNoBrowserFallbackFingerprint() {
	browserFingerprint.Lock()
	defer browserFingerprint.Unlock()
	if strings.TrimSpace(browserFingerprint.value.UserAgent) == "" {
		browserFingerprint.value = noBrowserFingerprint
	}
}

// BrowserFingerprint is populated from Playwright's bundled Chromium at
// runtime. It is the sole source for browser-identifying HTTP headers.
// BrowserFingerprint 用于本次流程后续判断的浏览器Fingerprint
type BrowserFingerprint struct {
	UserAgent string
	SecChUA   string
	Platform  string
	Mobile    string
}

// browserFingerprint 用于本次流程后续判断的浏览器Fingerprint
var browserFingerprint struct {
	sync.RWMutex
	value BrowserFingerprint
}

// SetBrowserFingerprint 设置浏览器Fingerprint。
func SetBrowserFingerprint(value BrowserFingerprint) {
	value.UserAgent = strings.TrimSpace(value.UserAgent)
	value.SecChUA = strings.TrimSpace(value.SecChUA)
	value.Platform = strings.TrimSpace(value.Platform)
	value.Mobile = strings.TrimSpace(value.Mobile)
	browserFingerprint.Lock()
	browserFingerprint.value = value
	browserFingerprint.Unlock()
}

// CurrentBrowserFingerprint 封装Current浏览器Fingerprint业务协调。
func CurrentBrowserFingerprint() BrowserFingerprint {
	browserFingerprint.RLock()
	defer browserFingerprint.RUnlock()
	return browserFingerprint.value
}

// ApplyBrowserFingerprint applies only headers observed from Chromium. Before
// browser initialization it intentionally adds no synthetic browser identity.
// ApplyBrowserFingerprint 封装Apply浏览器Fingerprint业务协调。
func ApplyBrowserFingerprint(h http.Header) {
	// fp 用于本次流程后续判断的fp
	fp := CurrentBrowserFingerprint()
	if fp.UserAgent != "" {
		h.Set("user-agent", fp.UserAgent)
	}
	if fp.SecChUA != "" {
		h.Set("sec-ch-ua", fp.SecChUA)
	}
	if fp.Platform != "" {
		h.Set("sec-ch-ua-platform", `"`+strings.ReplaceAll(fp.Platform, `"`, ``)+`"`)
	}
	if fp.Mobile != "" {
		h.Set("sec-ch-ua-mobile", fp.Mobile)
	}
}
