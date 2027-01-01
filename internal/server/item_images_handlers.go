package server

import (
	"context"
	"errors"
	"net/http"

	itemapp "xianyu-go/internal/application/items"
)

// ItemImagesPort 编排当前用户的商品换图操作。
type ItemImagesPort interface {
	// ReplaceImages 将有序图片上传到指定账号的原商品。
	ReplaceImages(ctx context.Context, userID int64, cookieID, itemID string, images []itemapp.Image) error
}

// replaceItemImages 通过 multipart 接收整组图片，确认账号归属后才调用平台换图服务。
func (s *Server) replaceItemImages(w http.ResponseWriter, r *http.Request) {
	// cookieID、itemID 与 userID 是已检查的请求范围，ok 为假时已返回错误。
	cookieID, itemID, userID, ok := s.itemEditIdentity(w, r)
	if !ok || !parseMultipartRequest(w, r, maxItemPublishBytes, maxOrderImportBytes, "商品图片总大小不能超过 96 MiB") {
		return
	}
	// 请求结束时清理 multipart 暂存文件，回收失败由 HTTP 请求生命周期兜底。
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	// images 按表单中的顺序排列，readErr 表示图片数量、格式或内容超出本地限制。
	images, readErr := readPublishImages(r, itemapp.MaxItemImages)
	if readErr != nil {
		writeErr(w, http.StatusBadRequest, readErr.Error())
		return
	}
	setNoStore(w)
	// editErr 表示平台换图失败，或平台成功后本地会话写回失败。
	editErr := s.applicationServiceSet().itemImages.ReplaceImages(r.Context(), userID, cookieID, itemID, images)
	switch {
	case editErr == nil:
		writeJSON(w, http.StatusOK, operationResponse{Success: true})
	case errors.Is(editErr, itemapp.ErrStockSessionPersistence):
		logInternalFailure(r.Context(), http.StatusBadGateway, editErr)
		writeErrCode(w, http.StatusBadGateway, "platform_images_updated_cookie_persist_failed", "闲鱼已更新商品图片，但保存账号会话失败", "")
	case errors.Is(editErr, itemapp.ErrStockEditUnsupported):
		writeErrCode(w, http.StatusUnprocessableEntity, "item_edit_unsupported", "该商品类目暂不支持网页端编辑，请在闲鱼 App 修改图片", "")
	case errors.Is(editErr, itemapp.ErrStockInvalidInput):
		writeErr(w, http.StatusBadRequest, "商品图片参数无效")
	default:
		writeItemEditError(w, r, editErr, "当前平台客户端不支持商品换图", "闲鱼未确认商品换图结果，请先在闲鱼查看原商品")
	}
}
