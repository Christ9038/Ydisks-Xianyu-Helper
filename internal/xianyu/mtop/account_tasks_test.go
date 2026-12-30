package mtop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestAccountTaskEndpointsAndParsing 封装Test账号任务EndpointsAndParsing业务协调。
func TestAccountTaskEndpointsAndParsing(t *testing.T) {
	// received 用于本次流程后续判断的received
	var received map[string]any
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if // err 用于本次流程后续判断的err
		err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if // err 用于本次流程后续判断的err
		err := json.Unmarshal([]byte(r.Form.Get("data")), &received); err != nil {
			t.Fatalf("decode data: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("api") {
		case "mtop.taobao.idle.merchant.rate.list":
			_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"module":{"items":[{"tradeInfo":{"tradeId":"order-1"},"item":{"itemId":"item-1"}},{"orderNo":"order-2","itemId":"item-2"}]}}}`))
		case "mtop.taobao.idle.rate.create":
			_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{}}`))
		case "mtop.taobao.idle.item.polish":
			_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{}}`))
		default:
			t.Fatalf("unexpected api: %s", r.URL.Query().Get("api"))
		}
	}))
	defer server.Close()

	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), RateListURL: server.URL, RateCreateURL: server.URL, PolishItemURL: server.URL}
	// cookies 用于本次流程后续判断的cookies
	cookies := "unb=123; _m_h5_tk=token_1"
	// pending、err 用于本次流程后续判断的pending、err
	pending, err := client.FetchPendingRateOrders(context.Background(), cookies, 1, 50)
	if err != nil || len(pending.Orders) != 2 || pending.Orders[0].TradeID != "order-1" || pending.Orders[0].ItemID != "item-1" {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	// rate、err 用于本次流程后续判断的rate、err
	rate, err := client.RateBuyer(context.Background(), cookies, "order-1", "交易愉快")
	if err != nil || !rate.Success || received["tradeId"] != "order-1" || received["feedback"] != "交易愉快" {
		t.Fatalf("rate=%+v received=%+v err=%v", rate, received, err)
	}
	// polish、err 用于本次流程后续判断的polish、err
	polish, err := client.PolishAccount(context.Background(), cookies, true)
	if err != nil || !polish.Success || received["doTask"] != true || received["itemId"] != nil {
		t.Fatalf("polish=%+v received=%+v err=%v", polish, received, err)
	}
}

// TestIsRateOrderExpiredErrRecognizesPermanentPlatformFailure 验证超过评价期限的结构化及包装错误会被识别为永久失败，其他业务错误不会误判。
func TestIsRateOrderExpiredErrRecognizesPermanentPlatformFailure(t *testing.T) {
	// expiredErr 保存平台明确拒绝超期订单的 MTOP 错误。
	expiredErr := &MTopResponseError{API: "mtop.taobao.idle.rate.create", Kind: MTopErrorBusiness, Ret: []string{"FAIL_BIZ_BAD_REQUEST::超出30天的订单不允许评价||rate failed"}}
	// wrappedErr 保存经过上层包装的同一平台错误，验证 errors.As 链路仍可识别。
	wrappedErr := fmt.Errorf("评价动作失败: %w", expiredErr)
	if !IsRateOrderExpiredErr(expiredErr) || !IsRateOrderExpiredErr(wrappedErr) {
		t.Fatalf("超期评价错误未识别: direct=%v wrapped=%v", IsRateOrderExpiredErr(expiredErr), IsRateOrderExpiredErr(wrappedErr))
	}
	// otherErr 保存错误码或原因缺失的普通业务失败，必须继续走普通失败重试语义。
	otherErr := &MTopResponseError{API: "mtop.taobao.idle.rate.create", Kind: MTopErrorBusiness, Ret: []string{"FAIL_BIZ_BAD_REQUEST::订单状态不允许评价"}}
	if IsRateOrderExpiredErr(otherErr) || IsRateOrderExpiredErr(fmt.Errorf("FAIL_BIZ_BAD_REQUEST::订单状态不允许评价")) {
		t.Fatal("普通评价业务错误不应被识别为超期永久失败")
	}
}

// TestRateBizRejectionClassifiers 验证已评价、不能评价、超期三类评价业务拒绝的识别：
// 结构化与包装错误命中，只有原因没有错误码或无关原因不命中，三类互不串扰。
func TestRateBizRejectionClassifiers(t *testing.T) {
	// newErr 构造携带单条 ret 的评价接口业务错误。
	newErr := func(ret string) error {
		return &MTopResponseError{API: "mtop.taobao.idle.rate.create", Kind: MTopErrorBusiness, Ret: []string{ret}}
	}
	// cases 保存各 ret 文案及三个分类函数的期望结果（已评价、不能评价、超期）。
	cases := []struct {
		name                               string
		err                                error
		alreadyRated, notRateable, expired bool
	}{
		{name: "already-rated", err: newErr("FAIL_BIZ_BAD_REQUEST::亲，您已经评价过了||rate failed"), alreadyRated: true},
		{name: "already-rated-wrapped", err: fmt.Errorf("评价动作失败: %w", newErr("FAIL_BIZ_BAD_REQUEST::亲，您已经评价过了")), alreadyRated: true},
		{name: "not-rateable", err: newErr("FAIL_BIZ_BAD_REQUEST::当前订单不能评价||rate failed"), notRateable: true},
		{name: "expired", err: newErr("FAIL_BIZ_BAD_REQUEST::超出30天的订单不允许评价||rate failed"), expired: true},
		{name: "plain-text-already-rated", err: errors.New("ret=FAIL_BIZ_BAD_REQUEST::您已经评价过了"), alreadyRated: true},
		{name: "reason-without-code", err: newErr("SYSTEM_ERROR::您已经评价过了")},
		{name: "plain-text-reason-without-code", err: errors.New("您已经评价过了")},
		{name: "unrelated", err: newErr("FAIL_BIZ_BAD_REQUEST::订单状态不允许评价")},
		{name: "nil", err: nil},
	}
	// testCase 是当前子测试使用的错误样本及期望分类。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是已评价分类函数对当前样本的判定结果。
			if got := IsRateAlreadyRatedErr(testCase.err); got != testCase.alreadyRated {
				t.Fatalf("IsRateAlreadyRatedErr=%v，期望 %v", got, testCase.alreadyRated)
			}
			// got 是不能评价分类函数对当前样本的判定结果。
			if got := IsRateOrderNotRateableErr(testCase.err); got != testCase.notRateable {
				t.Fatalf("IsRateOrderNotRateableErr=%v，期望 %v", got, testCase.notRateable)
			}
			// got 是超期分类函数对当前样本的判定结果。
			if got := IsRateOrderExpiredErr(testCase.err); got != testCase.expired {
				t.Fatalf("IsRateOrderExpiredErr=%v，期望 %v", got, testCase.expired)
			}
		})
	}
}

// TestAccountTaskRequestUsesSignedForm 封装Test账号任务请求UsesSigned表单业务协调。
func TestAccountTaskRequestUsesSignedForm(t *testing.T) {
	// server 用于本次流程后续判断的server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Cookie") == "" || r.URL.Query().Get("sign") == "" {
			t.Fatalf("request method=%s cookie=%q query=%v", r.Method, r.Header.Get("Cookie"), r.URL.Query())
		}
		// body 用于本次流程后续判断的请求体
		body, _ := url.ParseQuery(func() string { _ = r.ParseForm(); return r.Form.Encode() }())
		if body.Get("data") == "" {
			t.Fatal("missing data form")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ret":["FAIL_BIZ_IDLEITEM_POLISH_AGAIN::宝贝已经擦亮过了"],"data":{}}`))
	}))
	defer server.Close()
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: server.Client(), PolishItemURL: server.URL}
	// result、err 用于本次流程后续判断的result、err
	result, err := client.PolishAccount(context.Background(), "unb=123; _m_h5_tk=token_1", true)
	if err != nil || !result.Success || !result.AlreadyDone {
		t.Fatalf("duplicate polish should be success: result=%+v err=%v", result, err)
	}
}

// TestAccountTaskRequestRefreshesWhenOnlyUnrelatedCookieChanges 验证令牌过期响应仅变化普通 Cookie 时仍主动刷新签名令牌。
func TestAccountTaskRequestRefreshesWhenOnlyUnrelatedCookieChanges(t *testing.T) {
	// rateCalls、tokenCalls 记录业务接口和官方 Token 接口的请求次数。
	rateCalls, tokenCalls := 0, 0
	// server 模拟先返回令牌过期并变化普通 Cookie，再通过刷新后的令牌返回成功。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("api") == "mtop.taobao.idlemessage.pc.login.token" {
			tokenCalls++
			w.Header().Set("Set-Cookie", "_m_h5_tk=fresh_token_2; Path=/")
			_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"accessToken":"access-1"}}`))
			return
		}
		rateCalls++
		if rateCalls == 1 {
			w.Header().Set("Set-Cookie", "unrelated=rotated; Path=/")
			_, _ = w.Write([]byte(`{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"],"data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"module":{"items":[]}}}`))
	}))
	defer server.Close()
	// logs 捕获脱敏的续期诊断，验证实际轮换和后续重试都可被观察。
	var logs bytes.Buffer
	// client 使用本地 HTTP 服务替代业务接口和官方 Token 接口，并接入测试日志器。
	client := &ClientImpl{
		HTTPClient:  server.Client(),
		Logger:      slog.New(slog.NewTextHandler(&logs, nil)),
		RateListURL: server.URL + "/rate",
		TokenURL:    server.URL + "/token",
	}
	// result、err 保存令牌刷新后业务请求的结果和错误。
	result, err := client.FetchPendingRateOrders(context.Background(), "unb=123; _m_h5_tk=old_token_1", 1, 50)
	if err != nil || result == nil || rateCalls != 2 || tokenCalls != 1 {
		t.Fatalf("令牌过期未按要求刷新并重试: result=%+v rate_calls=%d token_calls=%d err=%v", result, rateCalls, tokenCalls, err)
	}
	if !strings.Contains(logs.String(), "MTOP Token 刷新成功") || !strings.Contains(logs.String(), "MTOP Token 刷新后业务接口重试成功") {
		t.Fatalf("缺少 Token 刷新成功或重试成功日志: %s", logs.String())
	}
}

// TestAccountTaskRequestRejectsTokenSuccessWithoutSigningCookieRotation 验证 Token 接口虽返回 accessToken 但未轮换签名 Cookie 时不会重复发送旧签名。
func TestAccountTaskRequestRejectsTokenSuccessWithoutSigningCookieRotation(t *testing.T) {
	// rateCalls、tokenCalls 记录业务接口和 Token 接口调用次数，确认无效刷新只触发一次各自请求。
	rateCalls, tokenCalls := 0, 0
	// server 模拟平台返回 Token 接口成功但没有新的 _m_h5_tk，业务接口始终拒绝旧签名。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("api") == "mtop.taobao.idlemessage.pc.login.token" {
			tokenCalls++
			_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{"accessToken":"access-1"}}`))
			return
		}
		rateCalls++
		_, _ = w.Write([]byte(`{"ret":["FAIL_SYS_TOKEN_EXOIRED::令牌过期"],"data":{}}`))
	}))
	defer server.Close()
	// client 使用本地服务替代业务接口和官方 Token 接口。
	client := &ClientImpl{HTTPClient: server.Client(), RateListURL: server.URL + "/rate", TokenURL: server.URL + "/token"}
	// result、err 保存刷新未轮换签名 Cookie 时的结果和错误。
	result, err := client.FetchPendingRateOrders(context.Background(), "unb=123; _m_h5_tk=old_token_1", 1, 50)
	if result != nil || err == nil || !IsMTopTokenExpiredErr(err) {
		t.Fatalf("未轮换签名 Cookie 应保留 Token 过期分类: result=%+v err=%v", result, err)
	}
	if rateCalls != 1 || tokenCalls != 1 {
		t.Fatalf("旧签名不应重复发送: rate_calls=%d token_calls=%d", rateCalls, tokenCalls)
	}
}

// TestPolishItemSendsItemPageSpmContext 验证擦亮请求携带商品页上下文，满足闲鱼当前接口对来源参数的校验。
func TestPolishItemSendsItemPageSpmContext(t *testing.T) {
	// server 校验擦亮主接口的版本、来源上下文和业务返回。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api") != "mtop.taobao.idle.item.polish" || r.URL.Query().Get("v") != "2.0" {
			t.Fatalf("api=%q version=%q", r.URL.Query().Get("api"), r.URL.Query().Get("v"))
		}
		if r.URL.Query().Get("spm_cnt") != "a21ybx.item.0.0" || r.URL.Query().Get("spm_pre") != "a21ybx.personal.feeds.1.42f86ac21eZ9zd" || r.URL.Query().Get("log_id") != "42f86ac21eZ9zd" {
			t.Fatalf("擦亮来源上下文错误: %v", r.URL.Query())
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ret":["SUCCESS::调用成功"],"data":{}}`))
	}))
	defer server.Close()
	// client 使用本地服务替代平台端点，以便断言原始查询参数。
	client := &ClientImpl{HTTPClient: server.Client(), PolishItemURL: server.URL}
	// result、err 分别是擦亮结果和不应出现的请求错误。
	result, err := client.PolishAccount(context.Background(), "unb=123; _m_h5_tk=token_1", false)
	if err != nil || result == nil || !result.Success {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

// TestPolishItemDefaultEndpointUsesVersionTwoPath 验证未覆盖端点时主擦亮接口路径与协议版本均为 2.0。
func TestPolishItemDefaultEndpointUsesVersionTwoPath(t *testing.T) {
	// endpoint 是默认擦亮端点，必须避免路径 1.0 与查询版本 2.0 的不一致请求。
	endpoint := PolishAccountAPI
	if !strings.HasSuffix(endpoint, "/mtop.taobao.idle.item.polish/2.0/") {
		t.Fatalf("默认擦亮端点错误: %q", endpoint)
	}
}

// TestPolishAccountFailureHasNoFallback 验证擦亮失败时只请求一次，不再改调其他接口。
func TestPolishAccountFailureHasNoFallback(t *testing.T) {
	// calls 统计平台请求数。
	calls := 0
	// server 固定返回业务失败。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"ret":["FAIL_BIZ_FORBIDDEN::暂不可用"],"data":{}}`))
	}))
	defer server.Close()
	// client 指向本地替身。
	client := &ClientImpl{HTTPClient: server.Client(), PolishItemURL: server.URL}
	// err 是业务失败。
	if _, err := client.PolishAccount(context.Background(), "unb=1; _m_h5_tk=token_1", true); err == nil || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

// TestFetchPolishState 验证按账号类型读取擦亮状态：普通账号只请求一次，无法识别时再查鱼小铺接口，风控与会话失效立即停止。
func TestFetchPolishState(t *testing.T) {
	// risk、expired、business 是三类失败响应。
	const risk, expired, business = `{"ret":["FAIL_SYS_USER_VALIDATE::RGV587_ERROR"],"data":{}}`,
		`{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"],"data":{}}`, `{"ret":["FAIL_BIZ_NO::不支持"],"data":{}}`
	// ok 把 data 包装为成功响应。
	ok := func(data string) string { return `{"ret":["SUCCESS::调用成功"],"data":` + data + `}` }
	// scenario 是两个接口的一种响应组合。
	for _, scenario := range []struct {
		// name 是场景；super、shop 是两个接口的响应体。
		name, super, shop string
		// accountType、polished 是期望状态；calls 是期望请求数。
		accountType int
		polished    bool
		calls       int
		// wantErr 表示期望失败，unsupported 表示期望账号类型无法识别。
		wantErr, unsupported bool
	}{
		{name: "普通账号已擦亮", super: ok(`{"headerType":2,"exposureCoin":{"hasPolish":true}}`), accountType: 2, polished: true, calls: 1},
		{name: "普通账号未擦亮", super: ok(`{"headerType":2,"exposureCoin":{}}`), accountType: 2, calls: 1},
		{name: "鱼小铺", super: ok(`{"headerType":3}`), shop: ok(`{"headerType":3,"exposureShop":{"hasPolish":true}}`), accountType: 3, polished: true, calls: 2},
		{name: "首个接口直接给出鱼小铺状态", super: ok(`{"headerType":3,"exposureShop":{"hasPolish":false}}`), accountType: 3, calls: 1},
		{name: "首个接口业务失败", super: business, shop: ok(`{"headerType":3,"exposureShop":{}}`), accountType: 3, calls: 2},
		{name: "没有擦亮入口", super: ok(`{"headerType":0}`), shop: ok(`{"headerType":0}`), calls: 2, wantErr: true, unsupported: true},
		{name: "两个接口都失败", super: business, shop: business, calls: 2, wantErr: true},
		{name: "首个失败且另一个不识别", super: business, shop: ok(`{}`), calls: 2, wantErr: true},
		{name: "风控立即停止", super: risk, calls: 1, wantErr: true},
		{name: "类型已知但缺少状态", super: `{"ret":["SUCCESS::调用成功"],"data":{"headerType":2}}`, calls: 1, wantErr: true},
		{name: "非业务错误立即停止", super: "<html>502</html>", calls: 1, wantErr: true},
		{name: "会话失效立即停止", super: expired, calls: 1, wantErr: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			// calls 统计请求数。
			calls := 0
			// server 按接口名返回场景响应。
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				// body 是当前接口的响应体。
				body := scenario.super
				if r.URL.Query().Get("api") == "mtop.taobao.idle.shop.exposure" {
					body = scenario.shop
				}
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			// client 的两个状态端点都指向本地替身。
			client := &ClientImpl{HTTPClient: server.Client(), SuperExposureURL: server.URL, ShopExposureURL: server.URL, TokenURL: server.URL}
			// state、err 是查询结果。
			state, err := client.FetchPolishState(context.Background(), "unb=1; _m_h5_tk=token_1")
			if (err != nil) != scenario.wantErr || errors.Is(err, ErrPolishUnsupported) != scenario.unsupported || calls != scenario.calls {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
			if err == nil && (state.AccountType != scenario.accountType || state.Polished != scenario.polished) {
				t.Fatalf("state=%+v", state)
			}
		})
	}
}

// TestPolishAccountSessionExpiredDoesNotCallTokenAPI 验证会话失效时只请求一次，不尝试刷新令牌。
func TestPolishAccountSessionExpiredDoesNotCallTokenAPI(t *testing.T) {
	// calls 统计平台请求数。
	calls := 0
	// server 固定返回会话失效。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"],"data":{}}`))
	}))
	defer server.Close()
	// client 的擦亮与令牌端点都指向本地替身。
	client := &ClientImpl{HTTPClient: server.Client(), PolishItemURL: server.URL, TokenURL: server.URL}
	// err 是会话失效错误。
	_, err := client.PolishAccount(context.Background(), "unb=123; _m_h5_tk=token_1", true)
	if !IsSessionExpiredErr(err) || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

// TestIsRequireFlowerRejectedErrOnlyMatchesBusinessErrors 验证求花永久失败判断只接受平台普通业务错误；
// 会话失效、风控验证、Token 过期、系统错误和普通本地错误都必须保留重试或中止批次的语义。
func TestIsRequireFlowerRejectedErrOnlyMatchesBusinessErrors(t *testing.T) {
	// cases 是错误分类到期望判断结果的表。
	cases := []struct {
		// name 是用例名称。
		name string
		// err 是待判断的求花错误。
		err error
		// want 表示是否应按永久业务拒绝收口。
		want bool
	}{
		{name: "空错误", err: nil, want: false},
		{name: "业务拒绝", err: &MTopResponseError{API: "mtop.taobao.idlemessage.red.flower", Kind: MTopErrorBusiness, Ret: []string{"FAIL_BIZ_BAD_REQUEST::当前订单不能求小红花"}}, want: true},
		{name: "风控验证", err: &MTopResponseError{Kind: MTopErrorRiskVerification, Ret: []string{"RGV587_ERROR::SM"}}, want: false},
		{name: "会话失效", err: &MTopResponseError{Kind: MTopErrorSessionExpired, Ret: []string{"FAIL_SYS_SESSION_EXPIRED::Session过期"}}, want: false},
		{name: "Token 过期", err: &MTopResponseError{Kind: MTopErrorTokenExpired, Ret: []string{"FAIL_SYS_TOKEN_EXOIRED::令牌过期"}}, want: false},
		{name: "系统错误", err: &MTopResponseError{Kind: MTopErrorSystem, Ret: []string{"FAIL_SYS_SERVICE_TIMEOUT::超时"}}, want: false},
		{name: "本地错误", err: errors.New("网络中断"), want: false},
	}
	// tc 是当前执行的错误分类用例。
	for _, tc := range cases {
		if got := IsRequireFlowerRejectedErr(tc.err); got != tc.want { // got 是实际判断结果。
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

// TestPolishCanceled 验证调用方取消后擦亮与状态查询都返回可识别的取消错误，状态查询不再请求第二个接口。
func TestPolishCanceled(t *testing.T) {
	// call 是被测调用。
	for name, call := range map[string]func(context.Context, *ClientImpl) error{
		"擦亮": func(ctx context.Context, c *ClientImpl) error {
			// err 是调用错误。
			_, err := c.PolishAccount(ctx, "_m_h5_tk=token_1; unb=1", true)
			return err
		},
		"状态": func(ctx context.Context, c *ClientImpl) error {
			// err 是调用错误。
			_, err := c.FetchPolishState(ctx, "_m_h5_tk=token_1; unb=1")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			// ctx、cancel 在服务端收到请求后取消。
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// calls 统计请求数。
			calls := 0
			// server 取消调用方后保持请求直到断开。
			server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				calls++
				// 读完请求体后服务端才能感知客户端断开。
				_, _ = io.Copy(io.Discard, r.Body)
				cancel()
				<-r.Context().Done()
			}))
			defer server.Close()
			// client 的端点都指向本地替身。
			client := &ClientImpl{HTTPClient: server.Client(), PolishItemURL: server.URL, SuperExposureURL: server.URL, ShopExposureURL: server.URL}
			// err 是取消后的返回错误。
			if err := call(ctx, client); !errors.Is(err, context.Canceled) || calls != 1 {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
		})
	}
}
