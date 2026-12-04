package mtop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestFetchOrderDetailSuccessWithSpecAndStatus: 完整解析 utArgs/components，含 spec。
func TestFetchOrderDetailSuccessWithSpecAndStatus(t *testing.T) {
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"4"},"components":[{"render":"orderInfoVO","data":{"itemInfo":{"buyAmount":"3","specName":"颜色","specValue":"红色"},"priceInfo":{"amount":{"value":"88.00"}}}}]}}`)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// res、err 用于本次流程后续判断的res、err
	res, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if res.Quantity != "3" || res.SpecName != "颜色" || res.SpecValue != "红色" ||
		res.OrderStatus != "4" || res.Amount != "88.00" {
		t.Fatalf("res=%+v", res)
	}
}

// TestFetchOrderDetailParsesBuyerRatedFlag 验证订单详情可解析明确的买家已评布尔字段。
func TestFetchOrderDetailParsesBuyerRatedFlag(t *testing.T) {
	// server 返回含 rateInfo.buyerRate=true 的订单详情。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"components":[{"render":"orderInfoVO","data":{"itemInfo":{"buyAmount":"1"},"priceInfo":{"amount":{"value":"1.00"}},"rateInfo":{"buyerRate":true}}}]}}`)
	}))
	defer server.Close()
	// client 使用本地服务替代平台接口。
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// result、err 保存解析结果。
	result, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-rated")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if !result.BuyerRatedKnown || !result.BuyerRated {
		t.Fatalf("应识别买家已评: %+v", result)
	}
}

// TestFetchOrderDetailBuyerInviteCopyIsNotRated 验证“快给ta一个评价吧”不得被当成买家已评。
func TestFetchOrderDetailBuyerInviteCopyIsNotRated(t *testing.T) {
	// server 返回卖家侧评价邀请文案，不含买家已评布尔字段。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"components":[{"render":"orderInfoVO","data":{"itemInfo":{"buyAmount":"1"},"tip":"快给ta一个评价吧"}}]}}`)
	}))
	defer server.Close()
	// client 使用本地服务替代平台接口。
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// result、err 保存解析结果。
	result, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-invite")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if result.BuyerRatedKnown || result.BuyerRated {
		t.Fatalf("评价邀请文案不得当作买家已评: %+v", result)
	}
}

// TestMergeBuyerRatedFromOppositeTip 验证“对方已评价”固定文案可确认为买家已评。
func TestMergeBuyerRatedFromOppositeTip(t *testing.T) {
	// result 保存合并后的详情字段。
	result := &OrderDetailResult{}
	mergeBuyerRatedFromOrderDetailNode(map[string]any{"tip": "对方已评价"}, result)
	if !result.BuyerRatedKnown || !result.BuyerRated {
		t.Fatalf("对方已评价应确认为已评: %+v", result)
	}
}

// TestFetchOrderDetailSuccessWithCombinedSKUText 验证多规格订单以 skuText 返回时仍能提取规则匹配字段。
func TestFetchOrderDetailSuccessWithCombinedSKUText(t *testing.T) {
	// server 返回闲鱼多规格订单详情的组合 SKU 文本形状。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// w、r 分别用于写回本地订单详情响应和读取测试请求。
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"components":[{"render":"orderInfoVO","data":{"itemInfo":{"buyAmount":"1","skuInfo":{"skuText":"总量：月卡"}},"priceInfo":{"amount":{"value":"9.90"}}}}]}}`)
	}))
	defer server.Close()

	// client 使用本地服务替代闲鱼接口，验证解析逻辑而不触发真实平台请求。
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// result、err 保存订单详情解析结果及错误。
	result, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if result.SpecName != "总量" || result.SpecValue != "月卡" {
		t.Fatalf("spec=(%q,%q) want (总量,月卡)", result.SpecName, result.SpecValue)
	}
}

// TestFetchOrderDetailSupportsObjectComponentsAndEncodedItemInfo 验证组件对象及二次编码商品节点仍能提取多规格订单。
func TestFetchOrderDetailSupportsObjectComponentsAndEncodedItemInfo(t *testing.T) {
	// server 返回平台把 components 改成对象、itemInfo 改成 JSON 文本时的详情响应。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"2"},"components":{"orderInfo":{"render":"orderInfoVO","data":{"itemInfo":"{\"buyAmount\":\"1\",\"skuInfo\":{\"skuProperties\":[{\"name\":\"时长\",\"value\":\"周卡\"},{\"name\":\"等级\",\"value\":\"初级会员\"}]}}","priceInfo":{"amount":{"value":"0.10"}}}}}}}`)
	}))
	defer server.Close()

	// client 使用本地 HTTP 服务替代闲鱼详情接口，隔离真实账号和平台请求。
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// result、err 保存兼容新响应结构后的订单详情结果及错误。
	result, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if result.Quantity != "1" || result.SpecName != "时长；等级" || result.SpecValue != "周卡；初级会员" ||
		result.OrderStatus != "2" || result.Amount != "0.10" {
		t.Fatalf("result=%+v", result)
	}
}

// TestOrderSpecFromItemInfoSupportsPlatformShapes 验证订单规格解析兼容平台字段、嵌套对象和空格格式。
func TestOrderSpecFromItemInfoSupportsPlatformShapes(t *testing.T) {
	// cases 覆盖当前订单详情接口已知的规格字段形状及无效文本。
	cases := []struct {
		name     string
		itemInfo map[string]any
		wantName string
		wantVal  string
	}{
		{name: "explicit fields", itemInfo: map[string]any{"specName": "总量", "specValue": "年卡"}, wantName: "总量", wantVal: "年卡"},
		{name: "explicit partial plus combined text prefers complete", itemInfo: map[string]any{"specName": "颜色", "specValue": "红色", "skuText": "颜色：红色；尺码：M"}, wantName: "颜色；尺码", wantVal: "红色；M"},
		{name: "snake case fields", itemInfo: map[string]any{"spec_name": "总量", "spec_value": "永久"}, wantName: "总量", wantVal: "永久"},
		{name: "sku text", itemInfo: map[string]any{"skuText": "总量:月卡"}, wantName: "总量", wantVal: "月卡"},
		{name: "nested sku", itemInfo: map[string]any{"skuInfo": map[string]any{"skuText": "总量 月卡"}}, wantName: "总量", wantVal: "月卡"},
		{name: "nested sku text", itemInfo: map[string]any{"skuInfo": "时长:周卡;等级:初级会员"}, wantName: "时长；等级", wantVal: "周卡；初级会员"},
		{name: "partial top nested complete", itemInfo: map[string]any{"specName": "颜色", "skuInfo": map[string]any{"skuText": "尺码：M"}}, wantName: "尺码", wantVal: "M"},
		{name: "multiple specs preserve every pair", itemInfo: map[string]any{"skuText": "颜色：红色；尺码：M"}, wantName: "颜色；尺码", wantVal: "红色；M"},
		{name: "mixed delimiters preserve pair order", itemInfo: map[string]any{"skuText": "颜色=红色,尺码:M|版本：专业"}, wantName: "颜色；尺码；版本", wantVal: "红色；M；专业"},
		{name: "structured sku properties", itemInfo: map[string]any{"skuProperties": []any{map[string]any{"name": "颜色", "value": "红色"}, map[string]any{"spec_name": "尺码", "spec_value": "M"}}}, wantName: "颜色；尺码", wantVal: "红色；M"},
		{name: "nested structured sku properties", itemInfo: map[string]any{"skuInfo": []any{map[string]any{"name": "颜色", "value": "红色"}, map[string]any{"name": "尺码", "value": "M"}}}, wantName: "颜色；尺码", wantVal: "红色；M"},
		{name: "structured invalid entries skipped", itemInfo: map[string]any{"skuProps": []any{map[string]any{"name": "颜色"}, map[string]any{"name": "尺码", "value": "M"}}}, wantName: "尺码", wantVal: "M"},
		{name: "embedded comma remains in value", itemInfo: map[string]any{"skuText": "套餐：红,蓝；时长：一年"}, wantName: "套餐；时长", wantVal: "红,蓝；一年"},
		{name: "embedded colon remains after first separator", itemInfo: map[string]any{"skuText": "区域：华东:上海；版本：标准"}, wantName: "区域；版本", wantVal: "华东:上海；标准"},
		{name: "malformed segment does not erase valid pairs", itemInfo: map[string]any{"skuText": "颜色：红色；无效；尺码：M"}, wantName: "颜色；尺码", wantVal: "红色；M"},
		{name: "slash remains value", itemInfo: map[string]any{"skuText": "套餐:S/M"}, wantName: "套餐", wantVal: "S/M"},
		{name: "partial values do not match", itemInfo: map[string]any{"specName": "颜色", "skuText": "尺码："}, wantName: "颜色", wantVal: ""},
		{name: "invalid text", itemInfo: map[string]any{"skuText": "月卡"}},
	}
	// tc 表示当前规格解析测试场景。
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// gotName、gotValue 保存当前响应形状解析出的规格名称和值。
			gotName, gotValue := orderSpecFromItemInfo(tc.itemInfo)
			if gotName != tc.wantName || gotValue != tc.wantVal {
				t.Fatalf("spec=(%q,%q) want (%q,%q)", gotName, gotValue, tc.wantName, tc.wantVal)
			}
		})
	}
}

// TestOrderSpecFromItemInfoHandlesNilInput 验证缺少商品信息时不产生虚假规格。
func TestOrderSpecFromItemInfoHandlesNilInput(t *testing.T) {
	// gotName、gotValue 保存空商品信息的规格解析结果。
	gotName, gotValue := orderSpecFromItemInfo(nil)
	if gotName != "" || gotValue != "" {
		t.Fatalf("nil item info=(%q,%q)", gotName, gotValue)
	}
}

// TestFetchOrderDetailSessionExpired 验证平台明确要求重新登录时不进入 token 重试。
func TestFetchOrderDetailSessionExpired(t *testing.T) {
	// server 返回平台会话过期响应。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"ret":["FAIL_SYS_SESSION_EXPIRED::会话过期"]}`)
	}))
	defer server.Close()
	// client 使用本地服务替代闲鱼详情接口。
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL}
	// _, err 保存会话过期处理结果。
	_, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err == nil || !strings.Contains(err.Error(), "订单详情接口") {
		t.Fatalf("session expired error=%v", err)
	}
}

// TestSplitOrderSpecTextHandlesSegments 验证组合规格文本覆盖分隔符、组合维度和异常片段。
func TestSplitOrderSpecTextHandlesSegments(t *testing.T) {
	// cases 保存组合规格文本及预期拆分结果。
	cases := []struct {
		// name 是子测试名称。
		name string
		// raw 是平台返回的组合规格文本。
		raw string
		// wantName 是预期的规格名称。
		wantName string
		// wantValue 是预期的规格值。
		wantValue string
	}{
		{name: "semicolon", raw: "颜色；尺码：M", wantName: "尺码", wantValue: "M"},
		{name: "comma", raw: "颜色,尺码=42", wantName: "尺码", wantValue: "42"},
		{name: "all pairs", raw: "颜色:红;尺码=M\n版本=专业", wantName: "颜色；尺码；版本", wantValue: "红；M；专业"},
		{name: "value contains comma", raw: "套餐:红,蓝；时长:一年", wantName: "套餐；时长", wantValue: "红,蓝；一年"},
		{name: "value contains slash", raw: "套餐:S/M；时长:一年", wantName: "套餐；时长", wantValue: "S/M；一年"},
		{name: "malformed middle", raw: "颜色:红；错误；尺码:M", wantName: "颜色；尺码", wantValue: "红；M"},
		{name: "empty", raw: "  ", wantName: "", wantValue: ""},
		{name: "invalid", raw: "没有分隔符", wantName: "", wantValue: ""},
		{name: "blank sides", raw: ":值", wantName: "", wantValue: ""},
	}
	for /* item 表示当前组合规格解析场景。 */ _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			// gotName、gotValue 保存当前组合规格拆分结果。
			gotName, gotValue := splitOrderSpecText(item.raw)
			if gotName != item.wantName || gotValue != item.wantValue {
				t.Fatalf("splitOrderSpecText(%q)=(%q,%q), want (%q,%q)", item.raw, gotName, gotValue, item.wantName, item.wantValue)
			}
		})
	}
}

// TestFetchOrderDetailMissingBuyAmountKeepsQuantityEmpty: components 无 buyAmount 时 Quantity 保持为空，绝不默认成 "1" 导致少发卡密。
func TestFetchOrderDetailMissingBuyAmountKeepsQuantityEmpty(t *testing.T) {
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"components":[{"render":"orderInfoVO","data":{"itemInfo":{}}}]}}`)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// res、err 用于本次流程后续判断的res、err
	res, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if res.Quantity != "" {
		t.Fatalf("缺少 buyAmount 时 Quantity=%q，应保持为空", res.Quantity)
	}
}

// TestFetchOrderDetailNonSuccessRet: 非 token 过期的失败 ret。
func TestFetchOrderDetailNonSuccessRet(t *testing.T) {
	// requests 用于本次流程后续判断的请求列表
	var requests atomic.Int32
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		fmt.Fprint(w, `{"ret":["FAIL_BIZ_ORDER_NOT_FOUND::订单不存在"]}`)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// err 用于本次流程后续判断的err
	_, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err == nil || !strings.Contains(err.Error(), "订单详情接口返回非成功") {
		t.Fatalf("err=%v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests=%d want 1（非 token 过期不重试）", requests.Load())
	}
}

// TestFetchOrderDetailParseFailure: 响应非 JSON。
func TestFetchOrderDetailParseFailure(t *testing.T) {
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `broken{`)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// err 用于本次流程后续判断的err
	_, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err == nil || !strings.Contains(err.Error(), "解析订单详情响应失败") {
		t.Fatalf("err=%v", err)
	}
}

// TestFetchOrderDetailRequestError: 网络层错误。
func TestFetchOrderDetailRequestError(t *testing.T) {
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// err 用于本次流程后续判断的err
	_, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err == nil || !strings.Contains(err.Error(), "订单详情请求失败") {
		t.Fatalf("err=%v", err)
	}
}

// TestFetchOrderDetailTokenExpiredRetriesWithResponseCookie 使用 t 验证新签名 Cookie 可以直接重试详情，不调用账号续期。
func TestFetchOrderDetailTokenExpiredRetriesWithResponseCookie(t *testing.T) {
	// requests 用于本次流程后续判断的请求列表
	var requests atomic.Int32
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// attempt 用于本次流程后续判断的尝试次数
		attempt := requests.Add(1)
		if attempt == 1 {
			http.SetCookie(w, &http.Cookie{Name: "_m_h5_tk", Value: "newtoken_5", Path: "/"})
			fmt.Fprint(w, `{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"]}`)
			return
		}
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"3"},"components":[{"render":"orderInfoVO","data":{"itemInfo":{"buyAmount":"1"},"priceInfo":{"amount":{"value":"9.90"}}}}]}}`)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// result、err 保存单次 Token 过期响应的返回结果和错误。
	result, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err != nil || result == nil || result.Amount != "9.90" || !strings.Contains(result.UpdatedCookies, "_m_h5_tk=newtoken_5") {
		t.Fatalf("Token 换签重试未成功: err=%v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests=%d want 2", requests.Load())
	}
}

// TestFetchOrderDetailTokenExpiredRefreshesInline 使用 t 验证详情 Token 过期调用既有刷新方法并仅重试一次。
func TestFetchOrderDetailTokenExpiredRefreshesInline(t *testing.T) {
	// orderReqs 用于本次流程后续判断的订单Reqs
	var orderReqs atomic.Int32
	// tokenReqs 记录独立 Token 刷新次数，防止遗漏刷新或形成循环。
	var tokenReqs atomic.Int32
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api") == "mtop.taobao.idlemessage.pc.login.token" {
			tokenReqs.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "_m_h5_tk", Value: "refreshed_7", Path: "/"})
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"accessToken":"a"}}`)
			return
		}
		// attempt 用于本次流程后续判断的尝试次数
		attempt := orderReqs.Add(1)
		if attempt == 1 {
			fmt.Fprint(w, `{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"]}`)
			return
		}
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"3"},"components":[{"render":"orderInfoVO","data":{"priceInfo":{"amount":{"value":"5.00"}}}}]}}`)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/o", TokenURL: server.URL + "/t"}
	// ctx、cancel 用于本次流程后续判断的ctx、cancel
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// result、err 保存 Token 过期的单次调用结果和错误。
	result, err := client.FetchOrderDetail(ctx, consignCookies, "order-1")
	if err != nil || result == nil || result.Amount != "5.00" || !strings.Contains(result.UpdatedCookies, "_m_h5_tk=refreshed_7") {
		t.Fatalf("刷新 Token 后未恢复详情: err=%v", err)
	}
	if orderReqs.Load() != 2 || tokenReqs.Load() != 1 {
		t.Fatalf("orderReqs=%d tokenReqs=%d want 2/1", orderReqs.Load(), tokenReqs.Load())
	}
}

// TestFetchOrderDetailNoOrderInfoComponent: SUCCESS 但无 orderInfoVO component，
// 所有字段保持为空。
// TestFetchOrderDetailNoOrderInfoComponent 封装TestFetch订单DetailNo订单InfoComponent业务协调。
func TestFetchOrderDetailNoOrderInfoComponent(t *testing.T) {
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"components":[{"render":"otherVO","data":{}}]}}`)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// res、err 用于本次流程后续判断的res、err
	res, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if res.Quantity != "" || res.Amount != "" || res.OrderStatus != "" {
		t.Fatalf("res=%+v", res)
	}
}

// TestFetchOrderDetailTruncateInParseError: 解析失败时 body 截断 300 字符。
func TestFetchOrderDetailTruncateInParseError(t *testing.T) {
	// longBody 用于本次流程后续判断的long请求体
	longBody := strings.Repeat("a", 500)
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, longBody)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// err 用于本次流程后续判断的err
	_, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if err == nil {
		t.Fatalf("expected err")
	}
	// 截断后不应含完整 500 字符
	if len(err.Error()) > 600 && strings.Contains(err.Error(), strings.Repeat("a", 400)) {
		t.Fatalf("err 未截断: %d chars", len(err.Error()))
	}
	if !strings.Contains(err.Error(), "解析订单详情响应失败") {
		t.Fatalf("err=%v", err)
	}
}

// TestFetchOrderDetailTokenExpiredWithSetCookieStopsAfterRetry 使用 t 验证换签后仍过期只结束请求，不升级 Session 或无限重试。
func TestFetchOrderDetailTokenExpiredWithSetCookieStopsAfterRetry(t *testing.T) {
	// requests 用于本次流程后续判断的请求列表
	var requests atomic.Int32
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// n 用于本次流程后续判断的n
		n := requests.Add(1)
		http.SetCookie(w, &http.Cookie{Name: "_m_h5_tk", Value: fmt.Sprintf("tok_%d", n), Path: "/"})
		fmt.Fprint(w, `{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"]}`)
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), OrderDetailURL: server.URL + "/"}
	// result、err 保存首次 Token 过期请求的业务结果和错误。
	result, err := client.FetchOrderDetail(context.Background(), consignCookies, "order-1")
	if result != nil || err == nil || !IsMTopTokenExpiredErr(err) || IsSessionExpiredErr(err) {
		t.Fatalf("err=%v", err)
	}
	if requests.Load() != 2 {
		t.Fatalf("requests=%d want 2", requests.Load())
	}
}

// TestBuildOrderDetailQuery: 验证 query 拼接。
func TestBuildOrderDetailQuery(t *testing.T) {
	// q 用于本次流程后续判断的q
	q := buildOrderDetailQuery("T", "SIGN")
	if !strings.Contains(q, "t=T") || !strings.Contains(q, "sign=SIGN") ||
		!strings.Contains(q, "api=mtop.idle.web.trade.order.detail") ||
		!strings.Contains(q, "valueType=string") {
		t.Fatalf("query=%q 缺字段", q)
	}
}

// TestParseOrderDetailKeepsDecimalForNumericAmount 验证平台把成交金额作为 JSON 数字（而非字符串）返回时，小数不再被截断（#129 相关）。
func TestParseOrderDetailKeepsDecimalForNumericAmount(t *testing.T) {
	// data 是金额为 JSON 数字 92.5 的订单详情节点，以及整数金额 8 的对照。
	for payload, want := range map[string]string{
		`{"components":[{"render":"orderInfoVO","data":{"priceInfo":{"amount":{"value":92.5}}}}]}`: "92.5",
		`{"components":[{"render":"orderInfoVO","data":{"priceInfo":{"amount":{"value":8}}}}]}`:    "8",
		`{"components":[{"render":"orderInfoVO","data":{"priceInfo":{"amount":{"value":0.1}}}}]}`:  "0.1",
	} {
		// data 是解码后的详情节点。
		var data map[string]any
		// err 是测试载荷的 JSON 解码错误。
		if err := json.Unmarshal([]byte(payload), &data); err != nil {
			t.Fatal(err)
		}
		// got 是解析得到的成交金额文本。
		if got := parseOrderDetailData(data).Amount; got != want {
			t.Fatalf("金额 %s 解析为 %q，期望 %q", payload, got, want)
		}
	}
}
