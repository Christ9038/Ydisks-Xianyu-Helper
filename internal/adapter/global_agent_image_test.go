package adapter

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	chatapp "xianyu-go/internal/application/chat"
	domainchat "xianyu-go/internal/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/engine"
	"xianyu-go/internal/xianyu/mtop"
)

// globalAgentUploadClient 仅替换外部平台上传，保留真实聊天服务、凭证快照和本地消息持久化。
type globalAgentUploadClient struct {
	// Client 占位本测试不会调用的其他平台协议。
	mtop.Client
	// calls 由同步上传调用独占，验证真实上传链路只调用一次，不做自动重发。
	calls int
	// data 保存上传字节，用于确认真实下载结果到达既有上传端口。
	data []byte
}

// UploadChatImage 记录 data 并返回本地夹具平台地址，不连接闲鱼或更新真实凭证。
func (c *globalAgentUploadClient) UploadChatImage(_ context.Context, _, _, _ string, data []byte) (*mtop.ChatImageUpload, error) {
	c.calls++
	c.data = append([]byte(nil), data...)
	return &mtop.ChatImageUpload{URL: "https://uploaded.example/fixture.png", Width: 2, Height: 3}, nil
}

// TestGlobalAgentImageEndToEnd 覆盖真实个人配置→通用 Agent POST→远程图片下载→现有上传适配器→聊天发送与落库，不接触真实买家。
func TestGlobalAgentImageEndToEnd(t *testing.T) {
	// store、cleanup 是测试独占 SQLite 与资源清理，不使用应用数据目录。
	store, cleanup := newAdapterTestStore(t)
	defer cleanup()
	// pngData 是受控有效图片，走真实 MIME 和大小校验。
	var pngData bytes.Buffer
	// err 是本地 PNG 夹具编码错误。
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	// images 提供本地图片 URL，实际下载器保持既有出站策略，不替换为任意下载函数。
	images := httptest.NewServer(http.HandlerFunc( /* w、r 仅提供测试图片，不接受真实业务数据。 */ func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData.Bytes())
	}))
	defer images.Close()
	// agent 使用真实 v1 响应契约，text 和 image_url 由通用 Agent 层处理，不另建 AI Webhook。
	agent := httptest.NewServer(http.HandlerFunc( /* w、r 是本地 Agent 夹具的同步请求响应。 */ func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"handled":true,"working":false,"replies":[{"text":"配图回复","image_url":"` + images.URL + `/fixture.png"}]}`))
	}))
	defer agent.Close()
	// err 是明确开启用户一全局配置的持久化结果，默认行为仍由其他用例验证为关闭。
	if err := store.GlobalAgentReply.Upsert(t.Context(), "1", db.AgentReplyWrite{Enabled: true, EndpointURL: agent.URL, RequestTimeoutSeconds: 5, MaxSessionSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	// uploader 只替换真实闲鱼上传网络，不替换上传适配器和凭证归属。
	uploader := &globalAgentUploadClient{}
	// runtimeSender 是最终 WebSocket 边界的记录替身。
	runtimeSender := &coverageAutomationSender{}
	// chatService 复用线上相同的图片下载、上传、消息创建和发送状态收口。
	chatService := chatapp.NewWithSendingAndDownloader(NewChatRepository(store), NewChatOutgoingRepository(domainchat.New(store)),
		staticChatSenderProvider{sender: chatSender{sender: runtimeSender}}, NewChatImageUploader(store /* 返回唯一测试上传能力，不发起其他 MTOP 调用。 */, func() mtop.Client { return uploader }, nil), downloadAutomationImage)
	// replier 是生产使用的同一 Agent 回复器，实际账号仍为 cid。
	replier := engine.NewAgentReplier("cid", store, NewChatReplyDelivery(chatService), nil, nil)
	// result、err 是完整 Agent 轮次结果，Skip 表示已接手，禁止后续 AI 重复回复。
	result, err := replier.Reply(t.Context(), engine.ChatMessage{ChatID: "fixture-chat", SenderUserID: "fixture-buyer", Text: "请发图"})
	if err != nil || result == nil || !result.Skip {
		t.Fatal("全局 Agent 图片链路未接手成功")
	}
	if uploader.calls != 1 || !bytes.Equal(uploader.data, pngData.Bytes()) {
		t.Fatal("实际上传链路未收到原图片或发生重复上传")
	}
	if runtimeSender.imageURL != "https://uploaded.example/fixture.png" || runtimeSender.text != "配图回复" || runtimeSender.width != 2 || runtimeSender.height != 3 || !runtimeSender.automaticReply {
		t.Fatal("图片、文字或自动回复标记未经过既有聊天链路")
	}
	// sentCount 核对图片与文字均写入真实本地消息表，且归属实际账号，不是用户配置标识。
	var sentCount int
	// err 是实际消息状态的本地查询结果，不输出任何消息或凭证原文。
	if err := store.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM chat_messages WHERE cookie_id='cid' AND chat_id='fixture-chat' AND status='sent'`).Scan(&sentCount); err != nil {
		t.Fatal(err)
	}
	if sentCount != 2 {
		t.Fatalf("应保存两条成功消息，得到 %d", sentCount)
	}
}
