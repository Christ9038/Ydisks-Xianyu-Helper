package automation

import "testing"

// TestExtractTaskFromWS_RefundRequested 验证买家退款申请交易卡片解析为退款回调事件，且订单号可从卡片跳转链接取得。
func TestExtractTaskFromWS_RefundRequested(t *testing.T) {
	// raw 是参考项目记录的退款申请卡片形态：文案在 reminderContent，订单号在卡片 targetUrl。
	raw := mustMap(t, `{
	  "1":{"2":"62904549781@goofish","7":2,
	    "6":{"3":{"4":"26","5":"{\"dxCard\":{\"item\":{\"main\":{\"targetUrl\":\"fleamarket://order_detail?id=4410145690545023001&role=seller\",\"exContent\":{\"title\":\"买家申请退款\",\"button\":{\"text\":\"去处理\",\"targetUrl\":\"https://h5.m.goofish.com/refund?orderId=4410145690545023001\"}}}}}}"}},
	    "10":{
	      "reminderContent":"[我发起了退款申请]",
	      "senderUserId":"buyer-9",
	      "reminderUrl":"fleamarket://message_chat?itemId=item-9&peerUserId=buyer-9&sid=62904549781",
	      "extJson":"{\"contentType\":\"26\"}"
	    }}
	}`)
	// task 是解析出的退款回调事件。
	task := ExtractTaskFromWS("acc1", "cookie", raw)
	if task == nil || task.TriggerType != TriggerRefundRequested || task.OrderID != "4410145690545023001" ||
		task.ChatID != "62904549781" || task.BuyerID != "buyer-9" || task.ItemID != "item-9" {
		t.Fatalf("退款申请卡片解析错误: %+v", task)
	}
}

// TestExtractTaskFromWS_RefundRequestedRejectsUnsafeVariants 验证普通聊天文本、缺少订单号、买家侧卡片和后续退款进度卡片都不会触发退款回调。
func TestExtractTaskFromWS_RefundRequestedRejectsUnsafeVariants(t *testing.T) {
	// cases 列出不得触发退款回调的报文及原因。
	cases := map[string]string{
		"普通聊天文本": `{"1":{"2":"62904549781@goofish","7":2,"10":{"reminderContent":"我发起了退款申请，快处理","senderUserId":"buyer-9","extJson":"{\"contentType\":\"1\",\"updateKey\":\"62904549781:4410145690545023002:1:X:1\"}"}}}`,
		"缺少订单号":  `{"1":{"2":"62904549781@goofish","7":1,"10":{"reminderContent":"[我发起了退款申请]","senderUserId":"buyer-9","extJson":"{\"contentType\":\"26\"}"}}}`,
		"退款成功卡片": `{"1":{"2":"62904549781@goofish","7":1,"10":{"reminderContent":"[退款成功，钱款已原路退返]","senderUserId":"buyer-9","reminderUrl":"fleamarket://order_detail?id=4410145690545023003&role=seller","extJson":"{\"contentType\":\"26\"}"}}}`,
	}
	// name、payload 分别是用例名与报文。
	for name, payload := range cases {
		// task 是当前报文的解析结果。
		if task := ExtractTaskFromWS("acc1", "cookie", mustMap(t, payload)); task != nil && task.TriggerType == TriggerRefundRequested {
			t.Fatalf("%s 不应触发退款回调: %+v", name, task)
		}
	}
	// buyerSide 是当前账号作为买家时收到的同文案卡片。
	buyerSide := rawFields{orderRole: "buyer", contentType: "26", orderID: "o1", reminderContent: "[我发起了退款申请]"}
	if isRefundRequestedEvent(buyerSide) {
		t.Fatal("买家侧卡片不应触发卖家退款回调")
	}
	// systemCard 是系统消息方向的“买家申请退款”文案，应被识别。
	systemCard := rawFields{messageDirection: "1", orderID: "o2", redReminder: "[买家申请退款]"}
	if !isRefundRequestedEvent(systemCard) {
		t.Fatal("系统消息方向的买家申请退款应被识别")
	}
}
