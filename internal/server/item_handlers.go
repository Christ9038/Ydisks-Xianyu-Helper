package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	accountapp "xianyu-go/internal/application/account"
	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/auth"
)

// mountItemsReal 物品端点（真实实现）。
func (s *Server) mountItemsReal(r chi.Router) {
	r.Get("/items", s.listItems)
	r.Post("/items/get-all-from-account", s.syncItemsFromAccount)
	r.Post("/items/get-by-page", s.syncItemsPageFromAccount)
	r.Post("/items/publish", s.publishItem)
	r.Post("/items/publish-categories/recommend", s.recommendItemPublishCategory)
	r.Post("/items/publish-batches/preview", s.previewItemPublishBatch)
	r.Post("/items/publish-batches", s.startItemPublishBatch)
	r.Get("/items/publish-batches", s.listItemPublishBatches)
	r.Get("/items/publish-batches/{batch_id}", s.getItemPublishBatch)
	r.Delete("/items/publish-batches/{batch_id}", s.deleteItemPublishBatch)
	r.Post("/items/publish-batches/{batch_id}/cancel", s.cancelItemPublishBatch)
	r.Post("/items/publish-batches/{batch_id}/retry-failed", s.retryFailedItemPublishBatch)
	r.Get("/items/publish-batches/{batch_id}/result.csv", s.downloadItemPublishBatchResult)
	r.Get("/items/cookie/{cookie_id}", s.listItemsByCookie)
	r.Post("/items/{cookie_id}", s.createItem)
	r.Get("/items/{cookie_id}/{item_id}", s.getItem)
	r.Put("/items/{cookie_id}/{item_id}", s.updateItem)
	r.Delete("/items/{cookie_id}/{item_id}", s.deleteItem)
	r.Put("/items/{cookie_id}/{item_id}/multi-spec", s.setItemMultiSpec)
	r.Put("/items/{cookie_id}/{item_id}/multi-quantity-delivery", s.setItemMultiQuantity)
}

// parsePublishPostage 解析单品发布的邮费模式与邮费（分）；省略模式按包邮。
// 未知模式在平台层会按包邮处理，必须在任何平台请求之前拒绝；message 非空表示输入无效。
func parsePublishPostage(rawMode, rawFee string) (mode string, cents int64, message string) {
	mode = itemapp.NormalizePostageMode(rawMode)
	switch mode {
	case "":
		mode = "free"
	case "free", "distance", "fixed", "none":
	default:
		return "", 0, "邮费模式必须是 free、distance、fixed 或 none"
	}
	// amount、err 是邮费解析结果。
	amount, err := parseMoneyCents(rawFee)
	if err != nil || amount < 0 || (mode == "fixed" && amount <= 0) {
		return "", 0, "固定邮费必须大于 0"
	}
	return mode, amount, ""
}

// publishItem 解析 HTTP 发布请求并调用商品发布应用服务完成单商品发布。
func (s *Server) publishItem(w http.ResponseWriter, r *http.Request) {
	// 最多 9 张 10 MiB 图片，额外预留 multipart 元数据空间；解析失败会区分请求格式、boundary 损坏和超限。
	if !parseMultipartRequest(w, r, maxItemPublishBytes, maxOrderImportBytes, "商品发布图片总大小不能超过 96 MiB") {
		return
	}
	// cookieID 用于本次流程后续判断的登录凭证ID
	cookieID := strings.TrimSpace(r.FormValue("cookie_id"))
	if cookieID == "" {
		writeErr(w, http.StatusBadRequest, "请选择发布账号")
		return
	}
	// userID、ok 用于本次流程后续判断的用户ID、ok
	_, userID, ok := s.cookieForCurrentUser(w, r, cookieID)
	if !ok {
		return
	}
	// title 用于本次流程后续判断的标题
	title := strings.TrimSpace(r.FormValue("title"))
	// description 用于本次流程后续判断的description
	description := strings.TrimSpace(r.FormValue("description"))
	// priceCents、err 用于本次流程后续判断的priceCents、err
	priceCents, err := parseMoneyCents(r.FormValue("price"))
	if err != nil || priceCents < 0 {
		writeErr(w, http.StatusBadRequest, "商品价格必须大于 0")
		return
	}
	// origCents、err 用于本次流程后续判断的origCents、err
	origCents, err := parseMoneyCents(r.FormValue("original_price"))
	if err != nil || origCents < 0 {
		writeErr(w, http.StatusBadRequest, "商品原价格式错误")
		return
	}
	// quantity、err 用于本次流程后续判断的quantity、err
	quantity, err := strconv.Atoi(strings.TrimSpace(r.FormValue("quantity")))
	if err != nil || quantity <= 0 {
		writeErr(w, http.StatusBadRequest, "库存数量必须大于 0")
		return
	}
	// postageMode、postageCents、postageError 是校验后的邮费配置与输入错误说明。
	postageMode, postageCents, postageError := parsePublishPostage(r.FormValue("postage_mode"), r.FormValue("postage"))
	if postageError != "" {
		writeErr(w, http.StatusBadRequest, postageError)
		return
	}
	// images、err 用于本次流程后续判断的images、err
	images, err := readPublishImages(r, 9)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// specImages 保存规格值图片；没有规格图片时保持空集合，不影响单规格发布。
	specImages, err := readOptionalPublishImages(r, "spec_images", 1500)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// publishSpecs、publishSKUs 保存从 multipart JSON 转换出的规格维度和组合。
	publishSpecs, publishSKUs, specErr := parseItemPublishSpecs(r.FormValue("item_properties"), r.FormValue("item_sku_list"), len(specImages))
	if specErr != nil {
		writeErr(w, http.StatusBadRequest, specErr.Error())
		return
	}
	if len(publishSpecs) == 0 && priceCents <= 0 {
		writeErr(w, http.StatusBadRequest, "商品价格必须大于 0")
		return
	}
	// location 保存带有 JSON 标签的 HTTP 发货地请求模型。
	var location itemPublishLocationRequest
	// selectedLocation 保存解析成功、待转换为应用模型的发货地。
	var selectedLocation *itemPublishLocationRequest
	if // rawLocation 用于本次流程后续判断的原始地址
	rawLocation := strings.TrimSpace(r.FormValue("location")); rawLocation != "" {
		if // err 用于本次流程后续判断的err
		err := json.Unmarshal([]byte(rawLocation), &location); err != nil {
			writeErr(w, http.StatusBadRequest, "发货地格式错误，请重新定位")
			return
		}
		selectedLocation = &location
	}
	// applicationCategory 是 HTTP 类目字段转换后的应用模型；为空时保留自动识别和电子资料兜底。
	applicationCategory, categoryErr := parseItemPublishCategory(r)
	if categoryErr != nil {
		writeErr(w, http.StatusBadRequest, categoryErr.Error())
		return
	}
	// applicationLocation 是 HTTP DTO 转换后的应用发货地模型。
	var applicationLocation *itemapp.Location
	if selectedLocation != nil {
		applicationLocation = &itemapp.Location{
			Area: selectedLocation.Area, City: selectedLocation.City, DivisionID: selectedLocation.DivisionID,
			Longitude: selectedLocation.Longitude, Latitude: selectedLocation.Latitude, POIID: selectedLocation.POIID,
			POIName: selectedLocation.POIName, Province: selectedLocation.Province,
		}
	}
	// applicationImages 是 HTTP 上传图片转换后的应用图片模型。
	applicationImages := make([]itemapp.Image, 0, len(images))
	// image 表示当前待转换的 HTTP 上传图片。
	for _, image := range images {
		applicationImages = append(applicationImages, itemapp.Image{Filename: image.Filename, ContentType: image.ContentType, Data: image.Data})
	}
	// applicationSpecImages 是规格图片转换后的应用图片模型，索引与规格值图片引用保持一致。
	applicationSpecImages := make([]itemapp.Image, 0, len(specImages))
	// image 表示当前待转换的规格图片。
	for _, image := range specImages {
		applicationSpecImages = append(applicationSpecImages, itemapp.Image{Filename: image.Filename, ContentType: image.ContentType, Data: image.Data})
	}
	// outcome、callErr 保存应用服务返回的发布结果及调用错误。
	outcome, callErr := s.itemSinglePublishApplication().PublishSingle(r.Context(), itemapp.PublishInput{
		UserID: userID, CookieID: cookieID, Title: title, Description: description,
		PriceCents: priceCents, OriginalPriceCents: origCents, Quantity: quantity,
		PostageMode: postageMode, PostageCents: postageCents, Location: applicationLocation,
		Category: applicationCategory, Images: applicationImages, Specs: publishSpecs, SKUs: publishSKUs, SpecImages: applicationSpecImages,
	})
	// res 用于本次流程后续判断的响应
	res := outcome.Result
	if callErr != nil {
		// 风控与会话失效优先返回停止类错误码，避免被归入可重试的发布失败。
		if writePlatformBlock(w, http.StatusBadGateway, "", callErr) {
			logInternalFailure(r.Context(), http.StatusBadGateway, callErr)
			return
		}
		// perr 用于本次流程后续判断的perr
		var perr *itemapp.PublishError
		if errors.As(callErr, &perr) {
			// status 用于本次流程后续判断的状态
			status := http.StatusBadGateway
			// msg 用于本次流程后续判断的msg
			msg := perr.Error()
			if perr.Code == itemapp.PublishErrorStockPermissionMissing {
				status = http.StatusForbidden
				msg = "该账号没有库存发布权限，无法按库存数量发布商品"
			}
			writeErrCode(w, status, string(perr.Code), msg, "")
			return
		}
		if strings.Contains(callErr.Error(), "账号凭证已变化") {
			writeErr(w, http.StatusConflict, callErr.Error())
			return
		}
		// message 保存未被专用错误类型包装的平台或基础设施失败原因，确保前端不会收到误导性的成功结果缺失提示。
		message := strings.TrimSpace(callErr.Error())
		if message == "" {
			message = "商品发布失败"
		}
		if s.Logger != nil {
			s.Logger.Error("商品发布失败", "cookie_id", cookieID, "err", callErr)
		}
		writeErrCode(w, http.StatusBadGateway, "publish_failed", message, "")
		return
	}
	if res == nil || strings.TrimSpace(res.ItemID) == "" {
		writeErrCode(w, http.StatusBadGateway, "publish_result_missing_item_id", "平台返回发布成功，但缺少商品 ID，无法确认发布结果", "")
		return
	}
	if outcome.LocalSaveErr != nil {
		if s.Logger != nil {
			s.Logger.Error("平台已发布但保存本地商品失败", "cookie_id", cookieID, "item_id", res.ItemID, "err", outcome.LocalSaveErr)
		}
		writeErrDetails(w, http.StatusInternalServerError, "remote_published_local_save_failed", "商品已在平台发布，但本地保存失败，请勿重复发布并根据商品 ID 人工核对", "", map[string]any{"item_id": res.ItemID, "item_url": res.ItemURL})
		return
	}
	if outcome.ResponseCookieErr != nil {
		logInternalFailure(r.Context(), http.StatusInternalServerError, outcome.ResponseCookieErr)
		writeErrDetails(w, http.StatusInternalServerError, "remote_published_cookie_save_failed", "商品已在平台发布并保存到本地，但登录凭证更新保存失败，请勿重复发布并尽快重新登录", "", map[string]any{"item_id": res.ItemID, "item_url": res.ItemURL})
		return
	}
	writeJSON(w, http.StatusOK, itemPublishResponse{
		Success: true, Message: "商品发布成功", ItemID: res.ItemID, ItemURL: res.ItemURL,
		ItemImage: res.ImageURL, ItemTitle: res.Title, ItemPrice: res.PriceText, Quantity: res.Quantity,
		CategoryID: res.CategoryID, CategoryName: res.CategoryName,
	})
}

// parseItemPublishCategory 解析单商品发布的可选类目，并拒绝不完整的覆盖配置。
func parseItemPublishCategory(r *http.Request) (*itemapp.PublishCategory, error) {
	// category 保存 multipart 字段组成的类目 DTO。
	category := itemPublishCategoryRequest{
		CatID: strings.TrimSpace(r.FormValue("category_id")), CatName: strings.TrimSpace(r.FormValue("category_name")),
		ChannelCatID: strings.TrimSpace(r.FormValue("channel_category_id")), TBCatID: strings.TrimSpace(r.FormValue("tb_category_id")),
	}
	if category.CatID == "" && category.CatName == "" && category.ChannelCatID == "" && category.TBCatID == "" {
		return nil, nil
	}
	if category.CatID == "" || category.CatName == "" || category.ChannelCatID == "" {
		return nil, errors.New("商品类目信息不完整，请同时提供类目 ID、类目名称和频道类目 ID")
	}
	return &itemapp.PublishCategory{CatID: category.CatID, CatName: category.CatName, ChannelCatID: category.ChannelCatID, TBCatID: category.TBCatID}, nil
}

// itemPublishCategoryRequest 是单商品 multipart 请求中的类目字段 DTO。
type itemPublishCategoryRequest struct {
	// CatID 是闲鱼类目主键。
	CatID string
	// CatName 是闲鱼类目名称。
	CatName string
	// ChannelCatID 是闲鱼频道类目主键。
	ChannelCatID string
	// TBCatID 是可选的淘宝类目主键。
	TBCatID string
}

// readPublishImages 封装read发布Images业务协调。
func readPublishImages(r *http.Request, maxImages int) ([]itemapp.Image, error) {
	return readPublishImageField(r, "images", maxImages, true)
}

// readOptionalPublishImages 读取可选的规格值图片；字段不存在时返回空集合。
func readOptionalPublishImages(r *http.Request, field string, maxImages int) ([]itemapp.Image, error) {
	return readPublishImageField(r, field, maxImages, false)
}

// readPublishImageField 将 multipart 图片字段转换为应用图片模型并执行大小、数量与 MIME 校验。
func readPublishImageField(r *http.Request, field string, maxImages int, required bool) ([]itemapp.Image, error) {
	if r.MultipartForm == nil || r.MultipartForm.File == nil {
		if required {
			return nil, errors.New("至少上传 1 张商品图片")
		}
		return nil, nil
	}
	// files 用于本次流程后续判断的文件列表。
	files := r.MultipartForm.File[field]
	if len(files) == 0 && required && field == "images" {
		files = r.MultipartForm.File["image"]
	}
	if len(files) == 0 {
		if required {
			return nil, errors.New("至少上传 1 张商品图片")
		}
		return nil, nil
	}
	if len(files) > maxImages {
		return nil, fmt.Errorf("商品图片最多 %d 张", maxImages)
	}
	// images 用于本次流程后续判断的images
	images := make([]itemapp.Image, 0, len(files))
	// fh 表示当前遍历过程中的fh
	for _, fh := range files {
		// f、err 用于本次流程后续判断的f、err
		f, err := fh.Open()
		if err != nil {
			return nil, fmt.Errorf("读取图片失败: %w", err)
		}
		// data、tooLarge、err 用于本次流程后续判断的data、tooLarge、err
		data, tooLarge, err := readLimitedBytes(f, 10<<20)
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("读取图片失败: %w", err)
		}
		if tooLarge {
			return nil, errors.New("单张图片不能超过 10 MiB")
		}
		if len(data) == 0 {
			return nil, errors.New("图片文件为空")
		}
		// contentType 用于本次流程后续判断的内容类型
		contentType := fh.Header.Get("Content-Type")
		if contentType == "" {
			contentType = http.DetectContentType(data)
		}
		if !strings.HasPrefix(contentType, "image/") {
			return nil, errors.New("只能上传图片文件")
		}
		images = append(images, itemapp.Image{Filename: fh.Filename, ContentType: contentType, Data: data})
	}
	return images, nil
}

// parseMoneyCents 封装parseMoneyCents业务协调。
func parseMoneyCents(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	raw = strings.TrimPrefix(raw, "¥")
	raw = strings.TrimPrefix(raw, "￥")
	// sign 用于本次流程后续判断的sign
	sign := int64(1)
	if strings.HasPrefix(raw, "-") {
		sign = -1
		raw = strings.TrimPrefix(raw, "-")
	} else {
		raw = strings.TrimPrefix(raw, "+")
	}
	// parts 用于本次流程后续判断的parts
	parts := strings.Split(raw, ".")
	if len(parts) > 2 {
		return 0, fmt.Errorf("金额格式错误")
	}
	// yuan、err 用于本次流程后续判断的yuan、err
	yuan, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil {
		return 0, err
	}
	// cents 用于本次流程后续判断的cents
	cents := int64(0)
	if len(parts) == 2 {
		// frac 用于本次流程后续判断的frac
		frac := strings.TrimSpace(parts[1])
		if len(frac) > 2 {
			return 0, fmt.Errorf("金额最多支持两位小数")
		}
		for len(frac) < 2 {
			frac += "0"
		}
		cents, err = strconv.ParseInt(frac, 10, 64)
		if err != nil {
			return 0, err
		}
	}
	return sign * (yuan*100 + cents), nil
}

// itemPublishLocationRequest 是发布接口接收的发货地 HTTP DTO；平台字段转换由发布应用端口负责。
type itemPublishLocationRequest struct {
	// Area 是发货地的区县名称。
	Area string `json:"area"`
	// City 是发货地的城市名称。
	City string `json:"city"`
	// DivisionID 是平台行政区划标识。
	DivisionID string `json:"division_id"`
	// Longitude 是发货地经度。
	Longitude float64 `json:"longitude"`
	// Latitude 是发货地纬度。
	Latitude float64 `json:"latitude"`
	// POIID 是地图服务返回的兴趣点标识。
	POIID string `json:"poi_id"`
	// POIName 是地图服务返回的兴趣点名称。
	POIName string `json:"poi_name"`
	// Province 是发货地的省份名称。
	Province string `json:"province"`
}

// listItems 封装list商品列表业务协调。
func (s *Server) listItems(w http.ResponseWriter, r *http.Request) {
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	// cookieID 是可选的账号筛选条件。
	cookieID := strings.TrimSpace(r.URL.Query().Get("cookie_id"))
	// cookieID 用于本次流程后续判断的登录凭证ID
	if cookieID != "" {
		if !s.cookieOwnedByUser(r.Context(), sess.UserID, cookieID) {
			writeErr(w, http.StatusForbidden, "无权限操作该账号")
			return
		}
	}
	// items、err 保存应用层商品查询结果及错误。
	items, err := s.itemCatalogApplication().ListForUser(r.Context(), sess.UserID, cookieID)
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	// result 用于本次流程后续判断的结果。
	result := make([]itemListResponse, 0, len(items))
	// it 表示当前遍历过程中的商品行。
	for _, it := range items {
		result = append(result, itemToMap(it))
	}
	writeJSON(w, http.StatusOK, result)
}

// itemSyncRequest 是商品全量和分页同步接口共用的请求 DTO。
type itemSyncRequest struct {
	// CookieID 是待同步的平台账号标识。
	CookieID string `json:"cookie_id"`
	// PageNumber 是分页同步的平台页码。
	PageNumber int `json:"page_number"`
	// PageSize 是平台单页大小。
	PageSize int `json:"page_size"`
	// MaxPages 是全量同步允许读取的最大页数。
	MaxPages int `json:"max_pages"`
}

// syncItemsFromAccount 解析请求并调用商品全集同步应用服务。
func (s *Server) syncItemsFromAccount(w http.ResponseWriter, r *http.Request) {
	// req 保存解码后的商品全集同步请求。
	var req itemSyncRequest
	// err 保存商品全集同步请求解码失败的原因。
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.CookieID) == "" {
		writeErr(w, http.StatusBadRequest, "缺少 cookie_id 参数")
		return
	}
	// sess 保存认证中间件提供的当前用户会话。
	sess := auth.SessionFromContext(r.Context())
	// result、err 保存应用服务返回的全集同步结果及错误。
	result, err := s.itemSyncApplication().SyncAll(r.Context(), itemapp.SyncQuery{UserID: sess.UserID, CookieID: req.CookieID, PageSize: req.PageSize, MaxPages: req.MaxPages})
	if err != nil {
		s.writeItemSyncError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, itemSyncResponse{Success: true, Message: "成功获取商品，共 " + strconv.Itoa(result.TotalCount) + " 件，保存 " + strconv.Itoa(result.SavedCount) + " 件，删除 " + strconv.Itoa(result.DeletedCount) + " 件", TotalCount: result.TotalCount, TotalPages: result.TotalPages, SavedCount: result.SavedCount, DeletedCount: result.DeletedCount})
}

// syncItemsPageFromAccount 解析请求并调用商品分页同步应用服务。
func (s *Server) syncItemsPageFromAccount(w http.ResponseWriter, r *http.Request) {
	// req 保存解码后的商品分页同步请求。
	var req itemSyncRequest
	// err 保存商品分页同步请求解码失败的原因。
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.CookieID) == "" {
		writeErr(w, http.StatusBadRequest, "缺少 cookie_id 参数")
		return
	}
	// sess 保存认证中间件提供的当前用户会话。
	sess := auth.SessionFromContext(r.Context())
	// result、err 保存应用服务返回的分页同步结果及错误。
	result, err := s.itemSyncApplication().SyncPage(r.Context(), itemapp.SyncQuery{UserID: sess.UserID, CookieID: req.CookieID, PageNumber: req.PageNumber, PageSize: req.PageSize})
	if err != nil {
		s.writeItemSyncError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, itemPageSyncResponse{Success: true, Message: "成功获取第" + strconv.Itoa(result.PageNumber) + "页 " + strconv.Itoa(result.CurrentCount) + " 个商品", PageNumber: result.PageNumber, PageSize: result.PageSize, CurrentCount: result.CurrentCount, SavedCount: result.SavedCount})
}

// writeItemSyncError 将应用同步错误映射为稳定的 HTTP 状态和消息。
func (s *Server) writeItemSyncError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, itemapp.ErrSyncNotOwned) {
		writeErr(w, http.StatusForbidden, "无权限操作该账号")
		return
	}
	if errors.Is(err, itemapp.ErrSyncInvalidUser) || errors.Is(err, itemapp.ErrSyncInvalidCookie) {
		writeErr(w, http.StatusBadRequest, "缺少 cookie_id 参数")
		return
	}
	// stageErr 保存应用服务提供的同步阶段错误。
	var stageErr *itemapp.SyncError
	if errors.As(err, &stageErr) {
		switch stageErr.Kind {
		case itemapp.SyncErrorCredential:
			writeErr(w, http.StatusConflict, "账号凭证已变化，请重试")
		case itemapp.SyncErrorPersistence:
			writeInternalErr(w, r, http.StatusInternalServerError, "保存商品同步结果失败", err)
		default:
			writeInternalErr(w, r, http.StatusBadGateway, stageErr.Error(), err)
		}
		return
	}
	writeInternalErr(w, r, http.StatusInternalServerError, "商品同步失败", err)
}

// cookieForCurrentUser 封装登录凭证ForCurrent用户业务协调。
func (s *Server) cookieForCurrentUser(w http.ResponseWriter, r *http.Request, cookieID string) (string, int64, bool) {
	// sess 用于本次流程后续判断的sess
	sess := auth.SessionFromContext(r.Context())
	// service 提供消费者定义的平台凭证只读端口；本校验不会把 Cookie 明文带入 HTTP 层。
	service := s.platformCredentialApplication()
	if service == nil {
		writeErr(w, http.StatusInternalServerError, "查询账号失败")
		return "", 0, false
	}
	// value、err 保存已完成归属复核的平台 Cookie 及校验错误；明文只交给当前平台调用链。
	value, err := service.LoadOwnedValue(r.Context(), sess.UserID, cookieID)
	if err != nil {
		if errors.Is(err, accountapp.ErrCredentialNotFound) || errors.Is(err, accountapp.ErrForbidden) {
			writeErr(w, http.StatusForbidden, "无权限操作该账号")
			return "", 0, false
		}
		if errors.Is(err, accountapp.ErrCredentialEmpty) {
			writeErr(w, http.StatusBadRequest, "账号 cookie 为空")
			return "", 0, false
		}
		writeInternalErr(w, r, http.StatusInternalServerError, "查询账号失败", err)
		return "", 0, false
	}
	return value, sess.UserID, true
}

// listItemsByCookie 封装list商品列表By登录凭证业务协调。
func (s *Server) listItemsByCookie(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	if !s.requireCookieOwnership(w, r, cid) {
		return
	}
	// items、err 保存应用层商品查询结果及错误。
	items, err := s.itemCatalogApplication().ListByCookie(r.Context(), cid)
	if err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
		return
	}
	// out 用于本次流程后续判断的out
	out := make([]itemListResponse, 0, len(items))
	// it 表示当前遍历过程中的it
	for _, it := range items {
		out = append(out, itemToMap(it))
	}
	writeJSON(w, http.StatusOK, out)
}

// getItem 封装get商品业务协调。
func (s *Server) getItem(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	if !s.requireCookieOwnership(w, r, cid) {
		return
	}
	// itemID 用于本次流程后续判断的商品ID
	itemID := chi.URLParam(r, "item_id")
	// it、err 用于本次流程后续判断的it、err
	it, err := s.itemCatalogApplication().Get(r.Context(), cid, itemID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "商品不存在")
		return
	}
	writeJSON(w, http.StatusOK, itemDetailResponse{
		CookieID: it.CookieID, ItemID: it.ItemID, ItemTitle: it.ItemTitle, ItemDescription: it.ItemDescription,
		ItemCategory: it.ItemCategory, ItemPrice: it.ItemPrice, ItemDetail: it.ItemDetail,
		IsMultiSpec: it.IsMultiSpec, MultiQuantityDelivery: it.MultiQuantityDelivery,
	})
}

// itemCreateRequest 是创建本地商品接口的请求 DTO。
type itemCreateRequest struct {
	// ItemID 是平台商品标识。
	ItemID string `json:"item_id"`
	// ItemTitle 是商品标题。
	ItemTitle string `json:"item_title"`
	// ItemDescription 是商品描述。
	ItemDescription string `json:"item_description"`
	// ItemCategory 是平台商品类目标识。
	ItemCategory string `json:"item_category"`
	// ItemPrice 是商品价格文本。
	ItemPrice string `json:"item_price"`
	// ItemDetail 是商品扩展详情 JSON。
	ItemDetail string `json:"item_detail"`
	// IsMultiSpec 表示是否启用多规格交付。
	IsMultiSpec bool `json:"is_multi_spec"`
	// MultiQuantityDelivery 表示是否启用多数量交付。
	MultiQuantityDelivery bool `json:"multi_quantity_delivery"`
	// IsMultiQtyShip 是历史客户端使用的多数量交付别名。
	IsMultiQtyShip bool `json:"is_multi_qty_ship"`
}

// itemUpdateRequest 是局部更新本地商品接口的请求 DTO。
type itemUpdateRequest struct {
	// ItemTitle 是可选的商品标题。
	ItemTitle *string `json:"item_title"`
	// ItemDescription 是可选的商品描述。
	ItemDescription *string `json:"item_description"`
	// ItemCategory 是可选的商品类目标识。
	ItemCategory *string `json:"item_category"`
	// ItemPrice 是可选的商品价格文本。
	ItemPrice *string `json:"item_price"`
	// ItemDetail 是可选的商品扩展详情 JSON。
	ItemDetail *string `json:"item_detail"`
	// IsMultiSpec 是可选的多规格交付开关。
	IsMultiSpec *bool `json:"is_multi_spec"`
	// MultiQuantityDelivery 是可选的多数量交付开关。
	MultiQuantityDelivery *bool `json:"multi_quantity_delivery"`
	// IsMultiQtyShip 是历史客户端使用的多数量交付开关别名。
	IsMultiQtyShip *bool `json:"is_multi_qty_ship"`
}

// itemMultiSpecRequest 是更新商品多规格开关的请求 DTO。
type itemMultiSpecRequest struct {
	// IsMultiSpec 表示是否启用多规格交付。
	IsMultiSpec bool `json:"is_multi_spec"`
}

// itemMultiQuantityRequest 是更新商品多数量交付开关的请求 DTO。
type itemMultiQuantityRequest struct {
	// MultiQuantityDelivery 表示是否启用多数量交付。
	MultiQuantityDelivery bool `json:"multi_quantity_delivery"`
}

// createItem 创建本地商品记录并返回统一操作结果。
func (s *Server) createItem(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	if !s.requireCookieOwnership(w, r, cid) {
		return
	}
	// req 保存解码后的创建商品请求。
	var req itemCreateRequest
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil || req.ItemID == "" {
		writeErr(w, http.StatusBadRequest, "缺少商品 ID")
		return
	}
	if req.MultiQuantityDelivery || req.IsMultiQtyShip {
		req.MultiQuantityDelivery = true
	}
	// err 保存商品创建应用服务返回的错误。
	if err := s.itemCatalogMutationApplication().Create(r.Context(), cid, itemapp.CatalogWriteInput{
		ItemID: req.ItemID, ItemTitle: req.ItemTitle, ItemDescription: req.ItemDescription,
		ItemCategory: req.ItemCategory, ItemPrice: req.ItemPrice, ItemDetail: req.ItemDetail,
		IsMultiSpec: req.IsMultiSpec, MultiQuantityDelivery: req.MultiQuantityDelivery,
	}); err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "新增失败", err)
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// updateItem 更新本地商品的部分字段并保留未提交字段。
func (s *Server) updateItem(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	if !s.requireCookieOwnership(w, r, cid) {
		return
	}
	// itemID 用于本次流程后续判断的商品ID
	itemID := chi.URLParam(r, "item_id")
	// req 保存解码后的局部更新商品请求。
	var req itemUpdateRequest
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// patch 保存 HTTP DTO 转换后的应用层局部更新输入。
	patch := itemapp.CatalogPatchInput{
		ItemTitle: req.ItemTitle, ItemDescription: req.ItemDescription, ItemCategory: req.ItemCategory,
		ItemPrice: req.ItemPrice, ItemDetail: req.ItemDetail, IsMultiSpec: req.IsMultiSpec,
		MultiQuantityDelivery: req.MultiQuantityDelivery,
	}
	if req.IsMultiQtyShip != nil {
		patch.MultiQuantityDelivery = req.IsMultiQtyShip
	}
	// err 保存商品更新应用服务返回的错误。
	if err := s.itemCatalogMutationApplication().Update(r.Context(), cid, itemID, patch); err != nil {
		if errors.Is(err, itemapp.ErrCatalogNotFound) {
			writeErr(w, http.StatusNotFound, "商品不存在")
			return
		}
		writeInternalErr(w, r, http.StatusInternalServerError, "更新失败", err)
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// deleteItem 封装delete商品业务协调。
func (s *Server) deleteItem(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	if !s.requireCookieOwnership(w, r, cid) {
		return
	}
	// itemID 用于本次流程后续判断的商品ID
	itemID := chi.URLParam(r, "item_id")
	// err 保存商品删除应用服务返回的错误。
	if err := s.itemCatalogMutationApplication().Delete(r.Context(), cid, itemID); err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "删除失败", err)
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// setItemMultiSpec 封装set商品MultiSpec业务协调。
func (s *Server) setItemMultiSpec(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	if !s.requireCookieOwnership(w, r, cid) {
		return
	}
	// itemID 用于本次流程后续判断的商品ID
	itemID := chi.URLParam(r, "item_id")
	// req 保存解码后的多规格开关请求。
	var req itemMultiSpecRequest
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// err 保存商品多规格应用服务返回的错误。
	if err := s.itemCatalogMutationApplication().SetMultiSpec(r.Context(), cid, itemID, req.IsMultiSpec); err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "更新失败", err)
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// setItemMultiQuantity 封装set商品MultiQuantity业务协调。
func (s *Server) setItemMultiQuantity(w http.ResponseWriter, r *http.Request) {
	// cid 用于本次流程后续判断的cid
	cid := chi.URLParam(r, "cookie_id")
	if !s.requireCookieOwnership(w, r, cid) {
		return
	}
	// itemID 用于本次流程后续判断的商品ID
	itemID := chi.URLParam(r, "item_id")
	// req 保存解码后的多数量交付开关请求。
	var req itemMultiQuantityRequest
	if // err 用于本次流程后续判断的err
	err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	// err 保存商品多数量应用服务返回的错误。
	if err := s.itemCatalogMutationApplication().SetMultiQuantity(r.Context(), cid, itemID, req.MultiQuantityDelivery); err != nil {
		writeInternalErr(w, r, http.StatusInternalServerError, "更新失败", err)
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

func itemToMap(it itemapp.CatalogItem) itemListResponse { // itemToMap 将应用商品模型转换为商品列表 DTO。
	imageURL := itemImageFromDetail(it.ItemDetail)
	return itemListResponse{
		ID: it.ID, CookieID: it.CookieID, ItemID: it.ItemID, ItemTitle: it.ItemTitle,
		ItemDescription: it.ItemDescription, ItemCategory: it.ItemCategory, ItemPrice: it.ItemPrice,
		ItemDetail: it.ItemDetail, ItemImage: imageURL, IsMultiSpec: it.IsMultiSpec,
		MultiQuantityDelivery: it.MultiQuantityDelivery, IsMultiQtyShip: it.MultiQuantityDelivery, AIOverride: it.AIOverride,
	}
}

// itemImageFromDetail 解析本地商品详情中的主图地址。

// 商品详情解析失败时返回空字符串，保持列表响应可渲染。
func itemImageFromDetail(detail string) string {
	if detail == "" {
		return ""
	}
	// m 用于本次流程后续判断的m
	var m map[string]any
	if // err 用于本次流程后续判断的err
	err := json.Unmarshal([]byte(detail), &m); err != nil {
		return ""
	}
	if // pic、ok 用于本次流程后续判断的pic、ok
	pic, ok := m["pic_info"].(map[string]any); ok {
		if // url、ok 用于本次流程后续判断的url、ok
		url, ok := pic["picUrl"].(string); ok {
			return url
		}
	}
	if // url、ok 用于本次流程后续判断的url、ok
	url, ok := m["item_image"].(string); ok {
		return url
	}
	return ""
}
