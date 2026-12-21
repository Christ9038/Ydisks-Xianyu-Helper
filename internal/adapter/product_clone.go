package adapter

import (
	"context"
	"errors"
	"time"

	itemapp "xianyu-go/internal/application/items"
	libraryapp "xianyu-go/internal/application/library"
	"xianyu-go/internal/db"
	"xianyu-go/internal/logsafe"
	"xianyu-go/internal/xianyu/mtop"
)

// ReadCloneSource 先以非敏感属主及本地商品核对身份，再通过既有凭证快照流程最多读取一次编辑详情。
// userID 是认证用户，accountID/itemID 是源身份；不调用编辑或发布接口，风控和会话失败不循环重试。
func (port *ItemPublishPort) ReadCloneSource(ctx context.Context, userID int64, accountID, itemID string) (libraryapp.ProductCloneSnapshot, error) {
	// ownerID、ownerErr 只查询非敏感归属，禁止为权限判断解密账号凭证。
	ownerID, ownerErr := port.store.Cookies.GetOwnerID(ctx, accountID)
	if errors.Is(ownerErr, db.ErrNotFound) || ownerErr == nil && ownerID != userID {
		return libraryapp.ProductCloneSnapshot{}, libraryapp.ErrCloneSourceNotFound
	}
	if ownerErr != nil {
		return libraryapp.ProductCloneSnapshot{}, ownerErr
	}
	// itemErr 确认源商品属于已授权账号且没有被本地删除；仓储的成功契约保证商品存在。
	_, itemErr := port.store.Items.Get(ctx, accountID, itemID)
	if errors.Is(itemErr, db.ErrNotFound) {
		return libraryapp.ProductCloneSnapshot{}, libraryapp.ErrCloneSourceNotFound
	}
	if itemErr != nil {
		return libraryapp.ProductCloneSnapshot{}, itemErr
	}
	// snapshot 是唯一对应用层输出的白名单内容，不携带平台原始 JSON 和 Cookie。
	var snapshot libraryapp.ProductCloneSnapshot
	// platformFailed 仅由同步回调记录读取阶段，避免把归属、凭证或数据库故障误报为上游 502。
	platformFailed := false
	// persistErr、callErr 是凭证写回和只读请求结果；凭证被并发替换时不创建可误重试的模板，其他写回失败只记录日志。
	persistErr, callErr := port.runStockCall(ctx, userID, accountID, 30*time.Second /* callCtx、client、cookies 仅在已通过归属核对的单次平台读取内存在，禁止记录 cookies。 */, func(callCtx context.Context, client mtop.ItemStockClient, cookies string) (string, error) {
		// detail、detailErr 是单次编辑详情查询结果。
		detail, detailErr := client.FetchItemEditDetail(callCtx, cookies, itemID)
		if detailErr != nil {
			platformFailed = true
			return "", detailErr
		}
		if detail == nil || detail.ItemID != itemID {
			return "", libraryapp.ErrCloneSourceNotFound
		}
		// content、contentErr 是协议层白名单字段和完整规格的解析结果。
		content, contentErr := detail.CloneContent()
		if errors.Is(contentErr, mtop.ErrItemCloneOutOfStock) {
			return detail.UpdatedCookies, &libraryapp.ValidationError{Message: "源商品库存为 0，无法存为模板，请先补充库存后重试"}
		}
		if contentErr != nil {
			return detail.UpdatedCookies, &libraryapp.ValidationError{Message: "源商品详情缺少可复用内容或规格，请核对商品后重试"}
		}
		snapshot = cloneSnapshot(content)
		return detail.UpdatedCookies, nil
	})
	if callErr != nil {
		if platformFailed {
			return libraryapp.ProductCloneSnapshot{}, &libraryapp.CloneSourceReadError{Cause: callErr}
		}
		return libraryapp.ProductCloneSnapshot{}, callErr
	}
	if errors.Is(persistErr, itemapp.ErrStockCredentialChanged) {
		// 读取期间账号凭证已被替换，旧快照的内容不能交给模板创建，必须让用户重试。
		return libraryapp.ProductCloneSnapshot{}, persistErr
	}
	if persistErr != nil {
		// 其他回写失败时内容已成功读取，只记录；与库存读取一致，不让用户为同一内容重复请求平台。
		if port.logger != nil {
			port.logger.WarnContext(ctx, "读取商品克隆内容后保存账号会话失败", "account", logsafe.ID(accountID), "error", logsafe.Error(persistErr))
		}
	}
	return snapshot, nil
}

// cloneSnapshot 把平台可复制内容转换为独立模板草稿；不复制自动化、账号、商品或 SKU 身份。
func cloneSnapshot(content mtop.ItemCloneContent) libraryapp.ProductCloneSnapshot {
	// snapshot 持有即将入库的内容和图片下载地址。
	snapshot := libraryapp.ProductCloneSnapshot{Template: libraryapp.Template{Title: content.Title, Description: content.Description,
		PriceCents: content.PriceCents, OriginalPriceCents: content.OriginalPriceCents, Quantity: content.Quantity,
		PostageMode: content.PostageMode, PostageCents: content.PostageCents,
		Category: itemapp.BatchPreviewCategory{CatID: content.Category.CatID, CatName: content.Category.CatName, ChannelCatID: content.Category.ChannelCatID, TBCatID: content.Category.TBCatID}},
		ImageURLs: content.Images, SpecImageURLs: content.SpecImages}
	if len(content.Specs) > 0 {
		snapshot.Template.Specs = &libraryapp.TemplateSpecs{}
		// spec 是当前规格维度，值按平台原顺序保留。
		for _, spec := range content.Specs {
			// converted 是发布应用层的独立规格维度。
			converted := itemapp.PublishSpec{PropertyName: spec.PropertyName, SupportImage: spec.SupportImage}
			// value 是当前规格值及其图片索引。
			for _, value := range spec.Values {
				converted.Values = append(converted.Values, itemapp.PublishSpecValue{Value: value.Value, ImageIndex: value.ImageIndex})
			}
			snapshot.Template.Specs.Specs = append(snapshot.Template.Specs.Specs, converted)
		}
		// sku 是当前完整规格组合，不复制平台 skuId。
		for _, sku := range content.SKUs {
			// converted 是只有价格、库存和完整规格组合的新模板 SKU。
			converted := itemapp.PublishSKU{PriceCents: sku.PriceCents, Quantity: sku.Quantity}
			// property 是当前组合中的一个规格项。
			for _, property := range sku.PropertyList {
				converted.PropertyList = append(converted.PropertyList, itemapp.PublishSKUProperty{PropertyText: property.PropertyText, ValueText: property.ValueText})
			}
			snapshot.Template.Specs.SKUs = append(snapshot.Template.Specs.SKUs, converted)
		}
	}
	return snapshot
}
