package mtop

import (
	"errors"
	"reflect"
	"testing"
)

// TestBuildItemImagesPayload 验证只替换主图列表，并在平台返回错误身份或缺必要数据时拒绝编辑。
func TestBuildItemImagesPayload(t *testing.T) {
	// fields 提供全量编辑需要保留的原始商品快照。
	fields := map[string]any{
		"itemTextDTO":    map[string]any{"title": "示例目录", "desc": "示例说明"},
		"itemPriceDTO":   map[string]any{"price": "300"},
		"itemCatDTO":     map[string]any{"catId": "42"},
		"itemAddrDTO":    map[string]any{"divisionId": "110101"},
		"itemPostFeeDTO": map[string]any{"postFee": "0"},
		"quantity":       "7", "itemStatus": "0",
		"imageInfoDOList": []any{map[string]any{"url": "old"}},
	}
	// detail 是与路径商品 ID 一致的已解析平台快照。
	detail := &ItemEditDetail{ItemID: "item-1", raw: fields}
	// replacements 按顺序替换原图片列表，首张具有主图标识。
	replacements := []any{publishImagePayload(uploadedImage{URL: "new"}, true)}
	// payload 与 err 对应基于快照生成的待提交编辑数据。
	payload, err := buildItemImagesPayload(detail, "item-1", replacements)
	if err != nil {
		t.Fatal(err)
	}
	if payload["itemId"] != "item-1" || !reflect.DeepEqual(payload["imageInfoDOList"], replacements) {
		t.Fatal("商品标识或图片列表错误")
	}
	// field 是本次编辑应原样保留的平台字段，original 是原快照中的值。
	for field, original := range fields {
		if field != "imageInfoDOList" && !reflect.DeepEqual(payload[field], original) {
			t.Fatalf("商品字段 %s 被覆盖", field)
		}
	}
	if reflect.DeepEqual(fields["imageInfoDOList"], replacements) {
		t.Fatal("原始平台快照被修改")
	}
	if _, err = buildItemImagesPayload(detail, "other", replacements); !errors.Is(err, ErrItemEditDetailUnusable) {
		t.Fatalf("错误商品身份应当被拒绝: %v", err)
	}
	delete(fields, "itemPriceDTO")
	if _, err = buildItemImagesPayload(detail, "item-1", replacements); !errors.Is(err, ErrItemEditDetailUnusable) {
		t.Fatalf("缺失的价格快照应当使编辑停止: %v", err)
	}
}
