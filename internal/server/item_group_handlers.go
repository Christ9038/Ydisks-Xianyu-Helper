package server

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	agentreplyapp "xianyu-go/internal/application/agentreply"
)

// itemGroupRequest 是创建或全量更新商品分组的具名请求 DTO；令牌只能通过它写入，响应中永不返回。
type itemGroupRequest struct {
	// Name 是分组展示名称，必填。
	Name string `json:"name"`
	// Enabled 表示该分组是否启用 Agent 回复；未启用或未填地址时命中商品回退账号级配置。
	Enabled bool `json:"enabled"`
	// EndpointURL 是分组外部 Agent 的 http(s) 地址；启用时必填。
	EndpointURL string `json:"endpoint_url"`
	// RequestTimeoutSeconds 是单次请求超时秒数，省略或 0 使用默认值。
	RequestTimeoutSeconds int `json:"request_timeout_seconds"`
	// MaxSessionSeconds 是单轮对话总时长上限秒数，省略或 0 使用默认值。
	MaxSessionSeconds int `json:"max_session_seconds"`
	// OrderContextEnabled 表示 message 事件是否携带买家在当前商品下的本地订单阶段。
	OrderContextEnabled bool `json:"order_context_enabled"`
	// Protocol 是回复协议：v1、openai、anthropic、dify 或 fastgpt；省略按 v1 处理。
	Protocol string `json:"protocol"`
	// Model 是 openai/anthropic 协议使用的模型标识。
	Model string `json:"model"`
	// SystemPrompt 是 openai/anthropic 协议使用的系统提示词，为空使用内置客服提示词。
	SystemPrompt string `json:"system_prompt"`
	// TokenAction 是访问令牌写入命令：retain、replace 或 clear；省略按 retain 处理。
	TokenAction string `json:"token_action"`
	// Token 是 TokenAction 为 replace 时的新令牌明文，不会被记录到日志或错误信息。
	Token string `json:"token"`
}

// itemGroupItemsRequest 是替换分组成员的具名请求 DTO。
type itemGroupItemsRequest struct {
	// ItemIDs 是替换后的完整成员商品标识列表；空列表表示清空成员，
	// 列表中的商品若属于其他分组会被移入本分组。
	ItemIDs []string `json:"item_ids"`
}

// itemGroupAssignRequest 是单商品改组的具名请求 DTO。
type itemGroupAssignRequest struct {
	// GroupID 是目标分组标识；空串表示把商品移出全部分组（未分组）。
	GroupID string `json:"group_id"`
}

// itemGroupAssignResponse 是单商品改组成功后的具名响应 DTO。
type itemGroupAssignResponse struct {
	// Success 表示改组已落库。
	Success bool `json:"success"`
	// GroupID 是商品改组后所属的分组标识，未分组时为空串。
	GroupID string `json:"group_id"`
}

// itemGroupBatchAssignRequest 是批量改组的具名请求 DTO。
type itemGroupBatchAssignRequest struct {
	// ItemIDs 是要批量改组的商品标识列表，必填且非空。
	ItemIDs []string `json:"item_ids"`
	// GroupID 是目标分组标识；空串表示把这些商品批量移出全部分组（未分组）。
	GroupID string `json:"group_id"`
}

// itemGroupBatchAssignResponse 是批量改组成功后的具名响应 DTO。
type itemGroupBatchAssignResponse struct {
	// Success 表示批量改组已落库。
	Success bool `json:"success"`
	// GroupID 是这些商品改组后所属的分组标识，未分组时为空串。
	GroupID string `json:"group_id"`
	// ItemCount 是本次实际改组的商品数量（去重后）。
	ItemCount int `json:"item_count"`
}

// itemGroupRenameRequest 是只改分组名称的具名请求 DTO，不携带 Agent 配置。
type itemGroupRenameRequest struct {
	// Name 是新的分组名称，必填。
	Name string `json:"name"`
}

// itemGroupResponse 是商品分组的具名响应 DTO，不包含访问令牌。
type itemGroupResponse struct {
	// ID 是分组主键。
	ID string `json:"id"`
	// Name 是分组展示名称。
	Name string `json:"name"`
	// Enabled 表示该分组是否启用 Agent 回复。
	Enabled bool `json:"enabled"`
	// EndpointURL 是分组外部 Agent 地址。
	EndpointURL string `json:"endpoint_url"`
	// TokenConfigured 表示已保存访问令牌；令牌本身永不返回。
	TokenConfigured bool `json:"token_configured"`
	// RequestTimeoutSeconds 是单次请求超时秒数。
	RequestTimeoutSeconds int `json:"request_timeout_seconds"`
	// MaxSessionSeconds 是单轮对话总时长上限秒数。
	MaxSessionSeconds int `json:"max_session_seconds"`
	// OrderContextEnabled 表示 message 事件是否携带买家在当前商品下的本地订单阶段。
	OrderContextEnabled bool `json:"order_context_enabled"`
	// Protocol 是回复协议：v1、openai、anthropic、dify 或 fastgpt。
	Protocol string `json:"protocol"`
	// Model 与 SystemPrompt 是 openai/anthropic 协议使用的模型标识和系统提示词。
	Model        string `json:"model"`
	SystemPrompt string `json:"system_prompt"`
	// ItemIDs 是分组成员商品标识列表；没有成员时为空数组。
	ItemIDs []string `json:"item_ids"`
}

// itemGroupsApplication 返回商品分组应用服务；未装配时为 nil。
func (s *Server) itemGroupsApplication() ItemGroupsPort {
	return s.applicationServiceSet().itemGroups
}

// itemGroupsOrFail 取得商品分组用例；未装配时写 503 并返回 false。
func (s *Server) itemGroupsOrFail(w http.ResponseWriter) (ItemGroupsPort, bool) {
	// port 保存已装配的商品分组用例，未装配时为 nil。
	port := s.itemGroupsApplication()
	if port == nil {
		writeErrCode(w, http.StatusServiceUnavailable, "item_group_unavailable", "商品分组功能未启用", "")
		return nil, false
	}
	return port, true
}

// newItemGroupResponse 把应用层分组摘要转换为响应 DTO。
func newItemGroupResponse(group agentreplyapp.Group) itemGroupResponse {
	// itemIDs 是成员商品标识列表；兜底为空切片保证序列化为 []。
	itemIDs := group.ItemIDs
	if itemIDs == nil {
		itemIDs = []string{}
	}
	return itemGroupResponse{
		ID: group.ID, Name: group.Name, Enabled: group.Enabled, EndpointURL: group.EndpointURL,
		TokenConfigured: group.TokenConfigured, RequestTimeoutSeconds: group.RequestTimeoutSeconds,
		MaxSessionSeconds: group.MaxSessionSeconds, OrderContextEnabled: group.OrderContextEnabled,
		Protocol: group.Protocol, Model: group.Model, SystemPrompt: group.SystemPrompt, ItemIDs: itemIDs,
	}
}

// itemGroupDraft 把请求 DTO 转换为应用层分组草稿。
func itemGroupDraft(req itemGroupRequest) agentreplyapp.GroupDraft {
	return agentreplyapp.GroupDraft{
		Name: req.Name, Enabled: req.Enabled, EndpointURL: req.EndpointURL,
		RequestTimeoutSeconds: req.RequestTimeoutSeconds, MaxSessionSeconds: req.MaxSessionSeconds,
		OrderContextEnabled: req.OrderContextEnabled, Protocol: req.Protocol, Model: req.Model,
		SystemPrompt: req.SystemPrompt, TokenAction: req.TokenAction, Token: req.Token,
	}
}

// listItemGroups 列出账号的全部商品分组（含成员）。
func (s *Server) listItemGroups(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户及会话是否存在。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// port、ok 保存商品分组用例及是否已装配。
	port, ok := s.itemGroupsOrFail(w)
	if !ok {
		return
	}
	// groups、err 保存应用服务返回的分组列表及读取错误。
	groups, err := port.List(r.Context(), userID, chi.URLParam(r, "cookie_id"))
	if err != nil {
		writeItemGroupError(w, r, err, "查询失败")
		return
	}
	// responses 保存转换后的响应 DTO 列表，初始化为空切片保证序列化为 []。
	responses := make([]itemGroupResponse, 0, len(groups))
	// group 表示当前遍历的分组摘要。
	for _, group := range groups {
		responses = append(responses, newItemGroupResponse(group))
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, responses)
}

// createItemGroup 新建商品分组并返回摘要。
func (s *Server) createItemGroup(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户及会话是否存在。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// port、ok 保存商品分组用例及是否已装配。
	port, ok := s.itemGroupsOrFail(w)
	if !ok {
		return
	}
	// req 是创建请求体。
	var req itemGroupRequest
	// decodeErr 保存请求体 JSON 解析错误；错误信息不回显请求内容。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// group、err 保存新建分组的摘要及写入错误。
	group, err := port.Create(r.Context(), userID, chi.URLParam(r, "cookie_id"), itemGroupDraft(req))
	if err != nil {
		writeItemGroupError(w, r, err, "创建失败")
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusCreated, newItemGroupResponse(group))
}

// updateItemGroup 全量更新商品分组并返回摘要。
func (s *Server) updateItemGroup(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户及会话是否存在。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// port、ok 保存商品分组用例及是否已装配。
	port, ok := s.itemGroupsOrFail(w)
	if !ok {
		return
	}
	// req 是更新请求体。
	var req itemGroupRequest
	// decodeErr 保存请求体 JSON 解析错误；错误信息不回显请求内容。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// group、err 保存更新后分组的摘要及写入错误。
	group, err := port.Update(r.Context(), userID, chi.URLParam(r, "cookie_id"), chi.URLParam(r, "group_id"), itemGroupDraft(req))
	if err != nil {
		writeItemGroupError(w, r, err, "保存失败")
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, newItemGroupResponse(group))
}

// deleteItemGroup 删除商品分组及其成员关系。
func (s *Server) deleteItemGroup(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户及会话是否存在。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// port、ok 保存商品分组用例及是否已装配。
	port, ok := s.itemGroupsOrFail(w)
	if !ok {
		return
	}
	// err 保存删除错误；分组不存在映射为 404。
	if err := port.Delete(r.Context(), userID, chi.URLParam(r, "cookie_id"), chi.URLParam(r, "group_id")); err != nil {
		writeItemGroupError(w, r, err, "删除失败")
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// setItemGroupItems 把分组成员替换为请求中的商品列表并返回摘要。
func (s *Server) setItemGroupItems(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户及会话是否存在。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// port、ok 保存商品分组用例及是否已装配。
	port, ok := s.itemGroupsOrFail(w)
	if !ok {
		return
	}
	// req 是成员替换请求体。
	var req itemGroupItemsRequest
	// decodeErr 保存请求体 JSON 解析错误；错误信息不回显请求内容。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// group、err 保存成员替换后分组的摘要及写入错误。
	group, err := port.SetItems(r.Context(), userID, chi.URLParam(r, "cookie_id"), chi.URLParam(r, "group_id"), req.ItemIDs)
	if err != nil {
		writeItemGroupError(w, r, err, "保存失败")
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, newItemGroupResponse(group))
}

// assignItemGroup 把单个商品移入指定分组，group_id 为空表示移出全部分组；
// 商品列表逐行改组使用，账号取自路径，同一商品至多属于一个分组。
func (s *Server) assignItemGroup(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户及会话是否存在。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// port、ok 保存商品分组用例及是否已装配。
	port, ok := s.itemGroupsOrFail(w)
	if !ok {
		return
	}
	// req 是单商品改组请求体。
	var req itemGroupAssignRequest
	// decodeErr 保存请求体 JSON 解析错误；错误信息不回显请求内容。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// err 保存改组错误；分组不存在映射为 404，原成员关系不变。
	if err := port.AssignItem(r.Context(), userID, chi.URLParam(r, "cookie_id"), chi.URLParam(r, "item_id"), req.GroupID); err != nil {
		writeItemGroupError(w, r, err, "保存失败")
		return
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, itemGroupAssignResponse{Success: true, GroupID: req.GroupID})
}

// assignItemsGroupBatch 把多个商品批量移入指定分组，group_id 为空表示批量移出；
// 商品页批量勾选归组使用，全部商品原子改组，分组不存在时不改变任何成员关系。
func (s *Server) assignItemsGroupBatch(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户及会话是否存在。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// port、ok 保存商品分组用例及是否已装配。
	port, ok := s.itemGroupsOrFail(w)
	if !ok {
		return
	}
	// req 是批量改组请求体。
	var req itemGroupBatchAssignRequest
	// decodeErr 保存请求体 JSON 解析错误；错误信息不回显请求内容。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// err 保存批量改组错误；分组不存在映射为 404，成员关系不变。
	if err := port.AssignItems(r.Context(), userID, chi.URLParam(r, "cookie_id"), req.ItemIDs, req.GroupID); err != nil {
		writeItemGroupError(w, r, err, "保存失败")
		return
	}
	// seen 记录已计数的商品标识，响应数量按去重后的实际改组数报告。
	seen := make(map[string]struct{}, len(req.ItemIDs))
	// rawID 表示请求中的一件原始商品标识。
	for _, rawID := range req.ItemIDs {
		seen[rawID] = struct{}{}
	}
	setNoStore(w)
	writeJSON(w, http.StatusOK, itemGroupBatchAssignResponse{Success: true, GroupID: req.GroupID, ItemCount: len(seen)})
}

// renameItemGroup 只修改分组名称，不触碰该组 Agent 配置与成员；商品页标签式管理使用。
func (s *Server) renameItemGroup(w http.ResponseWriter, r *http.Request) {
	// userID、ok 保存认证会话中的当前用户及会话是否存在。
	userID, ok := defaultReplyUserID(w, r)
	if !ok {
		return
	}
	// port、ok 保存商品分组用例及是否已装配。
	port, ok := s.itemGroupsOrFail(w)
	if !ok {
		return
	}
	// req 是改名请求体。
	var req itemGroupRenameRequest
	// decodeErr 保存请求体 JSON 解析错误；错误信息不回显请求内容。
	if decodeErr := decodeJSON(r, &req); decodeErr != nil {
		writeErrRequest(w, r, http.StatusBadRequest, "请求格式错误")
		return
	}
	// err 保存改名错误；分组不存在映射为 404。
	if err := port.Rename(r.Context(), userID, chi.URLParam(r, "cookie_id"), chi.URLParam(r, "group_id"), req.Name); err != nil {
		writeItemGroupError(w, r, err, "保存失败")
		return
	}
	writeJSON(w, http.StatusOK, operationResponse{Success: true})
}

// writeItemGroupError 将应用错误映射为统一错误信封；分组不存在单独映射为 404，
// 其余错误复用 Agent 配置的映射，错误信息不包含令牌或地址。
func writeItemGroupError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	if errors.Is(err, agentreplyapp.ErrGroupNotFound) {
		writeErrRequest(w, r, http.StatusNotFound, "商品分组不存在")
		return
	}
	writeAgentReplyError(w, r, err, fallback)
}
