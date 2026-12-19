package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stubBlocker 是声明固定停止码的错误替身。
type stubBlocker string

// Error 返回含敏感样式内容的原始错误文本。
func (stubBlocker) Error() string { return "secret-verification-url" }

// PlatformBlockCode 返回替身错误码。
func (s stubBlocker) PlatformBlockCode() string { return string(s) }

// TestWriteInternalErrPlatformBlock 验证停止类错误使用专用错误码与固定提示，其他错误保持原响应。
func TestWriteInternalErrPlatformBlock(t *testing.T) {
	// request 是测试请求。
	request := httptest.NewRequest(http.MethodPost, "/api/v1/x", nil)
	// write 返回指定错误经两个统一出口写出的响应体。
	write := func(err error) []string {
		// plain、traced 捕获两种出口的响应。
		plain, traced := httptest.NewRecorder(), httptest.NewRecorder()
		writeInternalErr(plain, request, http.StatusBadGateway, "原文案", err)
		writeInternalErrRequest(traced, request, http.StatusBadGateway, "原文案", err)
		return []string{plain.Body.String(), traced.Body.String()}
	}
	// body 是停止类错误响应。
	for _, body := range write(fmt.Errorf("包装: %w", stubBlocker("platform_risk_verification"))) {
		if !strings.Contains(body, "platform_risk_verification") || strings.Contains(body, "secret-verification-url") || strings.Contains(body, "原文案") {
			t.Fatalf("body=%s", body)
		}
	}
	// err 是不应改写响应的错误。
	for _, err := range []error{errors.New("普通错误"), stubBlocker(""), stubBlocker("unknown_code")} {
		// body 是普通错误响应。
		for _, body := range write(err) {
			if !strings.Contains(body, "原文案") {
				t.Fatalf("err=%v body=%s", err, body)
			}
		}
	}
}

// TestChatItemListBlockedUsesStopCode 验证会话商品查询遇到风控时返回停止类错误码。
func TestChatItemListBlockedUsesStopCode(t *testing.T) {
	// recorder 捕获错误响应。
	recorder := httptest.NewRecorder()
	// request 是会话商品查询请求。
	request := httptest.NewRequest(http.MethodGet, "/api/v1/chat/items", nil)
	(&Server{}).writeChatItemError(recorder, request, "", "list", stubBlocker("platform_risk_verification"), nil)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "platform_risk_verification") {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
