package chat

import (
	"context"
	"testing"
)

// TestSendReplyAcceptsLibraryImageOnly 验证只选择图片库图片、不写文字的回复能够发送。
func TestSendReplyAcceptsLibraryImageOnly(t *testing.T) {
	// sender 记录平台发送调用。
	sender := &sendSender{}
	// service 是具备图片库读取能力的聊天服务。
	service := WithLibraryImages(NewWithSending(nil, &sendRepository{}, sendProvider{sender: sender}, sendUploader{result: ImageUpload{URL: "https://cdn.example/lib.jpg", Width: 8, Height: 6}}),
		/* 回调参数依次为上下文、账号标识与图片标识，本用例不关心其值。 */ func(context.Context, string, int64) ([]byte, string, string, error) {
			return []byte("image"), "image/jpeg", "lib.jpg", nil
		})
	// result、err 是回复投递结果与错误。
	result, err := service.SendReply(context.Background(), ReplyInput{Session: Session{AccountID: "acc-1", ChatID: "chat-1", PeerUserID: "buyer-1"}, LibraryImageID: 7})
	if err != nil || result == nil || !result.ImageSent || len(sender.calls) != 1 || sender.calls[0] != "image" {
		t.Fatalf("result=%+v err=%v calls=%v", result, err, sender.calls)
	}
}
