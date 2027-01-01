package mtop

import (
	"context"
	"strings"
)

// EditItemImages 用后台节流顺序上传最多 9 张图片，再读取最新商品快照并提交一次全量编辑。
// 任一步失败立即结束，不重放商品编辑。返回的 Cookie 只供调用方更新账号会话。
func (c *ClientImpl) EditItemImages(ctx context.Context, cookiesStr, itemID string, images []PublishImage) (string, error) {
	itemID = strings.TrimSpace(itemID)
	if itemID == "" || len(images) < 1 || len(images) > 9 {
		return "", ErrItemStockInvalid
	}
	ctx = WithBackgroundPacing(ctx)
	// replacements 按提交顺序保存闲鱼上传后的图片对象，首图是主图。
	replacements := make([]any, 0, len(images))
	// index 指定主图位置，image 是本轮上传的图片。
	for index, image := range images {
		// uploaded 是新图的平台地址和尺寸，updated 是下次请求需使用的会话，uploadErr 会中止流程。
		uploaded, updated, uploadErr := c.uploadPublishImage(ctx, cookiesStr, image)
		if uploadErr != nil {
			return "", uploadErr
		}
		cookiesStr = updated
		replacements = append(replacements, publishImagePayload(uploaded, index == 0))
	}
	// detail 是编辑前读取的最新平台快照，fetchErr 表示无法安全回填现有商品字段。
	detail, fetchErr := c.FetchItemEditDetail(ctx, cookiesStr, itemID)
	if fetchErr != nil {
		return "", fetchErr
	}
	// payload 保留现有商品字段，buildErr 表示快照的身份、图片或必要商品信息缺失。
	payload, buildErr := buildItemImagesPayload(detail, itemID, replacements)
	if buildErr != nil {
		return "", buildErr
	}
	// updated 与 editErr 分别是编辑后会话及单次提交结果。
	_, _, updated, editErr := c.submitItemEdit(ctx, cookiesStr, detail, itemID, payload)
	if updated == "" {
		updated = cookiesStr
	}
	return updated, editErr
}

// buildItemImagesPayload 校验快照身份和全量编辑所需字段，随后只替换图片列表。
func buildItemImagesPayload(detail *ItemEditDetail, itemID string, replacements []any) (map[string]any, error) {
	if detail.ItemID != itemID {
		return nil, ErrItemEditDetailUnusable
	}
	// field 是全量编辑必须保留的商品信息字段。
	for _, field := range []string{"itemTextDTO", "itemPriceDTO", "itemCatDTO", "itemAddrDTO", "itemPostFeeDTO"} {
		if len(mapFromAny(detail.raw[field])) == 0 {
			return nil, ErrItemEditDetailUnusable
		}
	}
	// payload 是原快照的深拷贝，cloneErr 表示平台快照无法安全序列化。
	payload, cloneErr := cloneItemEditPayload(detail, itemID)
	if cloneErr != nil {
		return nil, cloneErr
	}
	payload["imageInfoDOList"] = replacements
	return payload, nil
}
