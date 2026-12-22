package mtop

import (
	"encoding/json"
	"errors"
	"testing"
)

// cloneReviewResult 用真实解析器处理单规格夹具叠加 patch 后的详情并返回克隆结果；patch 中的 null 表示删除字段。
func cloneReviewResult(t *testing.T, patch string) (ItemCloneContent, error) {
	t.Helper()
	// raw、overrides 分别是合法夹具与当前场景的覆盖字段。
	var raw, overrides map[string]any
	// err 是夹具解析错误。
	if err := errors.Join(json.Unmarshal([]byte(itemEditSingleDetail), &raw), json.Unmarshal([]byte(patch), &overrides)); err != nil {
		t.Fatal(err)
	}
	// key、value 是待覆盖的顶层字段及取值。
	for key, value := range overrides {
		if value == nil {
			delete(raw, key)
			continue
		}
		raw[key] = value
	}
	// detail、parseErr 是真实解析结果。
	detail, parseErr := parseItemEditDetail(map[string]any{"data": raw})
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	return detail.CloneContent()
}

// TestCloneContentDefaultSKUPriceFallback 验证顶层价格缺失时采用默认行价格，已有顶层价格时保持不变。
func TestCloneContentDefaultSKUPriceFallback(t *testing.T) {
	// rows 是唯一默认行；propertyList 缺失与空数组等价。
	for _, rows := range []string{`[{"skuId":"1","priceInCent":"100","quantity":"3","propertyList":[]}]`, `[{"skuId":"1","priceInCent":"100","quantity":3}]`} {
		// content、err 是顶层价格缺失时的结果。
		content, err := cloneReviewResult(t, `{"itemPriceDTO":{},"itemSkuList":`+rows+`}`)
		if err != nil || content.PriceCents != 100 || content.Quantity != 3 || len(content.SKUs) != 0 {
			t.Fatalf("默认行价格未回填: %+v err=%v", content, err)
		}
		// kept、keptErr 是保留顶层价格时的结果。
		kept, keptErr := cloneReviewResult(t, `{"itemSkuList":`+rows+`}`)
		if keptErr != nil || kept.PriceCents != 12000 {
			t.Fatalf("顶层价格被改写: %+v err=%v", kept, keptErr)
		}
	}
}

// TestCloneContentRejectsAmbiguousRows 验证多条无规格行、损坏字段和不完整规格按详情不可用处理，而不是合并、丢图或误报售罄。
func TestCloneContentRejectsAmbiguousRows(t *testing.T) {
	// name、patch 是场景名称及覆盖字段。
	for name, patch := range map[string]string{
		"多条默认行":    `{"itemSkuList":[{"skuId":"1","priceInCent":"1000","quantity":"2"},{"skuId":"2","priceInCent":"5000","quantity":"3"}]}`,
		"规格组合类型错误": `{"itemSkuList":[{"skuId":"1","priceInCent":"1000","quantity":"2","propertyList":"x"}]}`,
		"默认行缺库存":   `{"itemSkuList":[{"skuId":"1","priceInCent":"1000"}]}`,
		"默认行价格损坏":  `{"itemPriceDTO":{},"itemSkuList":[{"skuId":"1","priceInCent":"x","quantity":"2"}]}`,
		"默认行库存超限":  `{"itemSkuList":[{"skuId":"1","priceInCent":"1000","quantity":"99999999999"}]}`,
		"规格行库存损坏":  `{"itemSkuList":[{"skuId":"1","priceInCent":"1000","quantity":"x","propertyList":[{"propertyText":"颜色","valueText":"红"}]},{"skuId":"2","priceInCent":"1000","quantity":"0","propertyList":[{"propertyText":"颜色","valueText":"蓝"}]}]}`,
		"规格图地址为空":  `{"propertyImageList":[{"property":{"propertyText":"颜色","valueText":"红"},"url":""}],"itemSkuList":[{"skuId":"1","priceInCent":"1000","quantity":"1","propertyList":[{"propertyText":"颜色","valueText":"红"}]},{"skuId":"2","priceInCent":"1000","quantity":"1","propertyList":[{"propertyText":"颜色","valueText":"蓝"}]}]}`,
	} {
		// err 是当前场景的克隆错误。
		if _, err := cloneReviewResult(t, patch); !errors.Is(err, ErrItemEditDetailUnusable) {
			t.Errorf("%s 应判定详情不可用: %v", name, err)
		}
	}
	// missingRowsErr 是声明了规格维度但没有规格行的结果，不能误报售罄。
	if _, missingRowsErr := cloneReviewResult(t, `{"itemProperties":[{"propertyName":"颜色","propertyValues":[{"propertyValue":"红"},{"propertyValue":"蓝"}]}]}`); missingRowsErr == nil || errors.Is(missingRowsErr, ErrItemCloneOutOfStock) {
		t.Fatalf("缺规格行误报售罄: %v", missingRowsErr)
	}
	// soldOutErr 是结构完整且库存全为零的结果。
	if _, soldOutErr := cloneReviewResult(t, `{"itemSkuList":[{"skuId":"1","priceInCent":"1000","quantity":"0","propertyList":[{"propertyText":"颜色","valueText":"红"}]},{"skuId":"2","priceInCent":"1000","quantity":0,"propertyList":[{"propertyText":"颜色","valueText":"蓝"}]}]}`); !errors.Is(soldOutErr, ErrItemCloneOutOfStock) {
		t.Fatalf("真实售罄应保留原因: %v", soldOutErr)
	}
}
