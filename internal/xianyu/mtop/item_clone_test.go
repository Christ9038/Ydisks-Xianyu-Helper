package mtop

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// TestCloneContentPreservesSupportedFields 验证一次只读详情可转换成发布支持的单规格内容且不修改原响应。
func TestCloneContentPreservesSupportedFields(t *testing.T) {
	// client、recorder 是完全本地的 MTOP 详情夹具。
	client, recorder := newItemEditServer(t, itemEditOK(itemEditSingleDetail), "")
	// detail、readErr 是当前只读详情，不接触真实平台。
	detail, readErr := client.FetchItemEditDetail(context.Background(), itemEditTestCookies, "item-1")
	if readErr != nil {
		t.Fatal(readErr)
	}
	// before 保存原始 JSON，用于验证复制没有改写源对象。
	before, _ := json.Marshal(detail.raw)
	// content、cloneErr 是已去除源商品和 SKU 身份的复制内容。
	content, cloneErr := detail.CloneContent()
	if cloneErr != nil || content.Title != "测试商品" || content.Description != "描述" || content.PriceCents != 12000 || content.Quantity != 242 || content.PostageMode != "free" || len(content.Images) != 1 || content.Category.ChannelCatID != "2" {
		t.Fatal("单规格内容复制不完整")
	}
	// after 保存复制后的原始 JSON；原平台快照和调用次数必须保持不变。
	after, _ := json.Marshal(detail.raw)
	if string(before) != string(after) || len(recorder.apis) != 1 {
		t.Fatal("克隆修改了源快照或额外请求平台")
	}
}

// TestCloneContentMultiSpec 验证完整规格、SKU 和两种图片映射，以及损坏字段的拒绝路径。
func TestCloneContentMultiSpec(t *testing.T) {
	// raw 是本地多规格协议夹具，补齐真实克隆必需的主图和运费字段。
	var raw map[string]any
	// err 是本地协议夹具解析错误。
	if err := json.Unmarshal([]byte(itemEditMultiDetail), &raw); err != nil {
		t.Fatal(err)
	}
	raw["imageInfoDOList"] = []any{map[string]any{"url": "https://example.com/main.png"}}
	raw["itemPostFeeDTO"] = map[string]any{"canFreeShipping": true}
	raw["propertyImageList"] = []any{map[string]any{"property": map[string]any{"propertyText": "颜色", "valueText": "红"}, "url": "https://example.com/red.png"}}
	// rows 为两种颜色补齐第二个尺码，符合现有发布器每维至少两个值的支持范围。
	rows := raw["itemSkuList"].([]any)
	// row 是原有 S 码组合，新增 M 码时保留原颜色、价格与库存。
	for _, row := range append([]any{}, rows...) {
		// fields 是本测试独立构造的规格对象。
		fields := mapFromAny(row)
		// properties 保存原颜色项，新尺码项独立构建，不修改源行。
		properties := fields["propertyList"].([]any)
		rows = append(rows, map[string]any{"priceInCent": fields["priceInCent"], "quantity": fields["quantity"], "propertyList": []any{properties[0], map[string]any{"propertyText": "尺码", "valueText": "M"}}})
	}
	raw["itemSkuList"] = rows
	// detail 是已经通过库存详情解析器校验过的多规格快照。
	detail := &ItemEditDetail{MultiSpec: true, Quantity: 12, raw: raw}
	// content、cloneErr 检查由原规格行还原的完整发布组合。
	content, cloneErr := detail.CloneContent()
	if cloneErr != nil || len(content.Specs) != 2 || len(content.SKUs) != 4 || len(content.SpecImages) != 1 || content.Specs[0].Values[0].ImageIndex != 0 || content.SKUs[1].PriceCents != 200 {
		t.Fatal("多规格或规格图片复制错误")
	}
	mapFromAny(rows[0])["priceInCent"] = "bad-price"
	// priceErr 验证 SKU 金额损坏不能被当成零价格继续复制。
	if _, priceErr := detail.CloneContent(); priceErr == nil {
		t.Fatal("损坏的 SKU 金额未拒绝")
	}
	mapFromAny(rows[0])["priceInCent"] = "100"
	raw["itemProperties"] = []any{map[string]any{"propertyName": "颜色", "propertyValues": []any{map[string]any{"propertyValue": "红", "propertyValueImg": map[string]any{"url": "https://example.com/red.png"}}}}, map[string]any{"propertyName": "尺码", "propertyValues": []any{map[string]any{"propertyValue": "S"}}}}
	// invalid、invalidErr 验证维度与 SKU 不完整匹配时拒绝整个源内容。
	invalid, invalidErr := detail.CloneContent()
	if invalidErr == nil || !reflect.DeepEqual(invalid, ItemCloneContent{}) {
		t.Fatal("不完整规格必须整批拒绝")
	}
	// invalidProperties 是平台显式声明了规格图但值类型错误的边界，不能作为无图商品保存。
	invalidProperties := raw["itemProperties"].([]any)
	mapFromAny(mapFromAny(invalidProperties[0])["propertyValues"].([]any)[0])["propertyValueImg"] = "unsupported-image-shape"
	// imageErr 验证显式错误类型会立即终止转换。
	if _, imageErr := detail.CloneContent(); imageErr == nil {
		t.Fatal("规格图类型错误被静默丢弃")
	}
	delete(raw, "itemPostFeeDTO")
	// err 验证缺失邮费对象时拒绝猜测。
	if _, err := detail.CloneContent(); err == nil {
		t.Fatal("未知运费不能静默默认为包邮")
	}
}

// TestCloneContentRejectsDamagedSource 验证源金额、主图、标题和库存损坏均不会被默认值掩盖。
func TestCloneContentRejectsDamagedSource(t *testing.T) {
	// field 是当前需要破坏的外部字段。
	for _, field := range []string{"price", "original", "postage", "title", "images", "quantity", "zero-price", "unknown-postage"} {
		// raw 是每个用例独立的合法单规格基底。
		var raw map[string]any
		// decodeErr 检查本地固定夹具，不涉及网络响应或秘密。
		if decodeErr := json.Unmarshal([]byte(itemEditSingleDetail), &raw); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		// detail 保存当前独立被破坏的源快照。
		detail := &ItemEditDetail{Quantity: 242, raw: raw}
		switch field {
		case "price":
			mapFromAny(raw["itemPriceDTO"])["priceInCent"] = "bad-price"
		case "original":
			mapFromAny(raw["itemPriceDTO"])["origPriceInCent"] = "-1"
		case "postage":
			raw["itemPostFeeDTO"] = map[string]any{"postPriceInCent": "bad-postage"}
		case "title":
			mapFromAny(raw["itemTextDTO"])["title"] = ""
		case "images":
			raw["imageInfoDOList"] = nil
		case "quantity":
			detail.Quantity = 0
		case "zero-price":
			mapFromAny(raw["itemPriceDTO"])["priceInCent"] = "0"
		case "unknown-postage":
			raw["itemPostFeeDTO"] = map[string]any{"supportFreight": true}
		}
		// cloneErr 应在协议转换边界拒绝整个源内容，不能创建部分模板。
		if _, cloneErr := detail.CloneContent(); cloneErr == nil {
			t.Fatalf("损坏字段未拒绝：%s", field)
		}
	}
}

// TestCloneContentPostageRoundTrip 验证克隆保留原有发布器的四种运费模式，不把固定邮费误判为按距离计费。
func TestCloneContentPostageRoundTrip(t *testing.T) {
	// mode 是当前原有发布协议支持的运费模式。
	for _, mode := range []string{"free", "distance", "fixed", "none"} {
		// raw 保存独立单规格源，避免用例之间修改彼此的响应。
		var raw map[string]any
		// decodeErr 只涉及本地固定夹具格式。
		if decodeErr := json.Unmarshal([]byte(itemEditSingleDetail), &raw); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		raw["itemPostFeeDTO"] = postageDTO(PublishItemRequest{PostageMode: mode, PostageCents: 450})
		// content、cloneErr 是根据同一发布协议反解的商品内容。
		content, cloneErr := (&ItemEditDetail{Quantity: 242, raw: raw}).CloneContent()
		if cloneErr != nil || content.PostageMode != mode || mode == "fixed" && content.PostageCents != 450 {
			t.Fatalf("运费模式未保留：%s", mode)
		}
	}
}
