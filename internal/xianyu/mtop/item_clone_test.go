package mtop

import (
	"context"
	"encoding/json"
	"errors"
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

// TestCloneContentOutOfStockAndEmptySpecImage 验证售罄商品返回明确原因，且空规格图对象回退到 propertyImageList。
func TestCloneContentOutOfStockAndEmptySpecImage(t *testing.T) {
	// single 是库存为零的合法单规格快照，应返回售罄专用错误而非通用不可用错误。
	var single map[string]any
	// err 是单规格本地夹具解析错误。
	if err := json.Unmarshal([]byte(itemEditSingleDetail), &single); err != nil {
		t.Fatal(err)
	}
	// err 是售罄快照的克隆结果，应为售罄专用错误。
	if _, err := (&ItemEditDetail{Quantity: 0, raw: single}).CloneContent(); !errors.Is(err, ErrItemCloneOutOfStock) {
		t.Fatalf("售罄商品应返回 ErrItemCloneOutOfStock：%v", err)
	}
	// multi 是规格值携带空 propertyValueImg 对象的多规格快照，图片应取自 propertyImageList。
	var multi map[string]any
	// err 是多规格本地夹具解析错误。
	if err := json.Unmarshal([]byte(itemEditMultiDetail), &multi); err != nil {
		t.Fatal(err)
	}
	multi["imageInfoDOList"] = []any{map[string]any{"url": "https://example.com/main.png"}}
	multi["itemPostFeeDTO"] = map[string]any{"canFreeShipping": true}
	multi["propertyImageList"] = []any{map[string]any{"property": map[string]any{"propertyText": "颜色", "valueText": "红"}, "url": "https://example.com/red.png"}}
	// rows 为每种颜色补齐第二个尺码，满足每个规格维度至少两个值的发布约束。
	rows := multi["itemSkuList"].([]any)
	// row 是原有 S 码组合，用于派生 M 码组合。
	for _, row := range append([]any{}, rows...) {
		// fields 是该组合的协议对象。
		fields := mapFromAny(row)
		// props 是该组合的规格项列表。
		props := fields["propertyList"].([]any)
		rows = append(rows, map[string]any{"priceInCent": fields["priceInCent"], "quantity": fields["quantity"], "propertyList": []any{props[0], map[string]any{"propertyText": "尺码", "valueText": "M"}}})
	}
	multi["itemSkuList"] = rows
	// properties 是由原规格行还原的维度，随后给每个规格值补空图片对象。
	properties := rebuildItemProperties(rows)
	// property 是当前规格维度。
	for _, property := range properties {
		// value 是该维度的规格值，被补上空图片对象。
		for _, value := range mapFromAny(property)["propertyValues"].([]any) {
			mapFromAny(value)["propertyValueImg"] = map[string]any{}
		}
	}
	multi["itemProperties"] = properties
	// content、err 是含空规格图对象快照的克隆结果。
	content, err := (&ItemEditDetail{MultiSpec: true, Quantity: 12, raw: multi}).CloneContent()
	if err != nil {
		t.Fatal(err)
	}
	if len(content.SpecImages) != 1 {
		t.Fatalf("空规格图对象应回退到 propertyImageList：%d", len(content.SpecImages))
	}
}

// TestCloneContentEmptyImageURLAndDefaultSKU 验证空主图地址在下载前被整体拒绝，单规格商品附带的默认 SKU 行被忽略。
func TestCloneContentEmptyImageURLAndDefaultSKU(t *testing.T) {
	// raw 是合法单规格本地夹具；先追加一行默认 SKU，克隆应成功且不产生规格。
	var raw map[string]any
	// decodeErr 是夹具解析错误。
	if decodeErr := json.Unmarshal([]byte(itemEditSingleDetail), &raw); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	raw["itemSkuList"] = []any{map[string]any{"priceInCent": "100", "quantity": "3", "propertyList": []any{}}}
	// content、cloneErr 是带默认 SKU 行的单规格克隆结果。
	content, cloneErr := (&ItemEditDetail{Quantity: 5, raw: raw}).CloneContent()
	if cloneErr != nil || len(content.Specs) != 0 || len(content.SKUs) != 0 {
		t.Fatalf("单规格默认 SKU 应被忽略：%v", cloneErr)
	}
	raw["imageInfoDOList"] = []any{map[string]any{"url": "https://example.com/a.png"}, map[string]any{"url": ""}}
	// emptyErr 是含空主图地址的克隆结果，必须拒绝整个源。
	if _, emptyErr := (&ItemEditDetail{Quantity: 5, raw: raw}).CloneContent(); !errors.Is(emptyErr, ErrItemEditDetailUnusable) {
		t.Fatalf("空主图地址应被拒绝：%v", emptyErr)
	}
}

// TestCloneContentRejectsLossyMultiSpecAndBrokenSpecImage 验证带实际规格组合却缺规格维度的商品，以及带空地址的规格图对象，不会被静默降级复制。
func TestCloneContentRejectsLossyMultiSpecAndBrokenSpecImage(t *testing.T) {
	// raw 是合法单规格夹具，追加带实际规格组合的 SKU 行但不声明规格维度，克隆必须拒绝而不是丢弃 SKU。
	var raw map[string]any
	// decodeErr 是夹具解析错误。
	if decodeErr := json.Unmarshal([]byte(itemEditSingleDetail), &raw); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	raw["itemSkuList"] = []any{map[string]any{"priceInCent": "100", "quantity": "3", "propertyList": []any{map[string]any{"propertyText": "颜色", "valueText": "红"}}}}
	// lossyErr 是带规格组合但无维度（且不经 MultiSpec 重建）的克隆结果。
	if _, lossyErr := (&ItemEditDetail{Quantity: 5, raw: raw}).CloneContent(); !errors.Is(lossyErr, ErrItemEditDetailUnusable) {
		t.Fatalf("带规格组合缺维度的商品不得降级为单规格模板：%v", lossyErr)
	}
	// multi 是带完整规格维度的多规格快照，用于验证规格图对象的三种形态。
	var multi map[string]any
	// decodeErr 是多规格夹具解析错误。
	if decodeErr := json.Unmarshal([]byte(itemEditSingleDetail), &multi); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	multi["itemSkuList"] = []any{
		map[string]any{"priceInCent": "100", "quantity": "3", "propertyList": []any{map[string]any{"propertyText": "颜色", "valueText": "红"}}},
		map[string]any{"priceInCent": "100", "quantity": "3", "propertyList": []any{map[string]any{"propertyText": "颜色", "valueText": "蓝"}}},
	}
	// image、wantErr 分别是规格图 JSON 文本及其是否应被拒绝。
	for image, wantErr := range map[string]bool{`{"url":""}`: true, `"x"`: true, `{}`: false} {
		// red 为带图片字段的红色规格值。
		red := map[string]any{"propertyValue": "红"}
		// decoded 是由 image 文本解码出的规格图取值。
		var decoded any
		// decodeErr 是规格图文本解码错误。
		if decodeErr := json.Unmarshal([]byte(image), &decoded); decodeErr != nil {
			t.Fatal(decodeErr)
		}
		red["propertyValueImg"] = decoded
		multi["itemProperties"] = []any{map[string]any{"propertyName": "颜色", "propertyValues": []any{red, map[string]any{"propertyValue": "蓝"}}}}
		// content、cloneErr 是当前规格图形态下的克隆结果。
		content, cloneErr := (&ItemEditDetail{MultiSpec: true, Quantity: 6, raw: multi}).CloneContent()
		if wantErr {
			if !errors.Is(cloneErr, ErrItemEditDetailUnusable) {
				t.Fatalf("规格图 %s 应被拒绝：%v", image, cloneErr)
			}
			continue
		}
		if cloneErr != nil || len(content.SpecImages) != 0 {
			t.Fatalf("完全空的规格图对象应视为未提供：%+v %v", content.SpecImages, cloneErr)
		}
	}
}

// TestCloneContentDefaultSKUThroughRealParser 验证经真实解析器得到的带默认 SKU 行的商品（MultiSpec 为真、无规格维度）可被克隆为单规格模板。
func TestCloneContentDefaultSKUThroughRealParser(t *testing.T) {
	// raw 是合法单规格夹具，追加无规格组合的默认 SKU 行。
	var raw map[string]any
	// decodeErr 是夹具解析错误。
	if decodeErr := json.Unmarshal([]byte(itemEditSingleDetail), &raw); decodeErr != nil {
		t.Fatal(decodeErr)
	}
	raw["itemSkuList"] = []any{map[string]any{"skuId": "9001", "priceInCent": "100", "quantity": "3", "propertyList": []any{}}}
	// detail、parseErr 是真实解析器的输出，此时 MultiSpec 为真。
	detail, parseErr := parseItemEditDetail(map[string]any{"data": raw})
	if parseErr != nil || !detail.MultiSpec {
		t.Fatalf("夹具应经解析器得到 MultiSpec：%v", parseErr)
	}
	// content、cloneErr 是克隆结果：忽略默认行，保持单规格并沿用库存。
	content, cloneErr := detail.CloneContent()
	if cloneErr != nil || len(content.Specs) != 0 || len(content.SKUs) != 0 || content.Quantity != 3 {
		t.Fatalf("默认 SKU 行应被忽略：%+v %v", content, cloneErr)
	}
}
