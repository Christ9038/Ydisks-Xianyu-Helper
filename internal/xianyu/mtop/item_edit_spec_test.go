package mtop

import (
	"testing"

	"xianyu-go/internal/orderspec"
)

// TestParseItemStockSKURuleSpec 验证规格行只在完整且无歧义时给出可用于规则匹配的规格列。
func TestParseItemStockSKURuleSpec(t *testing.T) {
	// property 构造一条平台规格属性。
	property := func(name, value string) any {
		return map[string]any{"propertyText": name, "valueText": value}
	}
	// cases 覆盖单维、多维、不完整和含分隔符的规格行。
	cases := []struct {
		// name 是用例名称；wantName、wantValue 是期望规格列。
		name, wantName, wantValue string
		// properties 是平台返回的规格属性。
		properties []any
	}{
		{name: "单维", properties: []any{property(" 颜色 ", " 红色 ")}, wantName: "颜色", wantValue: "红色"},
		{name: "双维保持平台顺序", properties: []any{property("颜色", "红色"), property("尺码", "M")}, wantName: "颜色；尺码", wantValue: "红色；M"},
		{name: "逗号属于规格值", properties: []any{property("套餐", "红,蓝"), property("时长", "一年")}, wantName: "套餐；时长", wantValue: "红,蓝；一年"},
		{name: "退回实际规格值", properties: []any{map[string]any{"propertyText": "颜色", "actualValueText": "红色"}}, wantName: "颜色", wantValue: "红色"},
		{name: "缺规格名", properties: []any{property("", "红色")}},
		{name: "缺一维规格值", properties: []any{property("颜色", "红色"), property("尺码", "")}},
		{name: "规格值含分号", properties: []any{property("颜色", "红；蓝")}},
		{name: "名称和值都含分号", properties: []any{property("颜色;尺码", "红;M")}},
		{name: "规格值的逗号后像新规格对", properties: []any{property("套餐", "A套餐,赠品:贴纸")}},
		{name: "规格值的竖线后像新规格对", properties: []any{property("套餐", "A|赠品=贴纸")}},
		{name: "规格名含冒号", properties: []any{property("规格:类型", "标准")}},
		{name: "规格名含等号", properties: []any{property("规格=类型", "标准")}},
		{name: "规格值含普通冒号", properties: []any{property("时间", "10:30"), property("尺码", "M")}, wantName: "时间；尺码", wantValue: "10:30；M"},
		{name: "无规格属性"},
	}
	// testCase 是当前规格行场景。
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// got 是解析后的规格行。
			got := parseItemStockSKU(map[string]any{"skuId": "1", "propertyList": testCase.properties})
			if got.SpecName != testCase.wantName || got.SpecValue != testCase.wantValue {
				t.Fatalf("规格列不符: %+v", got)
			}
			if got.Key != "sku:1" {
				t.Fatalf("规格识别不应影响库存行标识: %+v", got)
			}
		})
	}
}

// TestItemStockSKUSpecMatchesOrderSpec 验证同一 SKU 从商品详情和订单详情得到的规格满足发货匹配。
func TestItemStockSKUSpecMatchesOrderSpec(t *testing.T) {
	// sku 是商品编辑详情中的规格行。
	sku := parseItemStockSKU(map[string]any{"skuId": "1", "propertyList": []any{
		map[string]any{"propertyText": "颜色", "valueText": "红色"},
		map[string]any{"propertyText": "尺码", "valueText": "M"},
	}})
	// orderName、orderValue 是同一 SKU 在订单详情中的规格。
	orderName, orderValue := orderSpecFromItemInfo(map[string]any{"skuInfo": map[string]any{"skuText": "颜色：红色；尺码：M"}})
	if !orderspec.Equal(sku.SpecName, sku.SpecValue, orderName, orderValue) {
		t.Fatalf("规格不匹配: 商品=%q/%q 订单=%q/%q", sku.SpecName, sku.SpecValue, orderName, orderValue)
	}
}
