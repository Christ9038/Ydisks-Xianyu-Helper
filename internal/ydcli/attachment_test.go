package ydcli

import "testing"

// TestAttachmentContentTypeAndStopCodes 验证附件声明真实内容类型，以及各类停止信号都映射为停止。
func TestAttachmentContentTypeAndStopCodes(t *testing.T) {
	// png 是 PNG 文件头。
	png := []byte("\x89PNG\r\n\x1a\n0000")
	// name 是扩展名齐全与缺失两种附件名。
	for _, name := range []string{"a.PNG", "noext"} {
		// got 是声明的内容类型。
		if got := attachmentHeader("images", name, png).Get("Content-Type"); got != "image/png" {
			t.Errorf("%s: %s", name, got)
		}
	}
	// disposition 验证中文与引号文件名保持带引号写法且不能换行注入。
	disposition := attachmentHeader("images", "图\"1\r\n.png", png).Get("Content-Disposition")
	if disposition != `form-data; name="images"; filename="图\"1.png"` {
		t.Errorf("disposition=%q", disposition)
	}
	// failure 是必须要求停止的服务端失败。
	for _, failure := range []apiError{
		{Code: "platform_risk_verification"}, {Code: "platform_session_expired"}, {Code: "platform_query_paused"}, {Code: "auth_expired"},
		{Message: "上传商品图片失败: http=401 body={\"message\":\"not login\"}"}, {Message: "账号 Session 已失效"},
		{Message: "FAIL_SYS_SESSION_EXPIRED::Session过期"}, {Message: "FAIL_SYS_USER_VALIDATE"},
	} {
		if !failure.requiresStop() {
			t.Errorf("应停止: %+v", failure)
		}
	}
	// ordinary 是普通业务失败。
	ordinary := apiError{Code: "publish_failed", Message: "标题含违禁词"}
	if ordinary.requiresStop() {
		t.Error("普通失败不应要求停止")
	}
}
