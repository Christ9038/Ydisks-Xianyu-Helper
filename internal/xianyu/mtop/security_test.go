package mtop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// TestParseViolation 用真实接口响应验证 parseViolation 的字段映射与状态枚举。
func TestParseViolation(t *testing.T) {
	// punishing 是处罚中记录（status=0）的真实响应片段。
	punishing := `{
	  "punishId": 1206345041129,
	  "punishTitle": "7天内无法发布商品及互动信息",
	  "punishReason": null,
	  "punishResult": "立即下架全部商品; 立即闲鱼违规通知",
	  "point": 0,
	  "pointPunish": 1,
	  "punishTime": 1797654059000,
	  "punishEndTime": 1798258859000,
	  "status": 0,
	  "ruleCode": "jslmyy_2sxz_xqzjd_62_7tnwffbspjhdxx_o",
	  "viewConfig": {
	    "viewConfig": {
	      "punishTitleFromPc": "严重违规或多次重复违规",
	      "punishReasonFromPc": "因严重违规或多次重复违规，闲气值被扣分达到 80 分（含）以下",
	      "punishResultFromPc": "下架全部商品，拉停所有直播中/暂停/中断的直播间"
	    }
	  }
	}`
	// raw 是解析后的平台条目。
	var raw map[string]any
	// err 保存 JSON 解析错误。
	if err := json.Unmarshal([]byte(punishing), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// v 是解析出的违规记录。
	v := parseViolation(raw)
	if v.Status != ViolationStatusPunishing {
		t.Errorf("status = %d, want %d", v.Status, ViolationStatusPunishing)
	}
	if v.StatusText != "处罚中" {
		t.Errorf("statusText = %q, want 处罚中", v.StatusText)
	}
	if v.PunishID != "1206345041129" {
		t.Errorf("punishID = %q", v.PunishID)
	}
	if v.Title != "严重违规或多次重复违规" {
		t.Errorf("title = %q（应优先取 PC 展示文案）", v.Title)
	}
	if v.Reason != "因严重违规或多次重复违规，闲气值被扣分达到 80 分（含）以下" {
		t.Errorf("reason = %q", v.Reason)
	}
	if v.Impact != "下架全部商品，拉停所有直播中/暂停/中断的直播间" {
		t.Errorf("impact = %q", v.Impact)
	}
	if v.Point != 0 {
		t.Errorf("point = %d, want 0（闲气值扣分取 point 字段，不取 pointPunish）", v.Point)
	}
	if v.PunishTime != 1797654059000 {
		t.Errorf("punishTime = %d", v.PunishTime)
	}
}

// TestParseViolationFinished 验证处罚完结记录（status=1）在无 viewConfig 时回退顶层字段。
func TestParseViolationFinished(t *testing.T) {
	// finished 是处罚完结记录的真实响应片段。
	finished := `{
	  "punishId": "1206917372778",
	  "punishTitle": "发布涉嫌出售盗版商品",
	  "punishReason": "闲鱼平台目前收到权利人发起侵权投诉",
	  "punishResult": "删除商品; 闲鱼违规通知",
	  "point": 0,
	  "punishTime": 1766536930000,
	  "status": 1
	}`
	// raw 是解析后的平台条目。
	var raw map[string]any
	// err 保存 JSON 解析错误。
	if err := json.Unmarshal([]byte(finished), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// v 是解析出的违规记录。
	v := parseViolation(raw)
	if v.Status != ViolationStatusFinished || v.StatusText != "处罚完结" {
		t.Errorf("status/statusText = %d/%q, want 处罚完结", v.Status, v.StatusText)
	}
	if v.Title != "发布涉嫌出售盗版商品" {
		t.Errorf("title = %q", v.Title)
	}
	if v.Point != 0 {
		t.Errorf("point = %d, want 0", v.Point)
	}
}

// TestViolationStatusText 验证状态枚举到中文文案的映射。
func TestViolationStatusText(t *testing.T) {
	// cases 是状态值到期望文案的映射。
	cases := map[int]string{
		ViolationStatusPunishing: "处罚中",
		ViolationStatusFinished:  "处罚完结",
		ViolationStatusPending:   "待处罚",
		999:                      "未知",
	}
	// status, want 是当前遍历的状态值与期望文案。
	for status, want := range cases {
		// got 保存状态值映射出的中文文案。
		if got := violationStatusText(status); got != want {
			t.Errorf("violationStatusText(%d) = %q, want %q", status, got, want)
		}
	}
}

// TestParseViolationDetail 用真实详情响应片段验证商品类、订单类和空关联对象三种解析结果。
func TestParseViolationDetail(t *testing.T) {
	// itemPayload 是违规关联商品（contentType=ITEM）的真实响应片段，itemId 为数字。
	itemPayload := `{
	  "punishId": 1206345041129,
	  "violationContent": {
	    "contentType": "ITEM",
	    "itemId": 1108876813178,
	    "title": "其它-猫将军《测试商品》",
	    "pictureUrl": "https://img.alicdn.example/item.png"
	  }
	}`
	// orderPayload 是违规关联订单（ORDER）的响应片段，只有 itemTitle 没有商品标题字段。
	orderPayload := `{
	  "punishId": "1206345041130",
	  "violationContent": {
	    "contentType": "ORDER",
	    "itemTitle": "订单关联商品名称",
	    "pcJumpLink": "https://example.invalid/order"
	  }
	}`
	// emptyPayload 是无关联对象的详情响应，违规编号回退请求编号。
	emptyPayload := `{
	  "punishId": null,
	  "violationContent": null
	}`
	// cases 是详情响应片段、请求违规编号与期望解析结果。
	cases := []struct {
		// name 是当前子用例名称。
		name string
		// payload 是平台详情响应的 data.data 片段。
		payload string
		// requestedID 是请求时携带的违规编号。
		requestedID int64
		// want 是期望解析出的违规编号与关联商品字段。
		want ViolationDetail
	}{
		{name: "商品类违规", payload: itemPayload, requestedID: 1206345041129, want: ViolationDetail{PunishID: "1206345041129", ItemID: "1108876813178", ItemTitle: "其它-猫将军《测试商品》"}},
		{name: "订单类违规", payload: orderPayload, requestedID: 1206345041130, want: ViolationDetail{PunishID: "1206345041130", ItemID: "", ItemTitle: "订单关联商品名称"}},
		{name: "无关联对象", payload: emptyPayload, requestedID: 1206345041131, want: ViolationDetail{PunishID: "1206345041131", ItemID: "", ItemTitle: ""}},
	}
	// testCase 是当前遍历的详情解析用例。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// raw 是解码后的 data.data 对象。
			raw := map[string]any{}
			// err 保存测试片段的 JSON 解码错误。
			if err := json.Unmarshal([]byte(testCase.payload), &raw); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			// got 是解析器返回的详情结果。
			got := parseViolationDetail(testCase.requestedID, raw)
			if got != testCase.want {
				t.Errorf("parseViolationDetail() = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

// TestSecurityDecodeFailureRecognizesFinalPage 验证重定向后的登录页即使内嵌验证码脚本也按登录失效处理，验证页按风控处理，其余网页只算解析失败。
func TestSecurityDecodeFailureRecognizesFinalPage(t *testing.T) {
	// testCase 是最终响应及期望分类。
	for _, testCase := range []struct {
		// address 是重定向后的最终地址。
		address string
		// status 是 HTTP 状态码。
		status int
		// body 是响应正文。
		body string
		// want 是期望的错误分类。
		want MTopErrorKind
	}{
		{"https://login.taobao.com/member/login.jhtml", 200, `<html><script src="/captcha.js"></script></html>`, MTopErrorSessionExpired},
		{"https://login.goofish.com/", 200, "<html>请登录</html>", MTopErrorSessionExpired},
		{"https://h5api.m.goofish.com/h5/x", 401, "unauthorized", MTopErrorSessionExpired},
		{"https://h5api.m.goofish.com/punish", 200, "<html>请稍候</html>", MTopErrorRiskVerification},
		{"https://h5api.m.goofish.com/h5/x", 200, "<html>系统繁忙</html>", MTopErrorDecode},
	} {
		// client 直接返回最终响应，模拟重定向已完成。
		client := &ClientImpl{HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			// final 是重定向后的请求。
			final, err := http.NewRequest(http.MethodGet, testCase.address, nil)
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: testCase.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(testCase.body)), Request: final}, nil
		})}}
		// err 是违规详情查询错误。
		_, err := client.FetchViolationDetail(context.Background(), "unb=1; _m_h5_tk=token_1", 1)
		// kind 是结构化错误分类。
		if kind, _ := MTopErrorKindOf(err); kind != testCase.want {
			t.Errorf("%s HTTP %d：分类=%v，应为 %v，err=%v", testCase.address, testCase.status, kind, testCase.want, err)
		}
	}
}
