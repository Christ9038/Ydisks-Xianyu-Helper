package mtop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// publish.go 用常量 URL（UploadMediaAPI / RecommendItemAPI / PublishItemAPI），
// 通过 dispatchTransport 按 api query 参数分发到不同本地 handler，覆盖各 mtop 调用路径。

// dispatchTransport 用于本次流程后续判断的dispatchTransport
type dispatchTransport struct {
	handlers map[string]http.HandlerFunc
}

// RoundTrip 封装RoundTrip业务协调。
func (d *dispatchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	// 选 handler：upload 走 stream-upload 域名（无 api query），其它用 api query 区分
	api := req.URL.Query().Get("api")
	// h、ok 用于本次流程后续判断的h、ok
	h, ok := d.handlers[api]
	if !ok {
		// upload 的请求路径不含 api=mtop.* ；用 "_upload" key
		if strings.Contains(req.URL.Host, "stream-upload") {
			h, ok = d.handlers["_upload"]
		}
	}
	if !ok {
		h = func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "no handler for api="+api, http.StatusNotFound)
		}
	}
	h(rec, req)
	// resp 用于本次流程后续判断的resp
	resp := &http.Response{
		StatusCode: rec.Code,
		Header:     rec.Header().Clone(),
		Body:       rec.Result().Body,
		Request:    req,
	}
	return resp, nil
}

// TestPublishItemValidationFailures: 各参数校验分支。
func TestPublishItemValidationFailures(t *testing.T) {
	// cases 用于本次流程后续判断的cases
	cases := []struct {
		name string
		req  PublishItemRequest
		want string
	}{
		{"empty title", PublishItemRequest{Title: "  ", PriceCents: 100, Quantity: 1, Images: []PublishImage{{}}}, "商品标题不能为空"},
		{"zero price", PublishItemRequest{Title: "T", PriceCents: 0, Quantity: 1, Images: []PublishImage{{}}}, "商品价格必须大于 0"},
		{"zero quantity", PublishItemRequest{Title: "T", PriceCents: 100, Quantity: 0, Images: []PublishImage{{}}}, "库存数量必须大于 0"},
		{"no images", PublishItemRequest{Title: "T", PriceCents: 100, Quantity: 1}, "至少上传 1 张商品图片"},
		{"too many images", PublishItemRequest{Title: "T", PriceCents: 100, Quantity: 1, Images: make([]PublishImage, 10)}, "商品图片最多 9 张"},
		{"incomplete preferred category", PublishItemRequest{Title: "T", PriceCents: 100, Quantity: 1, PreferredCategory: &PublishCategory{CatID: "5001"}, Images: []PublishImage{{}}}, "默认类目必须同时包含"},
	}
	// c 表示当前遍历过程中的c
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// client 用于本次流程后续判断的client
			client := &ClientImpl{}
			// err 用于本次流程后续判断的err
			_, err := client.PublishItem(context.Background(), consignCookies, c.req)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err=%v want %q", err, c.want)
			}
		})
	}
}

// TestPublishItemBuildsOfficialMultiSKUPayload 验证多规格发布生成闲鱼官方组合字段。
func TestPublishItemBuildsOfficialMultiSKUPayload(t *testing.T) {
	// png1 保存普通主图和规格图片使用的确定性图片数据。
	png1 := tinyPNG(t)
	// publishedData 保存最终发布请求的脱敏业务载荷。
	var publishedData map[string]any
	// transport 保存图片上传和最终发布接口的本地响应。
	transport := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/spec.jpg","pix":"800x600"}}`)
		},
		"mtop.idle.pc.idleitem.publish": func(w http.ResponseWriter, r *http.Request) {
			// _, hasDeadline 验证最终发布请求拥有独立的网络超时预算。
			if _, hasDeadline := r.Context().Deadline(); !hasDeadline {
				t.Error("最终发布 HTTP 请求缺少独立截止时间")
			}
			publishedData, _ = parseDataURL(readBody(r))
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"itemId":"multi-item"}}`)
		},
	}}
	// client 保存使用本地传输替身的商品发布客户端。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: transport}}
	// request 保存颜色、尺码及四个 SKU 组合。
	request := PublishItemRequest{
		Title: "多规格商品", PriceCents: 0, OriginalPriceCents: 3990, Quantity: 10, Virtual: true,
		PreferredCategory: &PublishCategory{CatID: "5001", CatName: "虚拟服务", ChannelCatID: "6001"},
		Images:            []PublishImage{{Filename: "main.png", ContentType: "image/png", Data: png1}},
		SpecImages:        []PublishImage{{Filename: "red.png", ContentType: "image/png", Data: png1}},
		Specs: []PublishSpec{
			{PropertyName: "颜色", SupportImage: true, Values: []PublishSpecValue{{Value: "红色", ImageIndex: 0}, {Value: "蓝色", ImageIndex: -1}}},
			{PropertyName: "尺码", Values: []PublishSpecValue{{Value: "S", ImageIndex: -1}, {Value: "M", ImageIndex: -1}}},
		},
		SKUs: []PublishSKU{
			{PriceCents: 990, Quantity: 2, PropertyList: []PublishSKUProperty{{PropertyText: "颜色", ValueText: "红色"}, {PropertyText: "尺码", ValueText: "S"}}},
			{PriceCents: 1090, Quantity: 3, PropertyList: []PublishSKUProperty{{PropertyText: "颜色", ValueText: "红色"}, {PropertyText: "尺码", ValueText: "M"}}},
			{PriceCents: 1190, Quantity: 4, PropertyList: []PublishSKUProperty{{PropertyText: "颜色", ValueText: "蓝色"}, {PropertyText: "尺码", ValueText: "S"}}},
			{PriceCents: 1290, Quantity: 1, PropertyList: []PublishSKUProperty{{PropertyText: "颜色", ValueText: "蓝色"}, {PropertyText: "尺码", ValueText: "M"}}},
		},
	}
	// result、err 保存本地传输执行后的发布结果。
	result, err := client.PublishItem(context.Background(), consignCookies, request)
	if err != nil || result == nil || result.ItemID != "multi-item" || result.PriceText != "9.90" {
		t.Fatalf("多规格发布失败 result=%+v err=%v", result, err)
	}
	// properties、ok 保存官方 itemProperties 结构。
	properties, ok := publishedData["itemProperties"].([]any)
	if !ok || len(properties) != 2 {
		t.Fatalf("itemProperties=%+v", publishedData["itemProperties"])
	}
	// skuList、ok 保存官方 itemSkuList 结构。
	skuList, ok := publishedData["itemSkuList"].([]any)
	if !ok || len(skuList) != 4 {
		t.Fatalf("itemSkuList=%+v", publishedData["itemSkuList"])
	}
	// firstSKU、ok 保存首个 SKU，用于核对价格、库存和规格对。
	firstSKU, ok := skuList[0].(map[string]any)
	if !ok || firstSKU["priceInCent"] != "990" || firstSKU["quantity"] != float64(2) {
		t.Fatalf("first SKU=%+v", skuList[0])
	}
	// propertyImages、ok 保存规格值图片列表。
	propertyImages, ok := publishedData["propertyImageList"].([]any)
	if !ok || len(propertyImages) != 1 {
		t.Fatalf("propertyImageList=%+v", publishedData["propertyImageList"])
	}
	// priceDTO、ok 保存顶层价格结构，多规格时不应再发送单一成交价。
	priceDTO, ok := publishedData["itemPriceDTO"].(map[string]any)
	if !ok || priceDTO["priceInCent"] != nil || priceDTO["origPriceInCent"] != "3990" {
		t.Fatalf("itemPriceDTO=%+v", publishedData["itemPriceDTO"])
	}
}

// TestPublishItemDescriptionDefaultsToTitle: description 为空时回退为 title。
func TestPublishItemDescriptionDefaultsToTitle(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// gotDesc 用于本次流程后续判断的gotDesc
	var gotDesc string
	// uploadFinished 记录图片上传是否已经完成，确保发布前闸门不会提前执行。
	uploadFinished := false
	// beforePublishCalled 记录最终发布前回调是否被调用。
	beforePublishCalled := false
	// publishedData 用于本次流程后续判断的published数据
	var publishedData map[string]any
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			uploadFinished = true
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			// body 用于本次流程后续判断的请求体
			body := readBody(r)
			// decoded 用于本次流程后续判断的decoded
			var decoded struct {
				Data struct {
					Desc string `json:"description"`
				} `json:"data"`
			}
			_ = json.Unmarshal([]byte("{"+body+"}"), &decoded) // data= 已 url-encoded
			// 直接解析 url-encoded data
			if v, ok := parseDataURL(body); ok {
				gotDesc = v["description"].(string)
			}
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"c1","catName":"类目"}}}`)
		},
		"mtop.idle.pc.idleitem.publish": func(w http.ResponseWriter, r *http.Request) {
			publishedData, _ = parseDataURL(readBody(r))
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"itemId":"new-item-1"}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// req 用于本次流程后续判断的req
	req := PublishItemRequest{
		Title:        "测试商品",
		PriceCents:   1000,
		Quantity:     1,
		PostageMode:  "fixed",
		PostageCents: 500,
		Location:     &PublishLocation{Area: "X", City: "Y", DivisionID: "1", Longitude: 118.7, Latitude: 31.9, POIID: "p1", POIName: "P", Province: "Z"},
		Images:       []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
		BeforePublish: func(waitCtx context.Context) error {
			// _, hasDeadline 验证节流等待没有继承最终发布网络请求的截止时间。
			if _, hasDeadline := waitCtx.Deadline(); hasDeadline {
				t.Error("节流等待错误继承最终发布网络截止时间")
			}
			if !uploadFinished {
				t.Fatal("最终发布前图片尚未上传完成")
			}
			beforePublishCalled = true
			return nil
		},
	}
	// res、err 用于本次流程后续判断的res、err
	res, err := client.PublishItem(context.Background(), consignCookies, req)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if res.ItemID != "new-item-1" {
		t.Fatalf("ItemID=%q", res.ItemID)
	}
	if res.ItemURL != "https://www.goofish.com/item?id=new-item-1" {
		t.Fatalf("ItemURL=%q", res.ItemURL)
	}
	if gotDesc != "测试商品" {
		t.Fatalf("desc=%q want 测试商品 (title 回退)", gotDesc)
	}
	if res.ImageURL != "https://cdn/a.jpg" {
		t.Fatalf("ImageURL=%q", res.ImageURL)
	}
	if !beforePublishCalled {
		t.Fatal("最终发布前闸门未执行")
	}
	// addr、ok 用于本次流程后续判断的addr、ok
	addr, ok := publishedData["itemAddrDTO"].(map[string]any)
	if !ok || addr["gps"] != "31.9,118.7" {
		t.Fatalf("itemAddrDTO=%+v, gps should be latitude,longitude", publishedData["itemAddrDTO"])
	}
	// text、textOK 是发布载荷中的标题描述节点；标题必须声明为独立于描述（issue #143）。
	text, textOK := publishedData["itemTextDTO"].(map[string]any)
	if !textOK || text["title"] != "测试商品" || text["titleDescSeparate"] != true {
		t.Fatalf("itemTextDTO=%+v", publishedData["itemTextDTO"])
	}
}

// TestPublishItemUploadImageFailure: 图片上传失败导致 PublishItem 失败。
func TestPublishItemUploadImageFailure(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{}}`) // 缺 url
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// req 用于本次流程后续判断的req
	req := PublishItemRequest{
		Title:      "T",
		PriceCents: 1000,
		Quantity:   1,
		Images:     []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	}
	// err 用于本次流程后续判断的err
	_, err := client.PublishItem(context.Background(), consignCookies, req)
	if err == nil || !strings.Contains(err.Error(), "图片上传响应缺少 url") {
		t.Fatalf("err=%v", err)
	}
}

// TestPublishItemRecommendCategoryRefreshFailureRemainsTyped: 类目推荐 Token 刷新阶段的 HTTP 失败不应伪装成认证过期。
func TestPublishItemRecommendCategoryFailure(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"]}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// req 用于本次流程后续判断的req
	req := PublishItemRequest{
		Title:      "T",
		PriceCents: 1000,
		Quantity:   1,
		Images:     []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	}
	// err 用于本次流程后续判断的err
	_, err := client.PublishItem(context.Background(), consignCookies, req)
	if err == nil {
		t.Fatalf("expected err")
	}
	// pe 用于本次流程后续判断的pe
	var pe *PublishError
	if errors.As(err, &pe) || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("err=%v want underlying HTTP refresh failure", err)
	}
}

// TestPublishItemRecommendCategoryMissingData: ret 成功但 data 缺 categoryPredictResult。
func TestPublishItemRecommendCategoryMissingDataUsesElectronicMaterials(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{}}`)
		},
		"mtop.idle.pc.idleitem.publish": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"itemId":"fallback-item"}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// req 用于本次流程后续判断的req
	req := PublishItemRequest{
		Title:      "T",
		PriceCents: 1000,
		Quantity:   1,
		Virtual:    true,
		Images:     []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	}
	// result、err 用于本次流程后续判断的result、err
	result, err := client.PublishItem(context.Background(), consignCookies, req)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if result.CategoryID != "50023914" || result.CategoryName != "电子资料" {
		t.Fatalf("result=%+v", result)
	}
}

// TestPublishItemLocationFailure: 实物发布没有选择发货地。
func TestPublishItemLocationFailure(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"c1","catName":"类目"}}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// req 用于本次流程后续判断的req
	req := PublishItemRequest{
		Title:      "T",
		PriceCents: 1000,
		Quantity:   1,
		Images:     []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	}
	// err 用于本次流程后续判断的err
	_, err := client.PublishItem(context.Background(), consignCookies, req)
	if err == nil || !strings.Contains(err.Error(), "必须选择发货地") {
		t.Fatalf("err=%v", err)
	}
}

// TestPublishVirtualItemSkipsLocation 虚拟商品不查询默认地址，也不发送实物地址字段。
func TestPublishVirtualItemSkipsLocation(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// publishedData 用于本次流程后续判断的published数据
	var publishedData map[string]any
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"c1","catName":"类目"}}}`)
		},
		"mtop.idle.pc.idleitem.publish": func(w http.ResponseWriter, r *http.Request) {
			publishedData, _ = parseDataURL(readBody(r))
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"itemId":"virtual-item-1"}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// res、err 用于本次流程后续判断的res、err
	res, err := client.PublishItem(context.Background(), consignCookies, PublishItemRequest{
		Title:      "虚拟商品",
		PriceCents: 1000,
		Quantity:   1,
		Virtual:    true,
		Images:     []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if res.ItemID != "virtual-item-1" {
		t.Fatalf("ItemID=%q", res.ItemID)
	}
	if publishedData == nil {
		t.Fatal("未解析到发布请求 data")
	}
	if // exists 用于本次流程后续判断的exists
	_, exists := publishedData["itemAddrDTO"]; exists {
		t.Fatalf("虚拟商品不应发送 itemAddrDTO: %+v", publishedData["itemAddrDTO"])
	}
}

// TestPublishVirtualItemUsesPreferredCategoryWithoutRecommendation 封装Test发布Virtual商品UsesPreferred分类WithoutRecommendation业务协调。
func TestPublishVirtualItemUsesPreferredCategoryWithoutRecommendation(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// publishedData 用于本次流程后续判断的published数据
	var publishedData map[string]any
	// recommendCalled 用于本次流程后续判断的recommendCalled
	recommendCalled := false
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			recommendCalled = true
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{}}`)
		},
		"mtop.idle.pc.idleitem.publish": func(w http.ResponseWriter, r *http.Request) {
			publishedData, _ = parseDataURL(readBody(r))
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"itemId":"fallback-item-1"}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// res、err 用于本次流程后续判断的res、err
	res, err := client.PublishItem(context.Background(), consignCookies, PublishItemRequest{
		Title:             "虚拟商品",
		PriceCents:        1000,
		Quantity:          1,
		Virtual:           true,
		PreferredCategory: &PublishCategory{CatID: "5001", CatName: "虚拟服务", ChannelCatID: "6001", TBCatID: "7001"},
		Images:            []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if recommendCalled {
		t.Fatal("配置默认类目后不应调用自动推荐接口")
	}
	if res.CategoryID != "5001" || res.CategoryName != "虚拟服务" {
		t.Fatalf("category result=%+v", res)
	}
	// category 用于本次流程后续判断的分类
	category, _ := publishedData["itemCatDTO"].(map[string]any)
	if category["catId"] != "5001" || category["catName"] != "虚拟服务" || category["channelCatId"] != "6001" || category["tbCatId"] != "7001" {
		t.Fatalf("published category=%+v", category)
	}
	if // exists 用于本次流程后续判断的exists
	_, exists := publishedData["itemAddrDTO"]; exists {
		t.Fatalf("虚拟商品不应发送 itemAddrDTO: %+v", publishedData["itemAddrDTO"])
	}
}

// TestPublishVirtualItemUsesElectronicMaterialsWhenRecommendationIsEmpty 封装Test发布Virtual商品UsesElectronicMaterialsWhenRecommendationIsEmpty业务协调。
func TestPublishVirtualItemUsesElectronicMaterialsWhenRecommendationIsEmpty(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// publishedData 用于本次流程后续判断的published数据
	var publishedData map[string]any
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{}}`)
		},
		"mtop.idle.pc.idleitem.publish": func(w http.ResponseWriter, r *http.Request) {
			publishedData, _ = parseDataURL(readBody(r))
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"itemId":"electronic-item-1"}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// res、err 用于本次流程后续判断的res、err
	res, err := client.PublishItem(context.Background(), consignCookies, PublishItemRequest{
		Title:      "无法识别的虚拟商品",
		PriceCents: 1000,
		Quantity:   1,
		Virtual:    true,
		Images:     []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if res.CategoryID != "50023914" || res.CategoryName != "电子资料" {
		t.Fatalf("category result=%+v", res)
	}
	// category 用于本次流程后续判断的分类
	category, _ := publishedData["itemCatDTO"].(map[string]any)
	if category["channelCatId"] != "202036301" {
		t.Fatalf("published category=%+v", category)
	}
}

// TestPublishItemFinalPublishRefreshFailureRemainsTyped: 最终发布 Token 刷新阶段的 HTTP 失败不应伪装成认证过期。
func TestPublishItemFinalPublishFailure(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"c1","catName":"类目"}}}`)
		},
		"mtop.idle.pc.idleitem.publish": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["FAIL_SYS_TOKEN_EXPIRED::令牌过期"]}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// req 用于本次流程后续判断的req
	req := PublishItemRequest{
		Title:        "T",
		PriceCents:   1000,
		Quantity:     1,
		PostageMode:  "fixed",
		PostageCents: 500,
		Location:     &PublishLocation{Area: "X", City: "Y", DivisionID: "1", Longitude: 118.7, Latitude: 31.9, POIID: "p1", POIName: "P", Province: "Z"},
		Images:       []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	}
	// err 用于本次流程后续判断的err
	_, err := client.PublishItem(context.Background(), consignCookies, req)
	if err == nil {
		t.Fatalf("expected err")
	}
	// pe 用于本次流程后续判断的pe
	var pe *PublishError
	if errors.As(err, &pe) || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("err=%v want underlying HTTP refresh failure", err)
	}
}

// TestPublishItemStockPermissionError: 库存权限错误分类。
func TestPublishItemStockPermissionError(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/a.jpg","pix":"800x600"}}`)
		},
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"c1","catName":"类目"}}}`)
		},
		"mtop.idle.pc.idleitem.publish": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["账号没有库存发布权限"]}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// req 用于本次流程后续判断的req
	req := PublishItemRequest{
		Title:      "T",
		PriceCents: 1000,
		Quantity:   1,
		Location:   &PublishLocation{Area: "X", City: "Y", DivisionID: "1", Longitude: 118.7, Latitude: 31.9, POIID: "p1", POIName: "P", Province: "Z"},
		Images:     []PublishImage{{Filename: "a.png", ContentType: "image/png", Data: png1}},
	}
	// err 用于本次流程后续判断的err
	_, err := client.PublishItem(context.Background(), consignCookies, req)
	if err == nil {
		t.Fatalf("expected err")
	}
	// pe 用于本次流程后续判断的pe
	var pe *PublishError
	if !errors.As(err, &pe) || pe.Code != PublishErrorStockPermissionMissing {
		t.Fatalf("err=%v want PublishErrorStockPermissionMissing", err)
	}
}

// ---- uploadPublishImage 直接测试 ----

// TestUploadPublishImageSuccess 封装TestUpload发布图片Success业务协调。
func TestUploadPublishImageSuccess(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			// 验证 multipart 包含文件
			ct := r.Header.Get("content-type")
			if !strings.HasPrefix(ct, "multipart/form-data") {
				t.Errorf("content-type=%q", ct)
			}
			fmt.Fprint(w, `{"object":{"url":"https://cdn/x.jpg","pix":"640x480"}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// img 用于本次流程后续判断的img
	img := PublishImage{Filename: "x.png", ContentType: "image/png", Data: png1}
	// res、updated、err 用于本次流程后续判断的res、updated、err
	res, updated, err := client.uploadPublishImage(context.Background(), consignCookies, img)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if res.URL != "https://cdn/x.jpg" || res.Width != 640 || res.Height != 480 {
		t.Fatalf("res=%+v", res)
	}
	if updated != consignCookies {
		t.Fatalf("updated=%q want orig", updated)
	}
}

// TestUploadPublishImageHTTPError 封装TestUpload发布图片HTTP错误业务协调。
func TestUploadPublishImageHTTPError(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// err 用于本次流程后续判断的err
	_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: png1})
	if err == nil || !strings.Contains(err.Error(), "上传商品图片失败: http=500") {
		t.Fatalf("err=%v", err)
	}
}

// TestUploadPublishImageParseFailure 封装TestUpload发布图片ParseFailure业务协调。
func TestUploadPublishImageParseFailure(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `not-json{`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// err 用于本次流程后续判断的err
	_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: png1})
	if err == nil || !strings.Contains(err.Error(), "解析图片上传响应失败") {
		t.Fatalf("err=%v", err)
	}
}

// TestPublishItemImagePageStopsBeforeSubmit 验证上传返回网页时不会发出商品发布请求，且日志只保留安全元数据。
func TestPublishItemImagePageStopsBeforeSubmit(t *testing.T) {
	// cases 覆盖通用网页、登录跳转和平台安全验证三个不同处理分支。
	cases := []struct {
		name   string
		target string
		reason string
		kind   MTopErrorKind
	}{
		{"普通 HTML", "", "unexpected_html", ""},
		{"登录跳转", "https://login.taobao.com/member/login.jhtml?api=upload-page&secret=sample-query", "login_required", MTopErrorSessionExpired},
		{"安全验证", "https://acs.goofish.com/captcha?api=upload-page&secret=sample-query", "verification_required", MTopErrorRiskVerification},
		{"通行证登录页", "https://passport.goofish.com/mini_login.htm?api=upload-page&secret=sample-query", "login_required", MTopErrorSessionExpired},
		{"通行证安全验证", "https://passport.goofish.com/punish?api=upload-page&secret=sample-query", "verification_required", MTopErrorRiskVerification},
		{"通行证身份验证", "https://passport.goofish.com/iv/mini/normal_validate.htm?api=upload-page&secret=sample-query", "verification_required", MTopErrorRiskVerification},
		{"通行证验证等待页", "https://passport.goofish.com/mini_login_check.htm?api=upload-page&secret=sample-query", "verification_required", MTopErrorRiskVerification},
		{"登录域名验证码文件", "https://login.taobao.com/member/login_captcha.htm?api=upload-page&secret=sample-query", "verification_required", MTopErrorRiskVerification},
		{"登录域名上的验证页", "https://login.taobao.com/punish?api=upload-page&secret=sample-query", "verification_required", MTopErrorRiskVerification},
	}
	// testCase 指定本轮上传网页类型及期望的账号状态。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// logBuffer 保存客户端日志，便于检查原始网页和查询参数未泄露。
			var logBuffer bytes.Buffer
			// publishCalls 计数器用于确认最终发布接口未收到请求。
			publishCalls := 0
			// servePage 模拟最终返回的网页和诊断响应头。
			servePage := func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "text/html; charset=utf-8")
				writer.Header().Set("X-Request-ID", "upload-request-1")
				fmt.Fprint(writer, "<!doctype html><html>sample-private-body")
				if testCase.target != "" {
					// 登录页与验证页都可能内嵌验证码脚本，不得据此把登录页当成风控。
					fmt.Fprint(writer, `<script src="/captcha.js"></script>`)
				}
				fmt.Fprint(writer, "</html>")
			}
			// transport 使用本地响应模拟上传状态和平台跳转。
			transport := &dispatchTransport{handlers: map[string]http.HandlerFunc{
				"_upload": func(writer http.ResponseWriter, request *http.Request) {
					if testCase.target != "" {
						http.Redirect(writer, request, testCase.target, http.StatusFound)
						return
					}
					servePage(writer, request)
				},
				"upload-page":                   servePage,
				"mtop.idle.pc.idleitem.publish": func(http.ResponseWriter, *http.Request) { publishCalls++ },
			}}
			// client 通过测试传输层处理请求，所有目标地址均不会访问公网。
			client := &ClientImpl{HTTPClient: &http.Client{Transport: transport}, Logger: slog.New(slog.NewJSONHandler(&logBuffer, nil))}
			// request 保存测试商品和一张待上传图片。
			request := PublishItemRequest{Title: "测试商品", PriceCents: 100, Quantity: 1, Virtual: true, Images: []PublishImage{{Data: tinyPNG(t)}}}
			// outcome、err 是调用真实发布流程得到的结果及错误。
			outcome, err := client.PublishItem(context.Background(), consignCookies, request)
			// uploadErr 用于确认错误被标记为正式发布前的图片上传失败。
			var uploadErr *PublishImageUploadError
			if outcome != nil || publishCalls != 0 || !errors.As(err, &uploadErr) {
				t.Fatalf("上传失败未阻止正式发布: 发布次数=%d，错误类型=%T", publishCalls, err)
			}
			// kind 保存会话处理应识别的底层分类。
			kind, _ := MTopErrorKindOf(err)
			if kind != testCase.kind {
				t.Fatalf("上传分类=%q，期望=%q", kind, testCase.kind)
			}
			// logged 是待检查的日志文本。
			logged := logBuffer.String()
			if !strings.Contains(logged, testCase.reason) || !strings.Contains(logged, "upload-request-1") ||
				strings.Contains(logged, "sample-private-body") || strings.Contains(logged, "sample-query") ||
				strings.Contains(err.Error(), "sample-private-body") || strings.Contains(err.Error(), "sample-query") {
				t.Fatal("上传日志缺少安全元数据或泄露响应内容")
			}
		})
	}
}

// TestUploadPublishImageMissingURL 封装TestUpload发布图片MissingURL业务协调。
func TestUploadPublishImageMissingURL(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"pix":"800x600"}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// err 用于本次流程后续判断的err
	_, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: png1})
	if err == nil || !strings.Contains(err.Error(), "图片上传响应缺少 url") {
		t.Fatalf("err=%v", err)
	}
}

// TestUploadPublishImageFallbackURL 封装TestUpload发布图片FallbackURL业务协调。
func TestUploadPublishImageFallbackURL(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			// object.url 为空，回退到 decoded["url"]
			fmt.Fprint(w, `{"object":{},"url":"https://cdn/fallback.jpg"}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// res、err 用于本次流程后续判断的res、err
	res, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Data: png1})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if res.URL != "https://cdn/fallback.jpg" {
		t.Fatalf("URL=%q", res.URL)
	}
}

// TestUploadPublishImageDecodeConfigFallback 封装TestUpload发布图片Decode配置Fallback业务协调。
func TestUploadPublishImageDecodeConfigFallback(t *testing.T) {
	// pix 字段空，但图片是合法 PNG，走 image.DecodeConfig 回退。
	png1 := tinyPNG(t)
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"_upload": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"object":{"url":"https://cdn/y.jpg"}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// res、err 用于本次流程后续判断的res、err
	res, _, err := client.uploadPublishImage(context.Background(), consignCookies, PublishImage{Filename: "y.png", ContentType: "image/png", Data: png1})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	// tinyPNG 是 1x1
	if res.Width != 1 || res.Height != 1 {
		t.Fatalf("Width=%d Height=%d want 1x1", res.Width, res.Height)
	}
}

// ---- recommendPublishCategory 直接测试 ----

// TestRecommendPublishCategorySuccess 封装TestRecommend发布分类Success业务协调。
func TestRecommendPublishCategorySuccess(t *testing.T) {
	// png1 用于本次流程后续判断的png1
	png1 := tinyPNG(t)
	// imgs 用于本次流程后续判断的imgs
	imgs := []uploadedImage{{URL: "https://cdn/a.jpg", Width: 800, Height: 600}}
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"c1","catName":"类目","channelCatId":"cc1","tbCatId":"tc1"}}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// cat、err 用于本次流程后续判断的cat、err
	cat, _, err := client.recommendPublishCategory(context.Background(), consignCookies, "T", "D", imgs)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	// sub 用于本次流程后续判断的sub
	sub := cat["categoryPredictResult"].(map[string]any)
	if sub["catId"] != "c1" {
		t.Fatalf("cat=%+v", cat)
	}
	_ = png1
}

// TestRecommendPublishCategoryPublicBoundary 覆盖公开类目推荐入口的关键词校验、成功映射和底层错误透传。
func TestRecommendPublishCategoryPublicBoundary(t *testing.T) {
	// emptyClient 保存空关键词校验使用的客户端。
	emptyClient := &ClientImpl{}
	// emptyErr 保存空关键词返回的业务错误。
	_, _, emptyErr := emptyClient.RecommendPublishCategory(context.Background(), consignCookies, " ")
	if emptyErr == nil {
		t.Fatal("空类目关键词应被拒绝")
	}
	// transport 保存类目推荐成功响应的 HTTP 传输替身。
	transport := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, _ *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"c1","catName":"类目","channelCatId":"cc1","tbCatId":"tc1"}}}`)
		},
	}}
	// client 保存公开入口使用的本地 HTTP 客户端。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: transport}}
	// category、updated、successErr 保存公开类目推荐结果和更新后的 Cookie。
	category, updated, successErr := client.RecommendPublishCategory(context.Background(), consignCookies, "关键词")
	if successErr != nil || category.CatID != "c1" || category.ChannelCatID != "cc1" || updated != consignCookies {
		t.Fatalf("公开类目推荐异常 category=%+v updated=%q err=%v", category, updated, successErr)
	}
	// failureClient 保存返回传输错误的公开入口客户端。
	failureClient := &ClientImpl{HTTPClient: &http.Client{Transport: mtopRoundTripError{err: errors.New("recommend transport failed")}}}
	// failureErr 保存公开入口透传的推荐失败错误。
	_, _, failureErr := failureClient.RecommendPublishCategory(context.Background(), consignCookies, "关键词")
	if failureErr == nil || !strings.Contains(failureErr.Error(), "recommend transport failed") {
		t.Fatalf("推荐底层错误未透传: %v", failureErr)
	}
}

// mtopRoundTripError 返回预置的 HTTP 传输错误，隔离公开入口的网络失败路径。
type mtopRoundTripError struct {
	// err 保存本次 HTTP 请求需要返回的传输错误。
	err error
}

// RoundTrip 实现 HTTP 传输端口并返回预置错误。
func (transport mtopRoundTripError) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, transport.err
}

// TestRecommendPublishCategoryUsesSelectedCategoryCard 封装TestRecommend发布分类UsesSelected分类卡密业务协调。
func TestRecommendPublishCategoryUsesSelectedCategoryCard(t *testing.T) {
	// imgs 用于本次流程后续判断的imgs
	imgs := []uploadedImage{{URL: "https://cdn/a.jpg", Width: 800, Height: 600}}
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"cardList":[{"cardData":{"propertyId":"-10000","propertyName":"分类","valuesList":[{"catId":"50023914","catName":"电子资料","channelCatId":"202036301","isClicked":"1"}]}}]}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// category、err 用于本次流程后续判断的category、err
	category, _, err := client.recommendPublishCategory(context.Background(), consignCookies, "其他虚拟资料", "其他虚拟资料", imgs)
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	// selected 用于本次流程后续判断的selected
	selected := category["categoryPredictResult"].(map[string]any)
	if selected["catId"] != "50023914" || selected["catName"] != "电子资料" || selected["channelCatId"] != "202036301" {
		t.Fatalf("selected=%+v", selected)
	}
	if // labels 用于本次流程后续判断的labels
	labels := publishLabels(category); len(labels) != 1 {
		t.Fatalf("labels=%+v", labels)
	}
}

// TestDefaultVirtualPublishCategoryIncludesSelectedCategoryLabel 封装TestDefaultVirtual发布分类IncludesSelected分类Label业务协调。
func TestDefaultVirtualPublishCategoryIncludesSelectedCategoryLabel(t *testing.T) {
	// category 用于本次流程后续判断的分类
	category := DefaultVirtualPublishCategory()
	if category.CatID != "50023914" || category.CatName != "电子资料" || category.ChannelCatID != "202036301" || category.TBCatID != "" {
		t.Fatalf("default category=%+v", category)
	}
	// fallback 用于本次流程后续判断的fallback
	fallback := fallbackPublishCategory(category)
	// labels 用于本次流程后续判断的labels
	labels := publishLabels(fallback)
	if len(labels) != 1 {
		t.Fatalf("labels=%+v", labels)
	}
	// label 用于本次流程后续判断的label
	label := labels[0].(map[string]any)
	if label["channelCateId"] != "202036301" || label["channelCateName"] != "电子资料" || label["propertyId"] != "-10000" {
		t.Fatalf("label=%+v", label)
	}
}

// TestRecommendPublishCategoryDataNil 封装TestRecommend发布分类数据Nil业务协调。
func TestRecommendPublishCategoryDataNil(t *testing.T) {
	// imgs 用于本次流程后续判断的imgs
	imgs := []uploadedImage{{URL: "u", Width: 1, Height: 1}}
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"]}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// err 用于本次流程后续判断的err
	_, _, err := client.recommendPublishCategory(context.Background(), consignCookies, "T", "D", imgs)
	if err == nil || !strings.Contains(err.Error(), "类目推荐响应缺少 data") {
		t.Fatalf("err=%v", err)
	}
}

// TestRecommendPublishCategoryEmptyCatId 封装TestRecommend发布分类EmptyCat标识业务协调。
func TestRecommendPublishCategoryEmptyCatId(t *testing.T) {
	// imgs 用于本次流程后续判断的imgs
	imgs := []uploadedImage{{URL: "u", Width: 1, Height: 1}}
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{}}}`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// err 用于本次流程后续判断的err
	_, _, err := client.recommendPublishCategory(context.Background(), consignCookies, "T", "D", imgs)
	if err == nil || !strings.Contains(err.Error(), "未能自动识别商品类目") {
		t.Fatalf("err=%v", err)
	}
}

// ---- callMTop / buildMTopQuery ----

// TestCallMTopParseFailure 封装TestCallMTopParseFailure业务协调。
func TestCallMTopParseFailure(t *testing.T) {
	// dt 用于本次流程后续判断的dt
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"some.api": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `bad{`)
		},
	}}
	// client 用于本次流程后续判断的client
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// err 用于本次流程后续判断的err
	_, _, err := client.callMTop(context.Background(), consignCookies, "http://x", "some.api", "1.0", "spm", "spmPre", "log", map[string]any{"k": "v"})
	if err == nil || !strings.Contains(err.Error(), "解析 some.api 响应失败") {
		t.Fatalf("err=%v", err)
	}
}

// TestCallMTopHTTPFailureIncludesReason 验证发布 MTOP 非 2xx 响应会保留平台错误码和原因。
func TestCallMTopHTTPFailureIncludesReason(t *testing.T) {
	// dt 用于本次流程后续判断的 HTTP 响应分发。
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"some.api": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `{"ret":["FAIL_BIZ_CATEGORY_UNAVAILABLE::商品类目暂不可用"]}`)
		},
	}}
	// client 用于本次流程后续判断的本地 MTOP 客户端。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// err 用于本次流程后续判断的发布接口失败。
	_, _, err := client.callMTop(context.Background(), consignCookies, "http://x", "some.api", "1.0", "spm", "spmPre", "log", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") || !strings.Contains(err.Error(), "FAIL_BIZ_CATEGORY_UNAVAILABLE") || !strings.Contains(err.Error(), "商品类目暂不可用") {
		t.Fatalf("发布 HTTP 错误原因未保留: %v", err)
	}
}

// TestCallMTopRequestError 封装TestCallMTop请求错误业务协调。
func TestCallMTopRequestError(t *testing.T) {
	// 指向不可达地址
	client := &ClientImpl{HTTPClient: &http.Client{Transport: &rewriteTransport{base: http.DefaultTransport, target: "http://127.0.0.1:1"}, Timeout: 0}}
	// err 用于本次流程后续判断的err
	_, _, err := client.callMTop(context.Background(), consignCookies, "http://127.0.0.1:1", "any.api", "1.0", "s", "p", "l", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "any.api 请求失败") {
		t.Fatalf("err=%v", err)
	}
}

// TestBuildMTopQuery 封装TestBuildMTop查询业务协调。
func TestBuildMTopQuery(t *testing.T) {
	// q 用于本次流程后续判断的q
	q := buildMTopQuery("myapi", "2.0", "T", "SIGN", "spmCnt", "spmPre", "logID")
	if !strings.Contains(q, "api=myapi") || !strings.Contains(q, "v=2.0") ||
		!strings.Contains(q, "t=T") || !strings.Contains(q, "sign=SIGN") ||
		!strings.Contains(q, "spm_cnt=spmCnt") || !strings.Contains(q, "spm_pre=spmPre") ||
		!strings.Contains(q, "log_id=logID") {
		t.Fatalf("query=%q 缺字段", q)
	}
}

// ---- 发布相关纯函数 ----

// TestPublishImagePayload 封装Test发布图片请求载荷业务协调。
func TestPublishImagePayload(t *testing.T) {
	// p 用于本次流程后续判断的p
	p := publishImagePayload(uploadedImage{URL: "u", Width: 100, Height: 200}, true)
	if p["url"] != "u" || p["widthSize"] != 100 || p["heightSize"] != 200 ||
		p["major"] != true || p["type"] != 0 || p["status"] != "done" {
		t.Fatalf("payload=%+v", p)
	}
}

// TestPublishLabelsExtractsClicked 封装Test发布LabelsExtractsClicked业务协调。
func TestPublishLabelsExtractsClicked(t *testing.T) {
	// category 用于本次流程后续判断的分类
	category := map[string]any{
		"cardList": []any{
			map[string]any{
				"cardData": map[string]any{
					"propertyId":   "p1",
					"propertyName": "品牌",
					"valuesList": []any{
						map[string]any{"isClicked": false, "catName": "X"},
						map[string]any{"isClicked": true, "catName": "Nike", "channelCatId": "cc", "tbCatId": "tc"},
					},
				},
			},
		},
	}
	// labels 用于本次流程后续判断的labels
	labels := publishLabels(category)
	if len(labels) != 1 {
		t.Fatalf("labels=%d want 1", len(labels))
	}
	// l 用于本次流程后续判断的l
	l := labels[0].(map[string]any)
	if l["propertyId"] != "p1" || l["channelCateId"] != "cc" || l["tbCatId"] != "tc" {
		t.Fatalf("label=%+v", l)
	}
	if l["properties"] != "p1##品牌:cc##Nike" {
		t.Fatalf("properties=%v", l["properties"])
	}
}

// TestPublishLabelsEmpty 封装Test发布LabelsEmpty业务协调。
func TestPublishLabelsEmpty(t *testing.T) {
	if // got 用于本次流程后续判断的got
	got := publishLabels(map[string]any{}); len(got) != 0 {
		t.Fatalf("got=%v", got)
	}
	// cardData 为 nil 的卡片应跳过
	out := publishLabels(map[string]any{"cardList": []any{map[string]any{"cardData": nil}}})
	if len(out) != 0 {
		t.Fatalf("got=%v", out)
	}
	// missingValuesList 是平台省略 valuesList 的异常属性卡片。
	missingValuesList := map[string]any{"cardList": []any{map[string]any{"cardData": map[string]any{"propertyId": "p1"}}}}
	if // got 用于本次流程后续判断的got
	got := publishLabels(missingValuesList); len(got) != 0 {
		t.Fatalf("缺失 valuesList 时应跳过卡片: got=%v", got)
	}
	// nullValuesList 是平台将 valuesList 返回为 null 的异常属性卡片。
	nullValuesList := map[string]any{"cardList": []any{map[string]any{"cardData": map[string]any{"propertyId": "p1", "valuesList": nil}}}}
	if // got 用于本次流程后续判断的got
	got := publishLabels(nullValuesList); len(got) != 0 {
		t.Fatalf("valuesList 为 null 时应跳过卡片: got=%v", got)
	}
}

// TestPublishErrorError 封装Test发布错误错误业务协调。
func TestPublishErrorError(t *testing.T) {
	// 有 Ret
	e := &PublishError{Ret: []string{"FAIL::a", "FAIL::b"}}
	if // got 用于本次流程后续判断的got
	got := e.Error(); got != "FAIL::a; FAIL::b" {
		t.Fatalf("Error()=%q", got)
	}
	// 无 Ret，有 Body
	e = &PublishError{Code: PublishErrorUnknown, Body: "some body"}
	if // got 用于本次流程后续判断的got
	got := e.Error(); got != "some body" {
		t.Fatalf("Error()=%q", got)
	}
	// 无 Ret 无 Body，回落 Code
	e = &PublishError{Code: PublishErrorUnknown}
	if // got 用于本次流程后续判断的got
	got := e.Error(); got != string(PublishErrorUnknown) {
		t.Fatalf("Error()=%q", got)
	}
	// 长 Body 截断
	longBody := strings.Repeat("x", 300)
	e = &PublishError{Code: PublishErrorUnknown, Body: longBody}
	// got 用于本次流程后续判断的got
	got := e.Error()
	if !strings.HasPrefix(got, "xxxxx") || len(got) > 244 {
		t.Fatalf("Error() 截断异常 len=%d", len(got))
	}
}

// TestClassifyPublishErrorUnknown 封装TestClassify发布错误Unknown业务协调。
func TestClassifyPublishErrorUnknown(t *testing.T) {
	// 非已知错误，回落 unknown
	err := classifyPublishError([]string{"FAIL_BIZ_RANDOM::随机错误"}, map[string]any{})
	// pe 用于本次流程后续判断的pe
	var pe *PublishError
	if !errors.As(err, &pe) || pe.Code != PublishErrorUnknown {
		t.Fatalf("err=%v want unknown", err)
	}
}

// TestClassifyPublishErrorLoginInBody 封装TestClassify发布错误登录In请求体业务协调。
func TestClassifyPublishErrorLoginInBody(t *testing.T) {
	// ret 非空，但 body 含 login
	err := classifyPublishError([]string{}, map[string]any{"msg": "need login again"})
	// pe 用于本次流程后续判断的pe
	var pe *PublishError
	if !errors.As(err, &pe) || pe.Code != PublishErrorTokenExpired {
		t.Fatalf("err=%v want token expired", err)
	}
}

// TestContainsAny 封装TestContainsAny业务协调。
func TestContainsAny(t *testing.T) {
	if !containsAny("has stock permission", []string{"stock", "permission"}) {
		t.Fatalf("want true")
	}
	if containsAny("nothing here", []string{"stock", "permission"}) {
		t.Fatalf("want false")
	}
	if containsAny("", []string{}) {
		t.Fatalf("empty want false")
	}
}

// TestRetFromDecoded 封装TestRetFromDecoded业务协调。
func TestRetFromDecoded(t *testing.T) {
	// decoded 用于本次流程后续判断的decoded
	decoded := map[string]any{"ret": []any{"SUCCESS::a", "FAIL::b", 123}}
	// got 用于本次流程后续判断的got
	got := retFromDecoded(decoded)
	if len(got) != 3 || got[0] != "SUCCESS::a" || got[1] != "FAIL::b" || got[2] != "123" {
		t.Fatalf("got=%v", got)
	}
	// 无 ret 字段
	if got := retFromDecoded(map[string]any{}); len(got) != 0 {
		t.Fatalf("got=%v", got)
	}
}

// TestMapFromAny 封装TestMapFromAny业务协调。
func TestMapFromAny(t *testing.T) {
	if // m 用于本次流程后续判断的m
	m := mapFromAny(map[string]any{"k": "v"}); m == nil || m["k"] != "v" {
		t.Fatalf("m=%v", m)
	}
	if // m 用于本次流程后续判断的m
	m := mapFromAny("not-map"); m != nil {
		t.Fatalf("m=%v want nil", m)
	}
	if // m 用于本次流程后续判断的m
	m := mapFromAny(nil); m != nil {
		t.Fatalf("m=%v want nil", m)
	}
}

// TestFindStringDeepNested 封装TestFindStringDeepNested业务协调。
func TestFindStringDeepNested(t *testing.T) {
	// v 用于本次流程后续判断的v
	v := map[string]any{
		"a": []any{
			map[string]any{"b": map[string]any{"item_id": "deep-id"}},
		},
	}
	if // got 用于本次流程后续判断的got
	got := findStringDeep(v, "itemId", "item_id", "id"); got != "deep-id" {
		t.Fatalf("got=%q", got)
	}
	// 多 key 命中第一个非空
	v = map[string]any{"id": "first"}
	if // got 用于本次流程后续判断的got
	got := findStringDeep(v, "itemId", "item_id", "id"); got != "first" {
		t.Fatalf("got=%q", got)
	}
	// 找不到
	if got := findStringDeep(map[string]any{"a": "b"}, "missing"); got != "" {
		t.Fatalf("got=%q", got)
	}
}

// TestEscapeMultipartFilename 封装TestEscapeMultipartFilename业务协调。
func TestEscapeMultipartFilename(t *testing.T) {
	if // got 用于本次流程后续判断的got
	got := escapeMultipartFilename(`a"b\c`); got != `a\"b\\c` {
		t.Fatalf("got=%q", got)
	}
	if // got 用于本次流程后续判断的got
	got := escapeMultipartFilename("normal"); got != "normal" {
		t.Fatalf("got=%q", got)
	}
}

// ---- helpers ----

// tinyPNG 封装tinyPNG业务协调。
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	// img 用于本次流程后续判断的img
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	// buf 用于本次流程后续判断的buf
	var buf bytes.Buffer
	if // err 用于本次流程后续判断的err
	err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

// readBody 封装read请求体业务协调。
func readBody(r *http.Request) string {
	// buf 用于本次流程后续判断的buf
	buf := make([]byte, r.ContentLength)
	r.Body.Read(buf)
	return string(buf)
}

// parseDataURL 解析 "data=%7B...%7D" 形式的 body 中的 data 字段为 map。
func parseDataURL(body string) (map[string]any, bool) {
	if !strings.HasPrefix(body, "data=") {
		return nil, false
	}
	// enc 用于本次流程后续判断的enc
	enc := strings.TrimPrefix(body, "data=")
	// dec、err 用于本次流程后续判断的dec、err
	dec, err := url.QueryUnescape(enc)
	if err != nil {
		return nil, false
	}
	// m 用于本次流程后续判断的m
	var m map[string]any
	if // err 用于本次流程后续判断的err
	err := json.Unmarshal([]byte(dec), &m); err != nil {
		return nil, false
	}
	return m, true
}

// TestRecommendPublishCategoryCandidatesKeepsPrimaryFirstAndDedupes 验证候选列表以主推荐开头、保持平台顺序、按 catId 去重并丢弃不完整项。
func TestRecommendPublishCategoryCandidatesKeepsPrimaryFirstAndDedupes(t *testing.T) {
	// requests 统计推荐接口被调用次数，候选读取必须只发起一次平台请求。
	requests := 0
	// dt 返回含主推荐、重复项、缺少频道的无效项、非分类卡片和两个有效候选的响应。
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			requests++
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"1","catName":"电子资料","channelCatId":"11"},"cardList":[`+
				`{"cardData":{"propertyId":"-10000","valuesList":[`+
				`{"catId":"1","catName":"电子资料","channelCatId":"11","isClicked":"1"},`+
				`{"catId":"2","catName":"游戏软件平台","channelCatId":"22","tbCatId":"222"},`+
				`{"catId":"3","catName":"缺少频道"},`+
				`{"catId":"4","catName":"游戏账号","channelCatId":"44"}]}},`+
				`{"cardData":{"propertyId":"99","valuesList":[{"catId":"5","catName":"非分类","channelCatId":"55"}]}}]}}`)
		},
	}}
	// client 使用本地分发传输，不访问真实平台。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// candidates、_、err 保存候选类目列表和调用错误。
	candidates, _, err := client.RecommendPublishCategoryCandidates(context.Background(), consignCookies, " 游戏 ")
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	// wantIDs 是期望的候选顺序：主推荐在前，其余按平台顺序，重复、不完整、非分类卡片被排除。
	wantIDs := []string{"1", "2", "4"}
	if len(candidates) != len(wantIDs) {
		t.Fatalf("candidates=%+v", candidates)
	}
	// index、wantID 表示当前比对的候选位置和期望类目 ID。
	for index, wantID := range wantIDs {
		if candidates[index].CatID != wantID {
			t.Fatalf("candidates[%d]=%+v want %s", index, candidates[index], wantID)
		}
	}
	if candidates[1].CatName != "游戏软件平台" || candidates[1].ChannelCatID != "22" || candidates[1].TBCatID != "222" {
		t.Fatalf("候选字段丢失: %+v", candidates[1])
	}
	if requests != 1 {
		t.Fatalf("候选读取应只请求一次平台接口: %d", requests)
	}
}

// TestRecommendPublishCategoryCandidatesOnlyPrimary 验证响应没有候选卡片时仍返回仅含主推荐的列表，以及空关键词被拒绝。
func TestRecommendPublishCategoryCandidatesOnlyPrimary(t *testing.T) {
	// dt 返回只有 categoryPredictResult 的响应。
	dt := &dispatchTransport{handlers: map[string]http.HandlerFunc{
		"mtop.taobao.idle.kgraph.property.recommend": func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"ret":["SUCCESS::调用成功"],"data":{"categoryPredictResult":{"catId":"1","catName":"电子资料","channelCatId":"11"}}}`)
		},
	}}
	// client 使用本地分发传输。
	client := &ClientImpl{HTTPClient: &http.Client{Transport: dt}}
	// candidates、_、err 保存候选类目和错误。
	candidates, _, err := client.RecommendPublishCategoryCandidates(context.Background(), consignCookies, "资料")
	if err != nil || len(candidates) != 1 || candidates[0].CatID != "1" {
		t.Fatalf("candidates=%+v err=%v", candidates, err)
	}
	// emptyErr 保存空关键词被拒绝的错误。
	if _, _, emptyErr := client.RecommendPublishCategoryCandidates(context.Background(), consignCookies, "  "); emptyErr == nil {
		t.Fatal("空关键词应被拒绝")
	}
}
