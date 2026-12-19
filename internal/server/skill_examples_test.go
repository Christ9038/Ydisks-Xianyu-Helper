package server

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// skillExample 返回运营 Skill 中指定标记后的 JSON 示例。
func skillExample(t *testing.T, name string) string {
	t.Helper()
	// document、err 是 Skill 命令参考。
	document, err := os.ReadFile("../../skills/ydxianyu-operator/references/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	// _、rest、found 定位示例标记。
	_, rest, found := strings.Cut(string(document), "<!-- example:"+name+" -->\n```json\n")
	// example 是示例正文。
	example, _, closed := strings.Cut(rest, "\n```")
	if !found || !closed {
		t.Fatalf("缺少示例 %s", name)
	}
	return example
}

// TestSkillTemplateAndRuleExamplesAreAccepted 验证 Skill 的模板与规则示例能被真实接口接受。
func TestSkillTemplateAndRuleExamplesAreAccepted(t *testing.T) {
	t.Setenv("XIANYU_UPLOAD_DIR", t.TempDir())
	// srv、store、cleanup 是测试服务器。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是真实路由。
	handler := srv.Router()
	// api 是管理员客户端。
	api := adminAPI{t: t, handler: handler, cookie: loginHelper(t, handler)}
	// err 是写入示例商品错误。
	if err := store.Items.Upsert(context.Background(), &db.ItemInfoRow{CookieID: "acc1", ItemID: "ITEM", ItemTitle: "示例"}); err != nil {
		t.Fatal(err)
	}
	// cardID 是空库首个卡密组，对应示例中的数字 1。
	cardID := api.create("/api/v1/cards", map[string]any{"name": "示例卡", "type": "text", "text_content": "x", "enabled": true})
	// post 提交原始示例文本。
	post := func(path, body string) {
		t.Helper()
		// status、response 是创建结果。
		status, response := api.callRaw(http.MethodPost, path, body)
		if status >= 300 {
			t.Fatalf("%s 示例被拒绝: %d %s", path, status, response)
		}
	}
	post("/api/v1/delivery-templates", skillExample(t, "template"))
	if cardID != 1 {
		t.Fatalf("示例假定首个卡密组 ID 为 1，实际 %d", cardID)
	}
	post("/api/v1/automation-rules", strings.ReplaceAll(skillExample(t, "rule"), "ACCOUNT", "acc1"))
	post("/api/v1/cards", skillExample(t, "text-card"))
	// imageBody、imageType 是模板示例引用的首张资源库图片上传请求。
	imageBody, imageType := libraryUploadBody(t, map[string][]byte{"a.png": libraryPNG})
	// uploaded 是上传响应；空库首张图片对应示例中的数字 1。
	if uploaded := libraryRequest(t, handler, api.cookie, http.MethodPost, "/api/v1/library/images", imageType, imageBody); uploaded.Code != http.StatusOK {
		t.Fatalf("上传示例图片失败: %d %s", uploaded.Code, uploaded.Body.String())
	}
	post("/api/v1/library/product-templates", skillExample(t, "library-template"))
	// dataCard 是追加库存示例的目标卡密组。
	dataCard := api.create("/api/v1/cards", map[string]any{"name": "库存卡", "type": "data", "data_content": "A", "enabled": true})
	post("/api/v1/cards/"+itoa(dataCard)+"/append-data", skillExample(t, "card-append"))
	// quickReply 是替换账号占位符后的快捷回复示例。
	quickReply := strings.ReplaceAll(skillExample(t, "quick-reply"), "ACCOUNT", "acc1")
	// status、response 是快捷回复创建结果。
	if status, response := api.callRaw(http.MethodPost, "/api/v1/chat/quick-replies", quickReply); status >= 300 {
		t.Fatalf("快捷回复示例被拒绝: %d %s", status, response)
	}
	post("/api/v1/reply-rules/greetings", strings.NewReplacer("ACCOUNT", "acc1", "ITEM", "ITEM").Replace(skillExample(t, "greeting")))
	// path、name 是整体覆盖类接口与其示例标记。
	for path, name := range map[string]string{
		"/api/v1/reply-rules/items/acc1/ITEM": "item-reply",
		"/api/v1/settings/ai-reply/acc1":      "ai-reply",
		"/api/v1/items/acc1/ITEM/ai-settings": "item-ai",
		"/api/v1/agent-replies/acc1":          "agent-reply",
		"/api/v1/account-tasks/acc1":          "account-tasks",
	} {
		// status、response 是保存结果。
		if status, response := api.callRaw(http.MethodPut, path, skillExample(t, name)); status >= 300 {
			t.Fatalf("%s 示例被拒绝: %d %s", name, status, response)
		}
	}
}
