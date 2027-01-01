package items

import (
	"context"
	"errors"
	"strings"
)

// MaxItemImages 是发布及更换商品图片支持的最大张数。
const MaxItemImages = 9

// ItemImagesPort 在已归属用户的账号下覆写平台商品图片。
type ItemImagesPort interface {
	// ReplaceImages 使用有序图片列表替换指定账号商品的整组图片。
	ReplaceImages(ctx context.Context, userID int64, cookieID, itemID string, images []Image) error
}

// ItemImagesService 验证更换图片请求，再交给平台端口执行。
type ItemImagesService struct {
	// port 管理凭证快照、平台 I/O 和响应会话写回。
	port ItemImagesPort
}

// NewItemImagesService 创建更换商品图片服务，缺少平台端口时拒绝启动。
func NewItemImagesService(port ItemImagesPort) (*ItemImagesService, error) {
	if port == nil {
		return nil, errors.New("商品图片编辑端口不能为空")
	}
	return &ItemImagesService{port: port}, nil
}

// ReplaceImages 校验调用身份、商品标识及图片张数，并报告平台或会话写回失败。
func (service *ItemImagesService) ReplaceImages(ctx context.Context, userID int64, cookieID, itemID string, images []Image) error {
	// cookie 与 item 是去除空白后的账号和平台商品标识。
	cookie, item := strings.TrimSpace(cookieID), strings.TrimSpace(itemID)
	if userID <= 0 || cookie == "" || item == "" || len(images) < 1 || len(images) > MaxItemImages {
		return ErrStockInvalidInput
	}
	return service.port.ReplaceImages(ctx, userID, cookie, item, images)
}
