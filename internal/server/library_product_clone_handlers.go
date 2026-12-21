package server

import (
	"context"
	"errors"
	"net/http"

	itemapp "xianyu-go/internal/application/items"
	libraryapp "xianyu-go/internal/application/library"
	"xianyu-go/internal/auth"
)

// libraryProductCloneRequest 是商品克隆的具名输入，不接受目标用户或发布参数。
type libraryProductCloneRequest struct {
	// AccountID 是源商品所属账号。
	AccountID string `json:"account_id"`
	// ItemID 只标识源商品，不沿用到模板或未来发布的商品。
	ItemID string `json:"item_id"`
	// Name 是可选资源库名称，留空使用源标题。
	Name string `json:"name"`
}

// cloneLibraryProduct 以 r 的认证用户解析源身份，向 w 返回本地模板；只允许登录会话，不开放访问令牌。
func (s *Server) cloneLibraryProduct(w http.ResponseWriter, r *http.Request) {
	// userID、ok 是认证上下文中的属主，不从请求体读取。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	if auth.APIKeyFromContext(r.Context()) != nil {
		writeErrRequest(w, r, http.StatusForbidden, "商品克隆仅支持登录会话")
		return
	}
	// input 是外部请求边界的具名输入。
	var input libraryProductCloneRequest
	// decodeErr 保存请求格式错误，不把底层正文暴露给用户。
	if decodeErr := decodeJSON(r, &input); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// template、cloneErr 是本地模板创建结果；平台源商品不会被写入。
	template, cloneErr := s.libraryApplication().CloneProduct(r.Context(), userID, input.AccountID, input.ItemID, input.Name)
	if cloneErr != nil {
		// upstream 保存平台读取阶段的类型化错误，本地数据库错误仍走内部故障处理。
		var upstream *libraryapp.CloneSourceReadError
		switch {
		case errors.Is(cloneErr, itemapp.ErrStockCredentialChanged):
			writeErrRequest(w, r, http.StatusConflict, "账号凭证已变化，请刷新账号后重试")
		case errors.Is(cloneErr, itemapp.ErrStockRiskVerification):
			// 仅记录稳定错误分类，不能把平台响应原文或凭证带入日志。
			writeInternalErrRequest(w, r, http.StatusBadGateway, "闲鱼要求安全验证，请先完成验证后重试", itemapp.ErrStockRiskVerification)
		case errors.Is(cloneErr, itemapp.ErrStockSessionExpired):
			writeInternalErrRequest(w, r, http.StatusBadGateway, "源账号登录已失效，请重新登录", itemapp.ErrStockSessionExpired)
		case errors.Is(cloneErr, itemapp.ErrStockUnsupported), errors.Is(cloneErr, itemapp.ErrStockEditUnsupported):
			writeErrRequest(w, r, http.StatusUnprocessableEntity, "该商品暂不支持读取完整详情")
		case errors.Is(cloneErr, context.DeadlineExceeded):
			writeInternalErrRequest(w, r, http.StatusGatewayTimeout, "商品克隆已超时，请检查详情和图片后重试", context.DeadlineExceeded)
		case errors.Is(cloneErr, context.Canceled):
			writeErrRequest(w, r, http.StatusRequestTimeout, "商品克隆已取消")
		case errors.As(cloneErr, &upstream):
			// upstream.Error 固定为脱敏摘要，不展开其外部 Cause。
			writeInternalErrRequest(w, r, http.StatusBadGateway, "闲鱼商品详情读取失败，请稍后重试", upstream)
		default:
			writeLibraryError(w, r, cloneErr, "创建商品模板失败")
		}
		return
	}
	writeJSON(w, http.StatusCreated, newLibraryTemplateResponse(template))
}
