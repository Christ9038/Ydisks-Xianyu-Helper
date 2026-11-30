package mtopsim_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"xianyu-go/internal/xianyu/mtop/mtopsim"
)

// TestUploadChatImageFlow 验证聊天图片经上传主机一次完成，上传失败时返回错误且不重试。
func TestUploadChatImageFlow(t *testing.T) {
	// gateway、client、cookie 是独立的平台状态、真实客户端和卖家 Cookie。
	gateway, client, cookie := newSellerGateway(t)
	// ctx 是请求上下文。
	ctx := context.Background()
	// uploaded、err 是上传结果。
	uploaded, err := client.UploadChatImage(ctx, cookie, "a.png", "image/png", []byte("png-a"))
	if err != nil || !strings.Contains(uploaded.URL, "/sim/"+sellerID+"/") || uploaded.Width <= 0 || uploaded.Height <= 0 {
		t.Fatalf("上传: %+v err=%v", uploaded, err)
	}
	if sequence := strings.Join(gateway.CallSequence(), ","); sequence != mtopsim.APIUpload { // sequence 是平台收到的接口序列。
		t.Fatalf("应只请求一次上传: %s", sequence)
	}
	gateway.ResetCalls()
	gateway.InjectFault(mtopsim.APIUpload, mtopsim.Fault{HTTPStatus: http.StatusBadGateway, Body: "bad gateway"})
	// err 是上传失败结果。
	if _, err := client.UploadChatImage(ctx, cookie, "a.png", "image/png", []byte("png-a")); err == nil || gateway.CallCount(mtopsim.APIUpload) != 1 {
		t.Fatalf("上传失败应返回错误且不重试: err=%v calls=%v", err, gateway.CallSequence())
	}
}
