package mtop

import (
	"errors"
	"strconv"
	"strings"
)

// ErrItemCloneOutOfStock 表示源商品库存为零，无法生成库存大于零的资源库模板。
var ErrItemCloneOutOfStock = errors.New("源商品库存为 0")

// ItemCloneContent 是编辑详情中允许复制的商品内容，不包含源商品身份、交易信息或凭证。
type ItemCloneContent struct {
	// Title、Description 是商品标题与描述。
	Title, Description string
	// PriceCents、OriginalPriceCents、PostageCents 使用整数分。
	PriceCents, OriginalPriceCents, PostageCents int64
	// Quantity 是源商品库存；不会为缺失数据编造默认值。
	Quantity int
	// PostageMode 沿用发布支持的 free、distance、fixed、none。
	PostageMode string
	// Category 保留发布支持的类目字段，不复制源商品的其他平台元数据。
	Category PublishCategory
	// Images、SpecImages 是需要经出站策略下载的主图与规格图地址。
	Images, SpecImages []string
	// Specs、SKUs 沿用既有发布结构，丢弃平台 SKU 身份。
	Specs []PublishSpec
	// SKUs 保存完整组合及其价格库存。
	SKUs []PublishSKU
}

// CloneContent 从已解析编辑详情提取发布支持的字段；不修改原始响应，不返回任何更新 Cookie。
func (detail *ItemEditDetail) CloneContent() (ItemCloneContent, error) {
	// text、price、postage 分别是平台文本、价格和邮费对象。
	text := mapFromAny(detail.raw["itemTextDTO"])
	// price 保存以分为单位的价格字段。
	price := mapFromAny(detail.raw["itemPriceDTO"])
	// postage 保存平台邮费模式，不假定缺失字段表示包邮。
	postage := mapFromAny(detail.raw["itemPostFeeDTO"])
	// content 是独立复制的非敏感商品快照。
	content := ItemCloneContent{Title: mtopString(text["title"]), Description: mtopString(text["desc"]), Quantity: detail.Quantity}
	// priceErr 验证整数分；多规格允许平台省略顶层价格，最终由完整 SKU 推导。
	var priceErr error
	content.PriceCents, priceErr = cloneCents(price["priceInCent"], detail.MultiSpec)
	if priceErr != nil {
		return ItemCloneContent{}, priceErr
	}
	content.OriginalPriceCents, priceErr = cloneCents(price["origPriceInCent"], true)
	if priceErr != nil {
		return ItemCloneContent{}, priceErr
	}
	// category 是源商品可复用的类目对象。
	category := mapFromAny(detail.raw["itemCatDTO"])
	content.Category = PublishCategory{CatID: mtopString(category["catId"]), CatName: mtopString(category["catName"]), ChannelCatID: mtopString(category["channelCatId"]), TBCatID: mtopString(category["tbCatId"])}
	switch {
	case postage["canFreeShipping"] == true || mtopString(postage["canFreeShipping"]) == "true":
		content.PostageMode = "free"
	case mtopString(postage["templateId"]) == "-100":
		content.PostageMode = "distance"
	case postage["postPriceInCent"] != nil:
		content.PostageMode = "fixed"
		content.PostageCents, priceErr = cloneCents(postage["postPriceInCent"], false)
		if priceErr != nil {
			return ItemCloneContent{}, priceErr
		}
	case mtopString(postage["templateId"]) == "0" && (postage["canFreeShipping"] == false || mtopString(postage["canFreeShipping"]) == "false") && (postage["supportFreight"] == false || mtopString(postage["supportFreight"]) == "false"):
		content.PostageMode = "none"
	default:
		return ItemCloneContent{}, ErrItemEditDetailUnusable
	}
	// images 是编辑详情中的有序主图列表。
	images, _ := detail.raw["imageInfoDOList"].([]any)
	// image 是当前主图元数据，只提取地址，不复制平台图片 ID。
	for _, image := range images {
		// imageURL 是当前主图地址；缺少地址说明详情损坏，必须在下载任何图片前整体拒绝。
		imageURL := mtopString(mapFromAny(image)["url"])
		if imageURL == "" {
			return ItemCloneContent{}, ErrItemEditDetailUnusable
		}
		content.Images = append(content.Images, imageURL)
	}
	// rows 是完整平台规格行；解析时已经核对库存和规格身份。
	rows, _ := detail.raw["itemSkuList"].([]any)
	// properties 是规格维度；平台省略时复用既有库存编辑的还原能力。
	properties, _ := detail.raw["itemProperties"].([]any)
	if detail.MultiSpec && len(properties) == 0 {
		properties = rebuildItemProperties(rows)
	}
	// propertyImages 是平台在缺少嵌套图片时单独返回的规格值图片映射。
	propertyImages, _ := detail.raw["propertyImageList"].([]any)
	// property 是当前规格维度及其值列表。
	for _, property := range properties {
		// fields、spec 保存平台维度与独立发布维度。
		fields := mapFromAny(property)
		// spec 不保留任何平台规格或商品身份。
		spec := PublishSpec{PropertyName: mtopString(fields["propertyName"])}
		// values 是该维度的有序规格值。
		values, _ := fields["propertyValues"].([]any)
		// value 是当前规格值及其可选图片。
		for _, value := range values {
			// valueFields 是当前规格值的协议对象。
			valueFields := mapFromAny(value)
			// entry 只保留展示值，默认不绑定规格图片。
			entry := PublishSpecValue{Value: mtopString(valueFields["propertyValue"]), ImageIndex: -1}
			// imageURL 是该规格值可复用的图片地址。
			imageURL := mtopString(mapFromAny(valueFields["propertyValueImg"])["url"])
			// rawImage 是平台显式返回的嵌套规格图；类型错误时不能静默丢图再复制商品，
			// 空对象或空地址视为未提供，继续回退到 propertyImageList。
			if rawImage := valueFields["propertyValueImg"]; rawImage != nil {
				// imageObject、valid 验证外部图对象符合现有发布协议；仅完全空的对象视为未提供，
				// 带 url 键但地址为空或类型错误的对象仍是损坏数据，必须拒绝。
				if imageObject, valid := rawImage.(map[string]any); !valid || (len(imageObject) > 0 && mtopString(imageObject["url"]) == "") {
					return ItemCloneContent{}, ErrItemEditDetailUnusable
				}
			}
			if imageURL == "" {
				// image 是平台单独返回的一个规格图映射，仅完整名称和值匹配时使用。
				for _, image := range propertyImages {
					// imageFields、pair 分别保存图片对象和对应完整规格项。
					imageFields := mapFromAny(image)
					// pair 保存图片绑定的规格名和值，不使用部分值猜测图片归属。
					pair := mapFromAny(imageFields["property"])
					if mtopString(pair["propertyText"]) == spec.PropertyName && mtopString(pair["valueText"]) == entry.Value {
						imageURL = mtopString(imageFields["url"])
						break
					}
				}
			}
			if imageURL != "" {
				entry.ImageIndex = len(content.SpecImages)
				content.SpecImages = append(content.SpecImages, imageURL)
				spec.SupportImage = true
			}
			spec.Values = append(spec.Values, entry)
		}
		content.Specs = append(content.Specs, spec)
	}
	// 没有规格维度时平台可能附带默认 SKU 行；它不是规格组合，忽略以免单规格模板被误判为带 SKU。
	if len(content.Specs) == 0 {
		// 解析器只要存在 itemSkuList 行就会置 MultiSpec，因此不能用该标志区分：
		// 仅当某一行带有实际规格组合（propertyList 非空）却没有规格维度时，才无法还原组合，
		// 丢弃它们会静默变成错误的单规格模板，必须拒绝；全是无规格的默认行则可以安全忽略。
		// row 是待检查的平台规格行。
		for _, row := range rows {
			// rowProperties 是该行携带的规格组合项。
			rowProperties, _ := mapFromAny(row)["propertyList"].([]any)
			if len(rowProperties) > 0 {
				return ItemCloneContent{}, ErrItemEditDetailUnusable
			}
		}
		rows = nil
	}
	// row 是一个 SKU 组合，必须复制完整 propertyList，不能按展示标签猜测规格。
	for _, row := range rows {
		// fields 是当前 SKU 的平台对象。
		fields := mapFromAny(row)
		// sku 保存价格、库存和完整规格，明确不复制 skuId。
		sku := PublishSKU{Quantity: mtopInt(fields["quantity"])}
		sku.PriceCents, priceErr = cloneCents(fields["priceInCent"], false)
		if priceErr != nil {
			return ItemCloneContent{}, priceErr
		}
		// combinations 保存此 SKU 的所有规格项。
		combinations, _ := fields["propertyList"].([]any)
		// combination 是当前规格名和值。
		for _, combination := range combinations {
			// pair 是当前平台规格组合项。
			pair := mapFromAny(combination)
			sku.PropertyList = append(sku.PropertyList, PublishSKUProperty{PropertyText: mtopString(pair["propertyText"]), ValueText: mtopString(pair["valueText"])})
		}
		content.SKUs = append(content.SKUs, sku)
	}
	if strings.TrimSpace(content.Title) == "" || len(content.Images) == 0 || len(content.Images) > 9 || len(content.SpecImages) > 20 {
		return ItemCloneContent{}, ErrItemEditDetailUnusable
	}
	if len(content.Specs) == 0 && content.PriceCents <= 0 {
		return ItemCloneContent{}, ErrItemEditDetailUnusable
	}
	// totalQuantity 是单规格库存或全部 SKU 库存之和；资源库模板要求库存大于零，已售罄商品给出明确原因。
	totalQuantity := content.Quantity
	if len(content.Specs) > 0 {
		totalQuantity = 0
		// sku 是当前规格组合，累加其库存。
		for _, sku := range content.SKUs {
			totalQuantity += sku.Quantity
		}
	}
	if totalQuantity <= 0 {
		return ItemCloneContent{}, ErrItemCloneOutOfStock
	}
	// err 验证完整笛卡尔积、价格库存与图片索引，防止复制出不能复用的半套规格。
	if err := validatePublishSKUs(content.Specs, content.SKUs, len(content.SpecImages)); err != nil {
		return ItemCloneContent{}, err
	}
	return content, nil
}

// cloneCents 将平台原始 value 严格解析为非负整数分；optional 仅允许未提供字段，不把非法值变成零价。
func cloneCents(value any, optional bool) (int64, error) {
	if value == nil && optional {
		return 0, nil
	}
	// cents、parseErr 保留整数分结果和严格格式检查，不回传包含原值的底层错误。
	cents, parseErr := strconv.ParseInt(strings.TrimSpace(mtopString(value)), 10, 64)
	if parseErr != nil || cents < 0 {
		return 0, ErrItemEditDetailUnusable
	}
	return cents, nil
}
