package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	cardsapp "xianyu-go/internal/application/cards"
	"xianyu-go/internal/auth"
)

// cardMutationRequest 是卡券创建与更新接口共用的具名请求 DTO。
type cardMutationRequest struct {
	// Name 是用户可见的卡券组名称。
	Name string `json:"name"`
	// Type 是 text、data、image 或历史兼容的 api 类型。
	Type string `json:"type"`
	// APIConfig 同时接收新版具名对象和历史完整 JSON 字符串。
	APIConfig json.RawMessage `json:"api_config"`
	// TextContent 是 text 类型自动发货时发送的文本内容。
	TextContent string `json:"text_content"`
	// DataContent 是 data 类型尚未消费的逐行卡密库存；指针用于区分省略和显式空库存。
	DataContent *string `json:"data_content"`
	// ExpectedDataContent 是编辑者打开弹窗时看到的库存快照；提交时服务端只在库存未变化时覆盖。
	ExpectedDataContent *string `json:"expected_data_content"`
	// ImageURL 是 image 类型自动发货时发送的图片地址。
	ImageURL string `json:"image_url"`
	// LibraryImageID 是 image 类型引用的图片库图片主键；与 image_url 互斥，0 或省略表示未使用图片库。
	LibraryImageID int64 `json:"library_image_id,omitempty"`
	// Description 是用户维护的卡券组说明；指针用于区分省略和显式清空。
	Description *string `json:"description"`
	// Enabled 表示保存后是否允许自动化规则使用该卡券组；指针用于区分省略和显式停用。
	Enabled *bool `json:"enabled"`
	// DelaySeconds 是自动发货前的延迟秒数；指针用于区分省略和显式 0。
	DelaySeconds *int `json:"delay_seconds"`
	// IsMultiSpec 表示卡券组是否只匹配指定商品规格；指针用于区分省略和显式 false。
	IsMultiSpec *bool `json:"is_multi_spec"`
	// SpecName 是多规格匹配使用的规格名称；指针用于区分省略和显式空字符串。
	SpecName *string `json:"spec_name"`
	// SpecValue 是多规格匹配使用的规格值；指针用于区分省略和显式空字符串。
	SpecValue *string `json:"spec_value"`
	// UnitCost 是单位成本（元，最多两位小数）；指针用于区分省略（更新时保留旧值）和显式空字符串（清零）。
	UnitCost *string `json:"unit_cost"`
}

// cardAppendRequest 是 data 类型卡券追加库存接口的具名请求 DTO。
type cardAppendRequest struct {
	// Content 是待追加的逐行卡密文本，空行由数据库层按既有规则处理。
	Content string `json:"content"`
}

// cardAPITestRequest 是临时 API 测试请求的具名 DTO。
type cardAPITestRequest struct {
	// CardID 指向已保存卡密；省略时只测试完整的新建草稿。
	CardID int64 `json:"card_id,omitempty"`
	// APIConfig 是与卡券保存接口一致的 API 配置对象或历史 JSON 字符串。
	APIConfig json.RawMessage `json:"api_config"`
}

// cardAPITestResponse 是临时 API 测试结果的具名脱敏 DTO。
type cardAPITestResponse struct {
	// Status 表示远端请求是否成功。
	Status string `json:"status"`
	// StatusCode 是远端 HTTP 状态码。
	StatusCode int `json:"status_code"`
	// ResponseContentType 是远端响应媒体类型。
	ResponseContentType string `json:"response_content_type"`
	// ResponseFields 是 JSON 顶层字段名称。
	ResponseFields []string `json:"response_fields"`
	// ExtractedValue 是按配置路径提取的值。
	ExtractedValue string `json:"extracted_value,omitempty"`
	// ResponsePreview 是限长响应预览。
	ResponsePreview string `json:"response_preview,omitempty"`
}

// mountCardsReal 挂载卡券 CRUD、批量创建和库存追加路由；发货规则由 automation_rules 负责。
func (s *Server) mountCardsReal(r chi.Router) {
	r.Get("/cards", s.listCards)
	r.Post("/cards", s.createCard)
	r.Post("/cards/test-api", s.testCardAPI)
	r.Post("/cards/batch", s.batchCreateCards)
	r.Post("/cards/{card_id}/append-data", s.appendCardData)
	r.Get("/cards/{card_id}/details", s.getCard)
	r.Get("/cards/{card_id}", s.getCard)
	r.Put("/cards/{card_id}", s.updateCard)
	r.Delete("/cards/{card_id}", s.deleteCard)
}

// testCardAPI 发送一次临时 API 请求并返回状态、字段和提取结果诊断。
func (s *Server) testCardAPI(w http.ResponseWriter, r *http.Request) {
	if s.applications == nil || s.applications.apiRequestTester == nil {
		writeErr(w, http.StatusServiceUnavailable, "API 测试服务不可用")
		return
	}
	// request 是当前 API 测试请求的具名 HTTP DTO。
	var request cardAPITestRequest
	// err 是当前请求 JSON 解码错误，不包含用户填写的敏感模板值。
	if err := decodeJSON(r, &request); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// config、err 分别是可供应用 Port 解析的配置文本和兼容解码错误。
	config, err := decodeCardAPIConfig(request.APIConfig)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// session 是当前已认证用户，已保存模板只能按该用户的所有权读取。
	session := auth.SessionFromContext(r.Context())
	if session == nil {
		writeErr(w, http.StatusUnauthorized, "请先登录")
		return
	}
	config, err = s.cardsApplication().PrepareAPITest(r.Context(), session.UserID, request.CardID, config)
	if err != nil {
		writeCardAPIError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// result、err 分别是临时远端调用的脱敏诊断和本地配置或网络错误。
	result, err := s.applications.apiRequestTester.Test(r.Context(), cardsapp.APIRequestTestInput{Config: config})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, cardAPITestResponse{Status: result.Status, StatusCode: result.StatusCode, ResponseContentType: result.ResponseContentType, ResponseFields: result.ResponseFields, ExtractedValue: result.ExtractedValue, ResponsePreview: result.ResponsePreview})
}

// listCards 将认证用户交给应用服务，并把卡券应用模型转换为 HTTP DTO。
func (s *Server) listCards(w http.ResponseWriter, r *http.Request) {
	// session 是认证中间件注入的当前用户会话。
	session := auth.SessionFromContext(r.Context())
	// cards、err 保存应用服务返回的用户卡券列表及查询错误。
	cards, err := s.cardsApplication().List(r.Context(), session.UserID)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Error("查询卡密失败", "user_id", session.UserID, "err", err)
		}
		writeErr(w, http.StatusInternalServerError, "查询失败")
		return
	}
	// responses 是待返回的卡密组 DTO。
	responses := newCardResponses(cards)
	// index 是当前待裁剪的下标。
	for index := range responses {
		redactAPIConfigForToken(r, &responses[index])
	}
	writeJSON(w, http.StatusOK, responses)
}

// getCard 解析路径标识并由应用服务统一校验资源存在性和用户归属。
func (s *Server) getCard(w http.ResponseWriter, r *http.Request) {
	// cardID、parseErr 保存路径中的卡券标识及数字解析错误。
	cardID, parseErr := strconv.ParseInt(chi.URLParam(r, "card_id"), 10, 64)
	if parseErr != nil {
		writeErr(w, http.StatusBadRequest, "无效卡券ID")
		return
	}
	// session 是认证中间件注入的当前用户会话。
	session := auth.SessionFromContext(r.Context())
	// card、err 保存应用服务返回的卡券组及所有权或查询错误。
	card, err := s.cardsApplication().Get(r.Context(), session.UserID, cardID)
	if err != nil {
		writeCardReadError(w, r, err)
		return
	}
	// response 是待返回的卡密组 DTO。
	response := newCardResponse(card)
	redactAPIConfigForToken(r, &response)
	writeJSON(w, http.StatusOK, response)
}

// createCard 解码 HTTP 请求，并由应用服务完成输入校验、类型限制和所有者写入。
func (s *Server) createCard(w http.ResponseWriter, r *http.Request) {
	// draft、decodeErr 保存请求转换后的应用输入及 JSON 解码错误。
	draft, decodeErr := decodeCardDraft(r)
	if decodeErr != nil {
		writeErr(w, http.StatusBadRequest, decodeErr.Error())
		return
	}
	// session 是认证中间件注入的当前用户会话。
	session := auth.SessionFromContext(r.Context())
	draft.Restricted = auth.APIKeyFromContext(r.Context()) != nil
	// cardID、err 保存创建后的卡券标识及业务或持久化错误。
	cardID, err := s.cardsApplication().Create(r.Context(), session.UserID, draft)
	if err != nil {
		// validationError 用于识别可直接返回客户端的稳定业务校验提示。
		var validationError *cardsapp.ValidationError
		// restrictedError 用于识别受限身份的拒绝原因。
		var restrictedError *cardsapp.RestrictedError
		switch {
		case errors.As(err, &restrictedError):
			writeErr(w, http.StatusForbidden, restrictedError.Error())
		case errors.As(err, &validationError):
			writeErr(w, http.StatusBadRequest, validationError.Error())
		default:
			writeInternalErr(w, r, http.StatusInternalServerError, "创建失败", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, mutationIDResponse{Success: true, ID: cardID})
}

// redactAPIConfigForToken 对访问令牌请求移除 API 卡配置摘要：请求地址的查询串可能携带第三方密钥。
// response 是待返回的 DTO，浏览器会话保持原样。
func redactAPIConfigForToken(r *http.Request, response *cardResponse) {
	if auth.APIKeyFromContext(r.Context()) != nil {
		response.APIConfig = nil
	}
}

// updateCard 解码路径和请求体，并由应用服务完成输入校验、归属校验及更新。
func (s *Server) updateCard(w http.ResponseWriter, r *http.Request) {
	// cardID、parseErr 保存路径中的卡券标识及数字解析错误。
	cardID, parseErr := strconv.ParseInt(chi.URLParam(r, "card_id"), 10, 64)
	if parseErr != nil {
		writeErr(w, http.StatusBadRequest, "无效卡券ID")
		return
	}
	// draft、decodeErr 保存请求转换后的应用输入及 JSON 解码错误。
	draft, decodeErr := decodeCardDraft(r)
	if decodeErr != nil {
		writeErr(w, http.StatusBadRequest, decodeErr.Error())
		return
	}
	// session 是认证中间件注入的当前用户会话。
	session := auth.SessionFromContext(r.Context())
	draft.Restricted = auth.APIKeyFromContext(r.Context()) != nil
	// err 是应用服务返回的业务校验、所有权或持久化错误。
	err := s.cardsApplication().Update(r.Context(), session.UserID, cardID, draft)
	if err != nil {
		// validationError 用于识别可直接返回客户端的稳定业务校验提示。
		var validationError *cardsapp.ValidationError
		// restrictedError 用于识别受限身份的拒绝原因。
		var restrictedError *cardsapp.RestrictedError
		switch {
		case errors.As(err, &restrictedError):
			writeErr(w, http.StatusForbidden, restrictedError.Error())
		case errors.As(err, &validationError):
			writeErr(w, http.StatusBadRequest, validationError.Error())
		case errors.Is(err, cardsapp.ErrNotFound) || errors.Is(err, cardsapp.ErrInvalidCardID):
			writeErr(w, http.StatusNotFound, "卡券不存在")
		case errors.Is(err, cardsapp.ErrForbidden):
			writeErr(w, http.StatusForbidden, "无权操作该卡密组")
		case errors.Is(err, cardsapp.ErrDataStockChanged):
			writeErr(w, http.StatusConflict, cardsapp.ErrDataStockChanged.Error())
		default:
			writeInternalErr(w, r, http.StatusInternalServerError, "更新失败", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// deleteCard 解析路径标识，并由应用服务在归属校验后删除卡券组。
func (s *Server) deleteCard(w http.ResponseWriter, r *http.Request) {
	// cardID、parseErr 保存路径中的卡券标识及数字解析错误。
	cardID, parseErr := strconv.ParseInt(chi.URLParam(r, "card_id"), 10, 64)
	if parseErr != nil {
		writeErr(w, http.StatusBadRequest, "无效卡券ID")
		return
	}
	// session 是认证中间件注入的当前用户会话。
	session := auth.SessionFromContext(r.Context())
	// remove 是按调用者身份选择的删除用例。
	remove := s.cardsApplication().Delete
	if auth.APIKeyFromContext(r.Context()) != nil {
		remove = s.cardsApplication().DeleteRestricted
	}
	// err 是应用服务返回的资源、所有权或删除持久化错误。
	err := remove(r.Context(), session.UserID, cardID)
	if err != nil {
		// inUseError 用于识别可直接返回客户端的引用冲突提示。
		var inUseError *cardsapp.InUseError
		// restrictedError 用于识别受限身份的拒绝原因。
		var restrictedError *cardsapp.RestrictedError
		switch {
		case errors.As(err, &restrictedError):
			writeErr(w, http.StatusForbidden, restrictedError.Error())
		case errors.As(err, &inUseError):
			writeErr(w, http.StatusConflict, inUseError.Error())
		case errors.Is(err, cardsapp.ErrNotFound) || errors.Is(err, cardsapp.ErrInvalidCardID):
			writeErr(w, http.StatusNotFound, "卡券不存在")
		case errors.Is(err, cardsapp.ErrForbidden):
			writeErr(w, http.StatusForbidden, "无权操作该卡密组")
		default:
			writeInternalErr(w, r, http.StatusInternalServerError, "删除失败", err)
		}
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// decodeCardDraft 把具名 HTTP 请求 DTO 转换为应用输入；业务校验由应用服务统一负责。
func decodeCardDraft(r *http.Request) (cardsapp.Draft, error) {
	// request 是当前待解码的卡券创建或更新请求。
	var request cardMutationRequest
	// err 表示请求 JSON 无法解码为卡券输入 DTO 的格式错误。
	if err := decodeJSON(r, &request); err != nil {
		return cardsapp.Draft{}, err
	}
	// apiConfig、apiConfigErr 保存兼容解码后的 API 配置文本及格式错误。
	apiConfig, apiConfigErr := decodeCardAPIConfig(request.APIConfig)
	if apiConfigErr != nil {
		return cardsapp.Draft{}, apiConfigErr
	}
	// dataContent、dataContentSet 保存库存正文及请求是否明确提交该字段。
	dataContent, dataContentSet := "", request.DataContent != nil
	if request.DataContent != nil {
		dataContent = *request.DataContent
	}
	// expectedData、expectedDataSet 保存库存快照及请求是否提交该守卫字段。
	expectedData, expectedDataSet := "", request.ExpectedDataContent != nil
	if request.ExpectedDataContent != nil {
		expectedData = *request.ExpectedDataContent
	}
	// isMultiSpec、isMultiSpecSet 保存多规格开关及请求是否明确提交该字段。
	isMultiSpec, isMultiSpecSet := false, request.IsMultiSpec != nil
	if request.IsMultiSpec != nil {
		isMultiSpec = *request.IsMultiSpec
	}
	// specName、specNameSet 保存规格名称及请求是否明确提交该字段。
	specName, specNameSet := "", request.SpecName != nil
	if request.SpecName != nil {
		specName = *request.SpecName
	}
	// specValue、specValueSet 保存规格值及请求是否明确提交该字段。
	specValue, specValueSet := "", request.SpecValue != nil
	if request.SpecValue != nil {
		specValue = *request.SpecValue
	}
	// description、delaySeconds 保存说明与延迟秒数，省略时为零值并由 Set 标记区分。
	description, delaySeconds := "", 0
	if request.Description != nil {
		description = *request.Description
	}
	if request.DelaySeconds != nil {
		delaySeconds = *request.DelaySeconds
	}
	// unitCost 是请求提交的单位成本文本，省略时为空并由 UnitCostSet 区分。
	unitCost := ""
	if request.UnitCost != nil {
		unitCost = *request.UnitCost
	}
	return cardsapp.Draft{
		Name: request.Name, Type: request.Type, APIConfig: apiConfig,
		TextContent: request.TextContent, DataContent: dataContent, DataContentSet: dataContentSet, ImageURL: request.ImageURL, LibraryImageID: request.LibraryImageID,
		ExpectedDataContent: expectedData, ExpectedDataContentSet: expectedDataSet,
		Description: description, DescriptionSet: request.Description != nil, Enabled: request.Enabled != nil && *request.Enabled, EnabledSet: request.Enabled != nil, DelaySeconds: delaySeconds, DelaySecondsSet: request.DelaySeconds != nil,
		IsMultiSpec: isMultiSpec, IsMultiSpecSet: isMultiSpecSet,
		SpecName: specName, SpecNameSet: specNameSet,
		SpecValue: specValue, SpecValueSet: specValueSet,
		UnitCost: unitCost, UnitCostSet: request.UnitCost != nil,
	}, nil
}

// decodeCardAPIConfig 兼容历史字符串配置，并把新版对象保持为 JSON 文本交给应用服务校验。
func decodeCardAPIConfig(raw json.RawMessage) (string, error) {
	// trimmed 保存去除空白后的请求字段。
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		// legacy 保存旧客户端提交的完整 JSON 字符串。
		var legacy string
		// err 表示历史字符串字段解码错误。
		if err := json.Unmarshal(trimmed, &legacy); err != nil {
			return "", err
		}
		return legacy, nil
	}
	// object 保存新版具名 API 配置对象的字段。
	var object map[string]json.RawMessage
	// err 表示新版 API 配置对象解码错误。
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return "", err
	}
	// encoded、err 保存新版 API 配置对象的规范 JSON 和编码错误。
	encoded, err := json.Marshal(object)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// writeCardReadError 将详情查询的应用错误映射为既有 HTTP 状态和统一错误响应。
func writeCardReadError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, cardsapp.ErrNotFound) || errors.Is(err, cardsapp.ErrInvalidCardID):
		writeErr(w, http.StatusNotFound, "卡券不存在")
	case errors.Is(err, cardsapp.ErrForbidden):
		writeErr(w, http.StatusForbidden, "无权操作该卡密组")
	default:
		writeInternalErr(w, r, http.StatusInternalServerError, "查询失败", err)
	}
}
