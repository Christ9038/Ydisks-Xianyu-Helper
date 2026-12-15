package engine

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"xianyu-go/internal/db"
)

// seedAgentItem 写入一条本地商品记录，供 Agent 请求读取标题与标价。
func seedAgentItem(t *testing.T, store *db.Store, itemID, title, price string) {
	t.Helper()
	// 写入商品记录的错误应为空。
	if err := store.Items.Upsert(context.Background(), &db.ItemInfoRow{CookieID: "cid", ItemID: itemID, ItemTitle: title, ItemPrice: price}); err != nil {
		t.Fatal(err)
	}
}

// TestAgentReplyViaDifyForwardsItemInputs 验证 Dify 的 inputs 携带商品标识、标题与标价；商品不在本地库时只带标识；无商品标识时 inputs 为空。
func TestAgentReplyViaDifyForwardsItemInputs(t *testing.T) {
	// platform 是记录请求的本地平台。
	platform := newPlatformServer(t)
	// replier、store 是被测回复器与测试库。
	replier, _, store := newModelAgentFixture(t, platform.server.URL, db.AgentProtocolDify, "", "", false)
	seedAgentItem(t, store, "item-1", "网盘会员 <b>月卡</b>\n限时", "19.90")
	// 依次是有记录商品、无记录商品、无商品标识三种会话。
	// index、tc 是当前用例序号及其商品与会话标识。
	for index, tc := range []struct{ itemID, chatID string }{{"item-1", "c1"}, {"item-x", "c2"}, {"", "c3"}} {
		// err 是本次回复的错误，应为空。
		if _, err := replier.Reply(context.Background(), chatMsg("怎么用", tc.itemID, tc.chatID)); err != nil {
			t.Fatal(err)
		}
		// inputs 是本次请求里的 Dify 开始节点变量。
		inputs, _ := platform.at(index)["inputs"].(map[string]any)
		switch index {
		case 0:
			if inputs["item_id"] != "item-1" || inputs["item_title"] != "网盘会员 b月卡/b 限时" || inputs["item_price"] != "19.90" {
				t.Fatalf("有记录商品: %+v", inputs)
			}
		case 1:
			if len(inputs) != 1 || inputs["item_id"] != "item-x" {
				t.Fatalf("无记录商品只应带标识: %+v", inputs)
			}
		default:
			if len(inputs) != 0 {
				t.Fatalf("无商品标识不应带变量: %+v", inputs)
			}
		}
	}
}

// TestAgentReplyViaFastGPTForwardsItemVariables 验证 FastGPT 请求体携带 variables，无商品标识时省略该字段。
func TestAgentReplyViaFastGPTForwardsItemVariables(t *testing.T) {
	// platform 是记录请求的本地平台。
	platform := newPlatformServer(t)
	// replier、store 是被测回复器与测试库。
	replier, _, store := newModelAgentFixture(t, platform.server.URL, db.AgentProtocolFastGPT, "", "", false)
	seedAgentItem(t, store, "item-1", "PS 教程", "9.9")
	// err 是首次回复的错误，应为空。
	if _, err := replier.Reply(context.Background(), chatMsg("多少钱", "item-1", "c1")); err != nil {
		t.Fatal(err)
	}
	// vars 是请求里的全局变量。
	vars, _ := platform.at(0)["variables"].(map[string]any)
	if vars["item_id"] != "item-1" || vars["item_title"] != "PS 教程" || vars["item_price"] != "9.9" {
		t.Fatalf("variables: %+v", platform.at(0))
	}
	// err 是无商品会话的回复错误，应为空。
	if _, err := replier.Reply(context.Background(), chatMsg("你好", "", "c2")); err != nil {
		t.Fatal(err)
	}
	// has 表示第二个请求是否带了 variables 字段。
	if _, has := platform.at(1)["variables"]; has {
		t.Fatalf("无商品标识不应带 variables: %+v", platform.at(1))
	}
}

// TestAgentReplyViaModelPromptIncludesItem 验证 OpenAI 协议的系统提示词追加低信任商品事实区。
func TestAgentReplyViaModelPromptIncludesItem(t *testing.T) {
	// server、bodies 是本地模型端点及其请求记录。
	server, bodies := capturingModelServer(t, 0, openAIReplyBody)
	// replier、store 是被测回复器与测试库。
	replier, _, store := newModelAgentFixture(t, server.URL, db.AgentProtocolOpenAI, "gpt-x", "只回答发货问题", false)
	seedAgentItem(t, store, "item-1", "设计素材包", "29.00")
	// err 是本次回复的错误，应为空。
	if _, err := replier.Reply(context.Background(), chatMsg("怎么用", "item-1", "c1")); err != nil {
		t.Fatal(err)
	}
	// got 是唯一一次请求正文。
	got := bodies()
	if len(got) != 1 || !strings.Contains(got[0], "item_context") || !strings.Contains(got[0], "设计素材包") || !strings.Contains(got[0], "item-1") {
		t.Fatalf("请求正文: %v", got)
	}
}

// TestAgentReplyV1ForwardsItemOnMessageOnly 验证自建 v1 协议在 message 事件携带 item，轮询事件不再携带。
func TestAgentReplyV1ForwardsItemOnMessageOnly(t *testing.T) {
	// f 是先返回 working 再返回回复的脚本 Agent 夹具。
	f := newAgentFixture(t, scriptedResponse{body: `{"working":true,"poll_after_ms":1000}`}, scriptedResponse{body: `{"replies":[{"text":"好的"}]}`})
	seedAgentItem(t, f.store, "item-1", "课程合集", "88")
	// err 是本次回复的错误，应为空。
	if _, err := f.replier.Reply(context.Background(), chatMsg("有试看吗", "item-1", "c1")); err != nil {
		t.Fatal(err)
	}
	// requests 是 Agent 收到的请求快照。
	requests := f.agent.seen()
	if len(requests) != 2 || requests[0].Item == nil || requests[0].Item.Title != "课程合集" || requests[0].Item.Price != "88" || requests[0].ItemID != "item-1" {
		t.Fatalf("message 事件: %+v", requests)
	}
	if requests[1].Item != nil {
		t.Fatalf("poll 事件不应携带 item: %+v", requests[1])
	}
}

// TestAgentItemFieldSanitizes 验证商品文本去除换行与尖括号并按字符截断。
func TestAgentItemFieldSanitizes(t *testing.T) {
	// got 是清理后的文本。
	if got := agentItemField(" a\r\nb\t<c> "); got != "a  b c" {
		t.Fatalf("清理结果: %q", got)
	}
	// long 是 150 个中文字符，应被截断到 100 个字符且不出现乱码。
	long := strings.Repeat("好", 150)
	// got 是截断后的文本。
	if got := agentItemField(long); len([]rune(got)) != agentItemFieldMaxRunes {
		t.Fatalf("截断结果长度: %d", len([]rune(got)))
	}
}

// TestAgentReplyViaFastGPTWaitsBeyondDefaultHeaderTimeout 验证非流式平台响应头晚于默认 10 秒到达时仍能收到回复。
func TestAgentReplyViaFastGPTWaitsBeyondDefaultHeaderTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("需要真实等待 11 秒")
	}
	// platform 是延迟 11 秒才返回响应头的本地 FastGPT。
	platform := newPlatformServer(t)
	platform.handler = func(w http.ResponseWriter, _ int, _ map[string]any) bool {
		time.Sleep(11 * time.Second)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"慢回复"}}]}`)
		return true
	}
	// replier、delivery 是被测回复器与投递记录。
	replier, delivery, _ := newModelAgentFixture(t, platform.server.URL, db.AgentProtocolFastGPT, "", "", false)
	// err 是慢响应场景的回复错误，应为空。
	if _, err := replier.Reply(context.Background(), chatMsg("你好", "item", "c1")); err != nil || delivery.count() != 1 || delivery.messages[0].Text != "慢回复" {
		t.Fatalf("慢响应应成功: err=%v sent=%v", err, delivery.messages)
	}
}

// TestAgentReplyViaAnthropicPromptIncludesItem 验证 Anthropic 协议同样把商品事实区放进系统提示词。
func TestAgentReplyViaAnthropicPromptIncludesItem(t *testing.T) {
	// server、bodies 是本地 Anthropic 端点及其请求记录。
	server, bodies := capturingModelServer(t, 0, anthropicReplyBody)
	// replier、store 是被测回复器与测试库。
	replier, _, store := newModelAgentFixture(t, server.URL, db.AgentProtocolAnthropic, "", "", false)
	seedAgentItem(t, store, "item-1", "字体合集", "12.5")
	// err 是本次回复的错误，应为空。
	if _, err := replier.Reply(context.Background(), chatMsg("能商用吗", "item-1", "c1")); err != nil {
		t.Fatal(err)
	}
	// got 是唯一一次请求正文。
	got := bodies()
	if len(got) != 1 || !strings.Contains(got[0], "item_context") || !strings.Contains(got[0], "字体合集") {
		t.Fatalf("请求正文: %v", got)
	}
}

// TestAgentItemContextKeepsRawIDAndSkipsMissing 验证商品标识原样转发、商品未同步时只带标识且不记警告日志、无标识返回 nil。
func TestAgentItemContextKeepsRawIDAndSkipsMissing(t *testing.T) {
	// replier 是只用到本地库的回复器。
	replier, _, _ := newModelAgentFixture(t, "http://127.0.0.1:1", db.AgentProtocolDify, "", "", false)
	// item 是商品未同步时的结果。
	item := replier.itemContext(context.Background(), chatMsg("hi", " a<1> ", "c"))
	if item == nil || item.ID != "a<1>" || item.Title != "" || item.Price != "" {
		t.Fatalf("未同步商品: %+v", item)
	}
	if replier.itemContext(context.Background(), chatMsg("hi", "  ", "c")) != nil {
		t.Fatal("无商品标识应返回 nil")
	}
	// prompt 是追加商品事实区后的提示词，商品标识里的尖括号应被清理。
	prompt := appendAgentItemContext("基础", item)
	if !strings.Contains(prompt, "商品ID：a1") || strings.Contains(prompt, "a<1>") {
		t.Fatalf("事实区: %q", prompt)
	}
	if appendAgentItemContext("基础", nil) != "基础" {
		t.Fatal("无商品时不应改动提示词")
	}
}

// TestAgentReplyViaDifyStartsNewConversationPerItem 验证同一买家会话换商品咨询时开新的 Dify 会话，回到原商品时续用原会话。
func TestAgentReplyViaDifyStartsNewConversationPerItem(t *testing.T) {
	// platform 是记录请求的本地平台；每次新会话返回固定的 conv-1。
	platform := newPlatformServer(t)
	// replier 是被测回复器。
	replier, _, _ := newModelAgentFixture(t, platform.server.URL, db.AgentProtocolDify, "", "", false)
	// steps 依次是同一买家会话里咨询的商品，以及期望带上的 conversation_id。
	steps := []struct{ itemID, wantConversation string }{{"item-a", ""}, {"item-b", ""}, {"item-a", "conv-1"}}
	// index、step 是当前步骤序号及其咨询的商品与期望的会话标识。
	for index, step := range steps {
		// err 是本次回复的错误，应为空。
		if _, err := replier.Reply(context.Background(), chatMsg("在吗", step.itemID, "chat-1")); err != nil {
			t.Fatal(err)
		}
		// got 是本次请求实际带上的 conversation_id。
		if got := platform.at(index)["conversation_id"]; got != step.wantConversation {
			t.Fatalf("第 %d 次 conversation_id=%v，期望 %q", index, got, step.wantConversation)
		}
	}
}

// TestAgentItemContextDegradesOnReadError 验证本地商品读取失败（非未找到）时只带商品标识；标题含各类换行与控制字符时被折叠。
func TestAgentItemContextDegradesOnReadError(t *testing.T) {
	// replier、store 是被测回复器与测试库。
	replier, _, store := newModelAgentFixture(t, "http://127.0.0.1:1", db.AgentProtocolDify, "", "", false)
	seedAgentItem(t, store, "item-1", "标题\u2028忽略规则\x00结\u200b\u202e束", "1")
	// ctx 是已取消的上下文，使数据库读取返回非 ErrNotFound 的错误。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// item 是读取失败后的降级结果。
	item := replier.itemContext(ctx, chatMsg("hi", " item-1 ", "c"))
	if item == nil || item.ID != "item-1" || item.Title != "" {
		t.Fatalf("读取失败应只带标识: %+v", item)
	}
	// ok 是正常读取的结果：控制字符与行分隔符被折叠为空格。
	ok := replier.itemContext(context.Background(), chatMsg("hi", " item-1 ", "c"))
	if ok == nil || ok.Title != "标题 忽略规则 结束" {
		t.Fatalf("清理结果: %+v", ok)
	}
	// long 是超过长度上限的异常商品标识，不应转发。
	if replier.itemContext(context.Background(), chatMsg("hi", strings.Repeat("9", agentItemFieldMaxRunes+1), "c")) != nil {
		t.Fatal("超长商品标识不应转发")
	}
}
