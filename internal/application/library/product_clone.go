package library

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ProductCloneSnapshot 是已通过源商品归属校验的可复制内容；图片地址尚未进入资源库。
type ProductCloneSnapshot struct {
	// Template 是不含源商品身份、不启用自动化的模板草稿。
	Template Template
	// ImageURLs、SpecImageURLs 按原顺序保存主图及规格图的出站下载地址。
	ImageURLs, SpecImageURLs []string
}

// ProductCloneSource 负责校验源商品归属并只读取得一次完整平台详情。
type ProductCloneSource interface {
	// ReadCloneSource 以 userID 的 accountID 读取 itemID；最多一次业务请求，失败不重试，不修改源商品。
	ReadCloneSource(ctx context.Context, userID int64, accountID, itemID string) (ProductCloneSnapshot, error)
}

// ProductCloneService 负责把已有商品复制到本地资源库；没有发布端口，不能意外触发商品发布。
type ProductCloneService struct {
	// source 负责归属和平台内容读取，不向本服务返回任何凭证。
	source ProductCloneSource
	// fetcher 按既有出站目标策略获取图片。
	fetcher RemoteImageFetcher
	// images、templates 复用图片嗅探去重、归属校验和模板持久化。
	images *ImageService
	// templates 是唯一模板写入能力。
	templates *TemplateService
}

// NewProductCloneService 校验必需依赖，返回无后台状态的克隆服务；取消由调用方 Context 控制。
func NewProductCloneService(source ProductCloneSource, fetcher RemoteImageFetcher, images *ImageService, templates *TemplateService) (*ProductCloneService, error) {
	if source == nil || fetcher == nil || images == nil || templates == nil {
		return nil, errors.New("商品克隆服务缺少必需依赖")
	}
	return &ProductCloneService{source: source, fetcher: fetcher, images: images, templates: templates}, nil
}

// CloneProduct 复制 userID 拥有的 accountID/itemID 到资源库，name 为空时沿用商品标题；只创建本地模板，不复制自动化启用状态。
// 图片下载上限为九张主图和二十张规格图，顺序执行且任一失败立即停止；没有 MTOP 循环或自动重放。
func (service *ProductCloneService) CloneProduct(ctx context.Context, userID int64, accountID, itemID, name string) (Template, error) {
	if userID <= 0 || strings.TrimSpace(accountID) == "" || strings.TrimSpace(itemID) == "" {
		return Template{}, invalid("请选择源账号和商品")
	}
	if utf8.RuneCountInString(strings.TrimSpace(name)) > maxTemplateNameRunes {
		return Template{}, invalid("模板名称不能超过 100 个字符")
	}
	// ctx、cancel 为详情与所有图片共用九十秒预算，必须在服务器两分钟写超时前停止；原请求取消同时生效。
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// snapshot、sourceErr 是已经校验归属的内容快照，失败时不下载任何图片。
	snapshot, sourceErr := service.source.ReadCloneSource(ctx, userID, strings.TrimSpace(accountID), strings.TrimSpace(itemID))
	if sourceErr != nil {
		return Template{}, sourceErr
	}
	if len(snapshot.ImageURLs) == 0 || len(snapshot.ImageURLs) > 9 || len(snapshot.SpecImageURLs) > 20 {
		return Template{}, invalid("源商品图片数量不符合模板限制")
	}
	// template 是新建模板，不沿用源商品或已有模板主键。
	template := snapshot.Template
	template.ID, template.UserID = 0, userID
	template.Name = strings.TrimSpace(name)
	if template.Name == "" {
		template.Name = template.Title
	}
	if utf8.RuneCountInString(template.Name) > maxTemplateNameRunes {
		return Template{}, invalid("请填写不超过 100 字的模板名称")
	}
	template.ImageIDs = nil
	if template.Specs != nil {
		// specs 是独立规格容器，避免给源快照共享的指针追加图片 ID。
		specs := *template.Specs
		specs.SpecImageIDs = nil
		template.Specs = &specs
	}
	// index、rawURL 是有上限的当前图片顺序及下载目标，不得在错误或日志中暴露完整地址。
	for index, rawURL := range append(append([]string{}, snapshot.ImageURLs...), snapshot.SpecImageURLs...) {
		if ctx.Err() != nil {
			return Template{}, ctx.Err()
		}
		// data、downloadErr 是经受限下载器得到的图片字节和安全错误。
		data, downloadErr := service.fetcher.Fetch(ctx, rawURL)
		if downloadErr != nil {
			if ctx.Err() != nil {
				return Template{}, ctx.Err()
			}
			return Template{}, invalid(fmt.Sprintf("第 %d 张图片下载失败", index+1))
		}
		// results、uploadErr 每次只处理一张图片，内存有界；失败保留已入库图片但不创建模板，不删除去重命中的旧图片。
		results, uploadErr := service.images.UploadImages(ctx, userID, []ImageUpload{{Filename: fmt.Sprintf("product-%d", index+1), Data: data}})
		if uploadErr != nil {
			return Template{}, uploadErr
		}
		if results[0].Error != "" {
			return Template{}, invalid(fmt.Sprintf("第 %d 张图片无法入库", index+1))
		}
		if index < len(snapshot.ImageURLs) {
			if !slices.Contains(template.ImageIDs, results[0].Image.ID) {
				template.ImageIDs = append(template.ImageIDs, results[0].Image.ID)
			}
		} else {
			template.Specs.SpecImageIDs = append(template.Specs.SpecImageIDs, results[0].Image.ID)
		}
	}
	return service.templates.CreateTemplate(ctx, template)
}
