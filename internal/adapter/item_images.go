package adapter

import (
	"context"
	"errors"
	"time"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/xianyu/mtop"
)

// itemImagesClient 是平台客户端提供的商品图片编辑能力。
type itemImagesClient interface {
	// EditItemImages 以目标商品的最新快照为底替换图片，并返回仅供会话写回的凭证。
	EditItemImages(ctx context.Context, cookies, itemID string, images []mtop.PublishImage) (string, error)
}

// ReplaceImages 复用商品编辑的账号归属检查及会话版本检查。
func (p *ItemPublishPort) ReplaceImages(ctx context.Context, userID int64, cookieID, itemID string, images []itemapp.Image) error {
	// uploads 保留调用方提供的图片顺序。
	uploads := make([]mtop.PublishImage, len(images))
	// index 是上传位置，image 是应用层传来的图片数据。
	for index, image := range images {
		uploads[index] = mtop.PublishImage{Filename: image.Filename, ContentType: image.ContentType, Data: image.Data}
	}
	// persistErr 与 callErr 分别表示平台成功后的会话写回错误及平台调用错误。
	persistErr, callErr := p.runItemEditCall(ctx, userID, cookieID, 3*time.Minute, itemapp.ErrStockCredentialChanged,
		// callCtx 持有本次调用的凭证作用域，client 是平台连接，cookies 仅用于平台会话。
		func(callCtx context.Context, client mtop.Client, cookies string) (string, error) {
			// editor 是可用的图片编辑客户端，supported 决定是否能发起平台请求。
			editor, supported := client.(itemImagesClient)
			if !supported {
				return "", itemapp.ErrStockUnsupported
			}
			return editor.EditItemImages(callCtx, cookies, itemID, uploads)
		}, mapStockError)
	if callErr != nil {
		return callErr
	}
	if persistErr != nil {
		return errors.Join(itemapp.ErrStockSessionPersistence, persistErr)
	}
	return nil
}
