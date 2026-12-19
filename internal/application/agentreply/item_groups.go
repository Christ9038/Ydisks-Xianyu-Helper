package agentreply

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

// 以下常量是商品分组的输入上限，与数据库列宽保持一致或更严格。
const (
	// MaxGroupNameRunes 是分组名称的最大字符数。
	MaxGroupNameRunes = 64
	// MaxGroupItems 是单个分组可包含的商品数量上限，防止一次请求写入无界成员关系。
	MaxGroupItems = 1000
	// MaxItemIDRunes 是单个商品标识的最大字符数。
	MaxItemIDRunes = 255
)

// ErrGroupNotFound 表示目标分组不存在或不属于该账号；两者对调用方不可区分。
var ErrGroupNotFound = errors.New("商品分组不存在")

// Group 是商品分组的应用层摘要：分组共用的 Agent 配置与成员商品，不包含访问令牌。
type Group struct {
	// ID 是分组主键。
	ID string
	// CookieID 是分组所属账号。
	CookieID string
	// Name 是分组展示名称。
	Name string
	// Enabled 表示该分组是否启用 Agent 回复；未启用或未填地址时命中商品回退账号级配置。
	Enabled bool
	// EndpointURL 是分组外部 Agent 的 http(s) 地址。
	EndpointURL string
	// TokenConfigured 表示已保存访问令牌；令牌明文永远不经过应用服务返回。
	TokenConfigured bool
	// RequestTimeoutSeconds 是单次请求超时秒数。
	RequestTimeoutSeconds int
	// MaxSessionSeconds 是单轮对话总时长上限秒数。
	MaxSessionSeconds int
	// OrderContextEnabled 表示 message 事件是否携带买家在当前商品下的本地订单阶段。
	OrderContextEnabled bool
	// Protocol 是回复协议，取 Protocol* 常量。
	Protocol string
	// Model 是 openai/anthropic 协议使用的模型标识；v1 协议忽略。
	Model string
	// SystemPrompt 是 openai/anthropic 协议使用的系统提示词，为空使用内置客服提示词；v1 协议忽略。
	SystemPrompt string
	// ItemIDs 是分组成员商品标识列表；没有成员时为空切片。
	ItemIDs []string
}

// GroupDraft 是创建或全量更新商品分组时调用方提交的内容。
// 与账号级 Draft 不同，这里是完整表单语义：未提交的字段按零值保存，不沿用已保存值。
type GroupDraft struct {
	// Name 是分组展示名称，必填。
	Name string
	// Enabled 表示是否启用；启用时 EndpointURL 必填。
	Enabled bool
	// EndpointURL 是分组 Agent 地址。
	EndpointURL string
	// RequestTimeoutSeconds 与 MaxSessionSeconds 为 0 时使用默认值。
	RequestTimeoutSeconds int
	MaxSessionSeconds     int
	// OrderContextEnabled 是订单阶段携带开关。
	OrderContextEnabled bool
	// Protocol 是回复协议；空值按 v1 处理。
	Protocol string
	// Model 与 SystemPrompt 是 openai/anthropic 协议使用的模型标识和系统提示词。
	Model        string
	SystemPrompt string
	// TokenAction 是令牌写入命令，取 Token* 常量；空值按 retain 处理。
	TokenAction string
	// Token 是 TokenAction 为 replace 时提交的明文令牌，不得记录日志。
	Token string
}

// GroupRepository 定义商品分组用例所需的最小持久化能力。
type GroupRepository interface {
	// CheckOwnership 查询账号所有者，不读取或解密任何凭证字段。
	CheckOwnership(ctx context.Context, userID int64, cookieID string) (AccountOwnership, error)
	// ListGroups 返回账号的全部商品分组（含成员）。
	ListGroups(ctx context.Context, cookieID string) ([]Group, error)
	// GetGroup 读取单个分组摘要（含成员）；不存在返回 ErrGroupNotFound。
	GetGroup(ctx context.Context, cookieID, groupID string) (Group, error)
	// CreateGroup 新建分组并返回摘要；令牌按 draft.TokenAction 处理。
	CreateGroup(ctx context.Context, cookieID string, draft GroupDraft) (Group, error)
	// UpdateGroup 全量更新分组并返回摘要；不存在返回 ErrGroupNotFound。
	UpdateGroup(ctx context.Context, cookieID, groupID string, draft GroupDraft) (Group, error)
	// DeleteGroup 删除分组及其成员关系；不存在返回 ErrGroupNotFound。
	DeleteGroup(ctx context.Context, cookieID, groupID string) error
	// SetGroupItems 把分组成员替换为 itemIDs（商品可从其他分组移入）并返回摘要；不存在返回 ErrGroupNotFound。
	SetGroupItems(ctx context.Context, cookieID, groupID string, itemIDs []string) (Group, error)
	// AssignGroupItem 把单个商品移入指定分组，groupID 为空表示移出全部分组；分组不存在返回 ErrGroupNotFound。
	AssignGroupItem(ctx context.Context, cookieID, itemID, groupID string) error
	// AssignGroupItems 把多个商品批量移入指定分组，groupID 为空表示批量移出；分组不存在返回 ErrGroupNotFound 且不改任何成员。
	AssignGroupItems(ctx context.Context, cookieID string, itemIDs []string, groupID string) error
	// RenameGroup 只修改分组名称，不触碰 Agent 配置与成员；不存在返回 ErrGroupNotFound。
	RenameGroup(ctx context.Context, cookieID, groupID, name string) error
}

// GroupService 编排商品分组的归属校验、输入校验与增删改；Agent 配置校验与账号级配置共用同一套规则。
type GroupService struct {
	// repository 保存调用方注入的持久化 Port。
	repository GroupRepository
}

// NewGroupService 创建商品分组应用服务。
func NewGroupService(repository GroupRepository) *GroupService {
	return &GroupService{repository: repository}
}

// List 返回账号的全部商品分组（含成员）；没有分组时返回空切片。
func (s *GroupService) List(ctx context.Context, userID int64, cookieID string) ([]Group, error) {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return nil, err
	}
	return s.repository.ListGroups(ctx, cookieID)
}

// Create 校验归属与输入后新建分组，并返回摘要。
func (s *GroupService) Create(ctx context.Context, userID int64, cookieID string, draft GroupDraft) (Group, error) {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return Group{}, err
	}
	// normalized、err 保存规整后的草稿及校验错误。
	normalized, err := normalizeGroupDraft(draft)
	if err != nil {
		return Group{}, err
	}
	return s.repository.CreateGroup(ctx, cookieID, normalized)
}

// Update 校验归属与输入后全量更新分组，并返回摘要。
// 与账号级配置相同：已保存令牌只对保存时的地址来源有效，更换来源且 retain 令牌时拒绝，
// 防止拿到登录会话的人改地址把令牌发往自己的服务器。
func (s *GroupService) Update(ctx context.Context, userID int64, cookieID, groupID string, draft GroupDraft) (Group, error) {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return Group{}, err
	}
	// normalized、err 保存规整后的草稿及校验错误。
	normalized, err := normalizeGroupDraft(draft)
	if err != nil {
		return Group{}, err
	}
	if normalized.TokenAction == TokenRetain && normalized.EndpointURL != "" {
		// stored、err 保存分组已保存的非敏感摘要；不存在时直接返回 ErrGroupNotFound。
		stored, err := s.repository.GetGroup(ctx, cookieID, groupID)
		if err != nil {
			return Group{}, err
		}
		if stored.TokenConfigured && endpointOrigin(stored.EndpointURL) != endpointOrigin(normalized.EndpointURL) {
			return Group{}, &InvalidInputError{Reason: "更换 Agent 地址的协议、域名或端口后，需要重新输入访问令牌（或选择清除令牌）"}
		}
	}
	return s.repository.UpdateGroup(ctx, cookieID, groupID, normalized)
}

// Delete 删除分组及其成员关系。
func (s *GroupService) Delete(ctx context.Context, userID int64, cookieID, groupID string) error {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return err
	}
	return s.repository.DeleteGroup(ctx, cookieID, groupID)
}

// SetItems 把分组成员替换为 itemIDs 并返回摘要；商品标识去空白、去重后写入，
// 列表中的商品若属于其他分组会被移入本分组，空列表表示清空成员。
func (s *GroupService) SetItems(ctx context.Context, userID int64, cookieID, groupID string, itemIDs []string) (Group, error) {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return Group{}, err
	}
	// normalized、err 保存规整后的商品标识列表及校验错误。
	normalized, err := normalizeItemIDs(itemIDs)
	if err != nil {
		return Group{}, err
	}
	return s.repository.SetGroupItems(ctx, cookieID, groupID, normalized)
}

// AssignItem 把单个商品移入指定分组，groupID 为空表示移出全部分组（未分组）。
// 供商品列表逐行改组使用；分组不存在或不属于该账号时返回 ErrGroupNotFound，原成员关系不变。
func (s *GroupService) AssignItem(ctx context.Context, userID int64, cookieID, itemID, groupID string) error {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return err
	}
	// normalized、err 保存规整后的单商品标识列表及校验错误；复用成员列表的格式规则。
	normalized, err := normalizeItemIDs([]string{itemID})
	if err != nil {
		return err
	}
	groupID = strings.TrimSpace(groupID)
	if utf8.RuneCountInString(groupID) > MaxItemIDRunes {
		return &InvalidInputError{Reason: "分组标识过长"}
	}
	return s.repository.AssignGroupItem(ctx, cookieID, normalized[0], groupID)
}

// AssignItems 把多个商品批量移入指定分组，groupID 为空表示批量移出全部分组（未分组）。
// 供商品页批量勾选归组使用；商品标识去空白、去重，空列表是参数错误，
// 分组不存在或不属于该账号时返回 ErrGroupNotFound 且不改变任何成员关系。
func (s *GroupService) AssignItems(ctx context.Context, userID int64, cookieID string, itemIDs []string, groupID string) error {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return err
	}
	// normalized、err 保存规整后的商品标识列表及校验错误。
	normalized, err := normalizeItemIDs(itemIDs)
	if err != nil {
		return err
	}
	if len(normalized) == 0 {
		return &InvalidInputError{Reason: "请选择要归组的商品"}
	}
	groupID = strings.TrimSpace(groupID)
	if utf8.RuneCountInString(groupID) > MaxItemIDRunes {
		return &InvalidInputError{Reason: "分组标识过长"}
	}
	return s.repository.AssignGroupItems(ctx, cookieID, normalized, groupID)
}

// Rename 只修改分组名称，不触碰该组 Agent 配置与成员；供商品页标签式管理重命名使用。
func (s *GroupService) Rename(ctx context.Context, userID int64, cookieID, groupID, name string) error {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return &InvalidInputError{Reason: "请填写分组名称"}
	case utf8.RuneCountInString(name) > MaxGroupNameRunes:
		return &InvalidInputError{Reason: "分组名称过长"}
	}
	return s.repository.RenameGroup(ctx, cookieID, strings.TrimSpace(groupID), name)
}

// ensureOwned 统一执行账号标识校验和非敏感所有权判断，语义与 Service.ensureOwned 一致。
func (s *GroupService) ensureOwned(ctx context.Context, userID int64, cookieID string) error {
	if s == nil || s.repository == nil {
		return errors.New("商品分组 repository 未初始化")
	}
	if userID <= 0 {
		return ErrInvalidUser
	}
	if cookieID == "" {
		return ErrInvalidCookieID
	}
	// ownership 保存 Port 返回的账号所有者信息，不包含 Cookie 或登录秘密。
	ownership, err := s.repository.CheckOwnership(ctx, userID, cookieID)
	if err != nil {
		return err
	}
	if ownership.OwnerID != userID {
		return ErrForbidden
	}
	return nil
}

// normalizeGroupDraft 规整分组草稿并校验：名称必填，Agent 配置复用账号级 normalizeDraft
// 与 validateProtocolFields，保证分组与账号级配置使用同一套取值范围与协议规则。
func normalizeGroupDraft(draft GroupDraft) (GroupDraft, error) {
	draft.Name = strings.TrimSpace(draft.Name)
	switch {
	case draft.Name == "":
		return GroupDraft{}, &InvalidInputError{Reason: "请填写分组名称"}
	case utf8.RuneCountInString(draft.Name) > MaxGroupNameRunes:
		return GroupDraft{}, &InvalidInputError{Reason: "分组名称过长"}
	}
	// orderContext、model、systemPrompt 是传给 normalizeDraft 的指针字段副本；
	// 分组是完整表单语义，始终提交具体值，不沿用已保存值。
	orderContext, model, systemPrompt := draft.OrderContextEnabled, draft.Model, draft.SystemPrompt
	// normalized、err 保存账号级校验规整后的 Agent 配置及校验错误。
	normalized, err := normalizeDraft(Draft{
		Enabled: draft.Enabled, EndpointURL: draft.EndpointURL,
		RequestTimeoutSeconds: draft.RequestTimeoutSeconds, MaxSessionSeconds: draft.MaxSessionSeconds,
		OrderContextEnabled: &orderContext, Protocol: draft.Protocol, Model: &model, SystemPrompt: &systemPrompt,
		TokenAction: draft.TokenAction, Token: draft.Token,
	})
	if err != nil {
		return GroupDraft{}, err
	}
	if normalized.Protocol == "" {
		normalized.Protocol = ProtocolV1
	}
	// err 表示协议、模型与提示词组合不满足业务约束。
	if err := validateProtocolFields(normalized.Enabled, normalized.Protocol, derefString(normalized.Model), derefString(normalized.SystemPrompt)); err != nil {
		return GroupDraft{}, err
	}
	return GroupDraft{
		Name: draft.Name, Enabled: normalized.Enabled, EndpointURL: normalized.EndpointURL,
		RequestTimeoutSeconds: normalized.RequestTimeoutSeconds, MaxSessionSeconds: normalized.MaxSessionSeconds,
		OrderContextEnabled: orderContext, Protocol: normalized.Protocol,
		Model: derefString(normalized.Model), SystemPrompt: derefString(normalized.SystemPrompt),
		TokenAction: normalized.TokenAction, Token: normalized.Token,
	}, nil
}

// normalizeItemIDs 去除商品标识首尾空白并去重（保持首次出现顺序）；
// 空标识、过长标识或数量超上限时返回参数错误。
func normalizeItemIDs(itemIDs []string) ([]string, error) {
	if len(itemIDs) > MaxGroupItems {
		return nil, &InvalidInputError{Reason: "单个分组的商品数量过多"}
	}
	// seen 记录已出现的商品标识，用于去重。
	seen := make(map[string]struct{}, len(itemIDs))
	// normalized 保存规整后的商品标识列表，初始化为空切片保证非 nil。
	normalized := make([]string, 0, len(itemIDs))
	// raw 表示当前遍历的原始商品标识。
	for _, raw := range itemIDs {
		// itemID 是去除首尾空白后的商品标识。
		itemID := strings.TrimSpace(raw)
		switch {
		case itemID == "":
			return nil, &InvalidInputError{Reason: "商品标识不能为空"}
		case utf8.RuneCountInString(itemID) > MaxItemIDRunes:
			return nil, &InvalidInputError{Reason: "商品标识过长"}
		}
		// ok 表示该商品标识是否已出现过；重复项直接跳过。
		if _, ok := seen[itemID]; ok {
			continue
		}
		seen[itemID] = struct{}{}
		normalized = append(normalized, itemID)
	}
	return normalized, nil
}
