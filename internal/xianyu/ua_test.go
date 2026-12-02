package xianyu

import (
	"net/http"
	"testing"
)

// TestApplyBrowserFingerprintUsesRuntimeValues 封装TestApply浏览器FingerprintUsesRuntimeValues业务协调。
func TestApplyBrowserFingerprintUsesRuntimeValues(t *testing.T) {
	SetBrowserFingerprint(BrowserFingerprint{
		UserAgent: "runtime-chromium-ua",
		SecChUA:   `"Chromium";v="999"`,
		Platform:  "macOS",
		Mobile:    "?0",
	})
	// h 用于本次流程后续判断的h
	h := http.Header{}
	ApplyBrowserFingerprint(h)
	if h.Get("User-Agent") != "runtime-chromium-ua" ||
		h.Get("sec-ch-ua") != `"Chromium";v="999"` ||
		h.Get("sec-ch-ua-platform") != `"macOS"` || h.Get("sec-ch-ua-mobile") != "?0" {
		t.Fatalf("runtime browser fingerprint not applied: %v", h)
	}
}

// TestSetNoBrowserFallbackFingerprint 验证兜底指纹只在指纹为空时写入，且不覆盖 Chromium 实测值。
func TestSetNoBrowserFallbackFingerprint(t *testing.T) {
	// original 保存测试前的全局指纹，结束时还原，避免污染其他用例。
	original := CurrentBrowserFingerprint()
	t.Cleanup(func() { SetBrowserFingerprint(original) })

	SetBrowserFingerprint(BrowserFingerprint{})
	SetNoBrowserFallbackFingerprint()
	// fallback 是空指纹下写入后的兜底值，UA 必须非空以避免 request.ua.empty。
	fallback := CurrentBrowserFingerprint()
	if fallback.UserAgent == "" || fallback.SecChUA == "" || fallback.Platform != "Linux" {
		t.Fatalf("空指纹应写入兜底值: %+v", fallback)
	}

	SetBrowserFingerprint(BrowserFingerprint{UserAgent: "measured-ua"})
	SetNoBrowserFallbackFingerprint()
	// got 是兜底调用后的 UA，应仍为实测值。
	if got := CurrentBrowserFingerprint().UserAgent; got != "measured-ua" {
		t.Fatalf("不得覆盖已有实测指纹: %q", got)
	}
}
