// Package cards 定义卡券 CRUD 用例、业务模型和消费者侧持久化 Port。
// 本包不依赖 HTTP、数据库模型或其他基础设施实现。
package cards

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"xianyu-go/internal/money"
	"xianyu-go/internal/textenc"
)

// ErrInvalidUser 表示调用方未提供有效的用户身份。
var ErrInvalidUser = errors.New("卡券用户身份无效")

// ErrInvalidCardID 表示调用方未提供有效的卡券组标识。
var ErrInvalidCardID = errors.New("卡券ID无效")

// ErrNotFound 表示卡券组不存在。
var ErrNotFound = errors.New("卡券不存在")

// ErrForbidden 表示卡券组存在但不属于当前用户。
var ErrForbidden = errors.New("无权操作该卡密组")

// ErrDataStockChanged 表示编辑期间库存已被自动发货或其他操作修改，旧快照不得覆盖当前库存。
var ErrDataStockChanged = errors.New("库存已被自动发货或其他操作更新，请刷新后重新编辑")

// InUseError 表示卡券仍被自动化规则引用而拒绝删除；Error 返回值可直接展示给用户。
type InUseError struct {
	// ActiveRules 是用户可见的引用规则数。
	ActiveRules int
	// DeletedRules 是已随商品删除但仍保留执行记录的引用规则数。
	DeletedRules int
}

// Error 按两类引用分别给出可操作的处理提示。
func (e *InUseError) Error() string {
	// parts 依次收集非零引用类别的提示。
	var parts []string
	if e.ActiveRules > 0 {
		parts = append(parts, fmt.Sprintf("该卡密仍被 %d 条自动化规则引用，请先在自动化规则中移除", e.ActiveRules))
	}
	if e.DeletedRules > 0 {
		parts = append(parts, fmt.Sprintf("有 %d 条已随商品删除的规则仍有待处理运行引用该卡密，请在自动化规则页的“需要人工处理”中终止后再删除（进行中的运行可能需要几分钟才会出现）", e.DeletedRules))
	}
	return strings.Join(parts, "；")
}

// ErrNotDataType 表示只有 data 类型卡券组允许追加逐行卡密。
var ErrNotDataType = errors.New("只有 data（批量卡密）类型支持追加卡密")

// ValidationError 表示卡券输入不满足稳定的业务约束。
type ValidationError struct {
	// Message 是可由 HTTP 边界直接展示的稳定校验提示，不包含基础设施细节。
	Message string
}

// Error 返回卡券业务校验提示。
func (e *ValidationError) Error() string {
	if e == nil {
		return "卡券输入校验失败"
	}
	return e.Message
}

// RestrictedError 表示受限身份请求了只允许浏览器会话执行的卡券操作；Message 可直接展示给调用方。
type RestrictedError struct {
	// Message 是稳定的拒绝原因，不含卡密或配置内容。
	Message string
}

// Error 返回拒绝原因。
func (e *RestrictedError) Error() string { return e.Message }

// restrictedAPICard 返回受限身份操作 API 卡的拒绝错误。
func restrictedAPICard() error {
	return &RestrictedError{Message: "访问令牌不能创建、修改或删除 API 类型卡密组，请在网页中操作"}
}

// validateRestrictedWrite 校验受限身份的整体覆盖写入：拒绝 API 类型，并要求显式提交 enabled，避免静默停用。
func validateRestrictedWrite(draft Draft) error {
	if !draft.Restricted {
		return nil
	}
	if draft.Type == "api" {
		return restrictedAPICard()
	}
	// 非 API 卡上的请求配置会在日后改为 API 类型时被沿用，因此受限身份不得写入。
	if draft.APIConfig != "" {
		return &RestrictedError{Message: "访问令牌不能提交 api_config"}
	}
	if !draft.EnabledSet {
		return &ValidationError{Message: "缺少 enabled：卡密组写入是整体覆盖，请提交完整对象"}
	}
	return nil
}

// validateRestrictedUpdate 在读到现有卡券组后校验受限身份的更新。
// existing 是归属已校验的现有记录；改变库存卡类型会清空未售卡密，覆盖库存必须携带读取时的快照。
func validateRestrictedUpdate(existing Card, draft Draft) error {
	if !draft.Restricted {
		return nil
	}
	if existing.Type == "api" {
		return restrictedAPICard()
	}
	// err 是与现有记录无关的写入约束错误。
	if err := validateRestrictedWrite(draft); err != nil {
		return err
	}
	if existing.Type != "data" {
		return nil
	}
	if draft.Type != "data" {
		return &RestrictedError{Message: "访问令牌不能改变 data 类型卡密组的类型（会清空未售出的库存），请在网页中操作"}
	}
	if draft.DataContentSet && !draft.ExpectedDataContentSet {
		return &ValidationError{Message: "访问令牌修改库存时必须同时提交 expected_data_content（读取时的库存原文）"}
	}
	return nil
}

// Card 是应用层使用的完整卡券组模型，与数据库行和 HTTP DTO 解耦。
type Card struct {
	// ID 是卡券组的持久化标识。
	ID int64
	// Name 是用户可见的卡券组名称。
	Name string
	// Type 是 text、data、image 或历史兼容的 api 类型。
	Type string
	// APIConfig 是 API 卡券的规范化 JSON 配置；敏感请求模板由仓储加密保存。
	APIConfig string
	// APIConfigSummary 是普通卡券查询可见的 API 配置摘要，不含请求头、参数或密钥。
	APIConfigSummary *APIConfigSummary
	// TextContent 是 text 类型自动发货时发送的文本内容。
	TextContent string
	// DataContent 是 data 类型尚未消费的逐行卡密库存。
	DataContent string
	// ImageURL 是 image 类型自动发货时发送的图片地址。
	ImageURL string
	// LibraryImageID 是 image 类型引用的图片库图片主键；与 ImageURL 互斥，0 表示未使用。
	LibraryImageID int64
	// Description 是用户维护的卡券组说明。
	Description string
	// Enabled 表示自动化规则是否可以使用该卡券组。
	Enabled bool
	// DelaySeconds 是自动发货前的延迟秒数，范围为 0 到 3600。
	DelaySeconds int
	// IsMultiSpec 表示卡券组是否只匹配指定商品规格。
	IsMultiSpec bool
	// SpecName 是多规格匹配使用的规格名称。
	SpecName string
	// SpecValue 是多规格匹配使用的规格值。
	SpecValue string
	// UserID 是拥有该卡券组的本地用户标识。
	UserID int64
	// SoldCount 是该卡密组已确认售出的记录数，只在查询时由售出台账填充，写入时忽略。
	SoldCount int64
	// UnitCostCents 是卡密组单位成本（分），0 表示未设置；售出时快照到售出台账，用于成本与毛利统计。
	UnitCostCents int64
}

// Draft 是创建或更新卡券组时允许提交的业务字段。
type Draft struct {
	// Name 是用户可见的卡券组名称。
	Name string
	// Type 是 text、data、image 或历史兼容的 api 类型。
	Type string
	// APIConfig 是 API 卡券的规范化 JSON 配置。
	APIConfig string
	// TextContent 是 text 类型必须提供的非空发货内容。
	TextContent string
	// DataContent 是 data 类型必须提供的非空逐行库存。
	DataContent string
	// DataContentSet 表示请求是否明确提交了库存正文；省略时 data 元数据更新保留现有库存。
	DataContentSet bool
	// ExpectedDataContent 是编辑者打开弹窗时看到的库存快照，用于检测编辑期间被自动发货消费的库存。
	ExpectedDataContent string
	// ExpectedDataContentSet 表示请求是否提交了库存快照；未提交的历史客户端保持无条件覆盖语义。
	ExpectedDataContentSet bool
	// ImageURL 是 image 类型的远程图片地址；与 LibraryImageID 二选一。
	ImageURL string
	// LibraryImageID 是 image 类型引用的图片库图片主键；与 ImageURL 二选一，0 表示未使用。
	LibraryImageID int64
	// Description 是用户维护的卡券组说明。
	Description string
	// Enabled 表示保存后是否允许自动化规则使用该卡券组。
	Enabled bool
	// DelaySeconds 是自动发货前的延迟秒数，范围为 0 到 3600。
	DelaySeconds int
	// IsMultiSpec 表示卡券组是否只匹配指定商品规格。
	IsMultiSpec bool
	// IsMultiSpecSet 表示请求是否明确提交了多规格开关；未提交时更新应保留旧值。
	IsMultiSpecSet bool
	// SpecName 是多规格匹配使用的规格名称。
	SpecName string
	// SpecNameSet 表示请求是否明确提交了规格名称；未提交时更新应保留旧值。
	SpecNameSet bool
	// SpecValue 是多规格匹配使用的规格值。
	SpecValue string
	// SpecValueSet 表示请求是否明确提交了规格值；未提交时更新应保留旧值。
	SpecValueSet bool
	// SoldCount 是该卡密组已确认售出的记录数，只在查询时由售出台账填充，写入时忽略。
	SoldCount int64
	// UnitCost 是用户填写的单位成本（元，最多两位小数）；空字符串表示 0。
	UnitCost string
	// UnitCostSet 表示请求是否明确提交了单位成本；未提交时更新保留旧值、创建为 0。
	UnitCostSet bool
	// unitCostCents 是服务校验 UnitCost 后得到的分值，仅由服务内部设置后写入持久化模型。
	unitCostCents int64
	// DescriptionSet、DelaySecondsSet 表示请求是否明确提交了说明与延迟秒数；受限身份省略时沿用现有值。
	DescriptionSet, DelaySecondsSet bool
	// EnabledSet 表示请求是否明确提交了启用状态。
	EnabledSet bool
	// Restricted 表示调用方是受限身份（访问令牌）：不得触碰 API 卡、不得改变库存卡类型，且须提交完整的关键字段。
	Restricted bool
}

// Repository 定义卡券 CRUD 用例所需的最小持久化能力。
type Repository interface {
	// ListForUser 按稳定顺序返回指定用户拥有的全部卡券组。
	ListForUser(ctx context.Context, userID int64) ([]Card, error)
	// Get 按标识读取卡券组；资源缺失时返回 ErrNotFound。
	Get(ctx context.Context, cardID int64) (Card, error)
	// GetFull 仅供更新时读取需要保留的敏感 API 模板，调用方不得将结果作为普通响应返回。
	GetFull(ctx context.Context, cardID int64) (Card, error)
	// Create 持久化已校验且带所有者的卡券组，并返回新标识。
	Create(ctx context.Context, card Card) (int64, error)
	// Update 覆盖指定卡券组的可编辑字段，但不得改变所有者。
	Update(ctx context.Context, card Card) error
	// UpdateIfDataUnchanged 仅在当前库存仍等于 expectedData 时覆盖 data 卡券，返回是否写入。
	UpdateIfDataUnchanged(ctx context.Context, card Card, expectedData string) (bool, error)
	// UpdateDataMetadata 只更新 data 卡券元数据并保留并发变化的库存正文。
	UpdateDataMetadata(ctx context.Context, card Card) error
	// Delete 删除指定卡券组及数据库约束允许级联清理的关联数据。
	Delete(ctx context.Context, cardID int64) error
	// AppendData 向 data 类型卡券组追加逐行卡密，并返回新增行数。
	AppendData(ctx context.Context, cardID int64, content string) (int, error)
	// RemoveData 从用户的 data 卡券组未售库存删除指定卡密，返回实际删除的行数；不影响售出台账。
	RemoveData(ctx context.Context, userID, cardID int64, lines []string) (int, error)
	// SaleCounts 返回用户每个卡密组已确认售出的记录数，键为卡密组标识。
	SaleCounts(ctx context.Context, userID int64) (map[int64]int64, error)
	// ListSaleRecords 按已规范化的条件分页读取售出记录，必须以 userID 隔离。
	ListSaleRecords(ctx context.Context, userID int64, query SaleListQuery) (SalePage, error)
	// AllSaleRecords 按售出先后返回卡密组的全部售出记录，供导出使用。
	AllSaleRecords(ctx context.Context, userID, cardID int64) ([]SaleRecord, error)
	// SaleRecordsByOrder 返回用户名下某订单已发出的全部卡密（不限发出账号），按发出顺序排列。
	SaleRecordsByOrder(ctx context.Context, userID int64, orderID string) ([]SaleRecord, error)
	// RecordManualSale 在一个事务内扣除库存并写入已售台账，返回记录标识以及是否从库存移除。
	RecordManualSale(ctx context.Context, sale ManualSale) (int64, bool, error)
	// UpdateSaleCost 修改用户某条售出记录的成本（分）并留痕；记录不存在时返回 ErrSaleRecordNotFound。
	UpdateSaleCost(ctx context.Context, userID, cardID, recordID, costCents int64) error
	// PreviewSaleCosts 汇总批量修正会命中的记录，不做修改。
	PreviewSaleCosts(ctx context.Context, scope SaleCostScope) (SaleCostSummary, error)
	// ApplySaleCosts 修正范围内的成本并留痕；指纹与预览不一致时返回 ErrSaleCostChanged；返回范围内的记录数。
	ApplySaleCosts(ctx context.Context, scope SaleCostScope, costCents int64, fingerprint string) (int, error)
}

// Service 编排卡券输入校验、用户归属和 CRUD 持久化。
type Service struct {
	// repository 保存卡券用例依赖的窄持久化 Port。
	repository Repository
}

// NewService 创建卡券应用服务；空仓储会在调用时返回明确装配错误。
func NewService(repository Repository) *Service {
	return &Service{repository: repository}
}

// List 查询 userID 拥有的全部卡券组；仓储错误原样返回。
func (s *Service) List(ctx context.Context, userID int64) ([]Card, error) {
	// err 表示用户身份或应用仓储未满足执行条件的错误。
	if err := s.validateUser(userID); err != nil {
		return nil, err
	}
	// cards、err 保存用户的卡券组及读取错误。
	cards, err := s.repository.ListForUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	// counts、countErr 保存每个卡密组已售数量及读取错误。
	counts, countErr := s.repository.SaleCounts(ctx, userID)
	if countErr != nil {
		return nil, countErr
	}
	for /* index 是卡券组在列表中的位置 */ index := range cards {
		cards[index].SoldCount = counts[cards[index].ID]
	}
	return cards, nil
}

// Get 查询 cardID 并校验其属于 userID；不存在、越权和仓储故障使用不同错误语义。
func (s *Service) Get(ctx context.Context, userID, cardID int64) (Card, error) {
	// err 表示用户身份或应用仓储未满足执行条件的错误。
	if err := s.validateUser(userID); err != nil {
		return Card{}, err
	}
	// card、err 保存已通过归属校验的卡券组。
	card, err := s.ownedCard(ctx, userID, cardID)
	if err != nil {
		return Card{}, err
	}
	// counts、countErr 保存已售数量及读取错误。
	counts, countErr := s.repository.SaleCounts(ctx, userID)
	if countErr != nil {
		return Card{}, countErr
	}
	card.SoldCount = counts[card.ID]
	return card, nil
}

// ExistsOwned 判断卡券组是否属于指定用户；基础设施错误与越权错误仍返回给调用方区分处理。
func (s *Service) ExistsOwned(ctx context.Context, userID, cardID int64) (bool, error) {
	// err 表示用户身份、卡券标识或归属查询错误。
	if err := s.validateUser(userID); err != nil {
		return false, err
	}
	if cardID <= 0 {
		return false, ErrInvalidCardID
	}
	// _, err 丢弃非敏感卡券详情，只保留归属判断结果。
	if _, err := s.ownedCard(ctx, userID, cardID); err != nil {
		return false, err
	}
	return true, nil
}

// Create 校验 draft 并以 userID 为所有者创建卡券组，返回新标识。
func (s *Service) Create(ctx context.Context, userID int64, draft Draft) (int64, error) {
	// err 表示用户身份或应用仓储未满足执行条件的错误。
	if err := s.validateUser(userID); err != nil {
		return 0, err
	}
	// restrictedErr 表示受限身份的写入约束错误。
	if restrictedErr := validateRestrictedWrite(draft); restrictedErr != nil {
		return 0, restrictedErr
	}
	if draft.Type == "api" {
		// normalized、normalizeErr 是新建 API 卡配置的规范化结果和校验错误。
		normalized, normalizeErr := normalizeAPIConfig(draft.APIConfig, "")
		if normalizeErr != nil {
			return 0, &ValidationError{Message: normalizeErr.Error()}
		}
		draft.APIConfig = normalized
	}
	// costErr 表示单位成本格式或范围错误。
	if costErr := resolveUnitCost(&draft, 0); costErr != nil {
		return 0, costErr
	}
	// err 表示卡券草稿未满足类型、内容或延迟范围约束的校验错误。
	if err := validateDraft(draft); err != nil {
		return 0, err
	}
	return s.repository.Create(ctx, cardFromDraft(0, userID, draft))
}

// Update 校验 draft 和所有权后更新 cardID；API 配置未提交的敏感模板会保留原值。
func (s *Service) Update(ctx context.Context, userID, cardID int64, draft Draft) error {
	// err 表示用户身份或应用仓储未满足执行条件的错误。
	if err := s.validateUser(userID); err != nil {
		return err
	}
	// existing 是已经通过当前用户归属校验的卡券组。
	existing, err := s.ownedCardFull(ctx, userID, cardID)
	if err != nil {
		return err
	}
	// restrictedErr 表示受限身份的更新约束错误。
	if restrictedErr := validateRestrictedUpdate(existing, draft); restrictedErr != nil {
		return restrictedErr
	}
	if draft.Restricted {
		// 受限身份省略的说明与延迟沿用现有值，避免整体覆盖把延时发货变成立即发货。
		if !draft.DescriptionSet {
			draft.Description = existing.Description
		}
		if !draft.DelaySecondsSet {
			draft.DelaySeconds = existing.DelaySeconds
		}
	}
	if draft.Type == "api" {
		// normalized、normalizeErr 合并脱敏编辑请求与数据库中未展示的旧模板。
		normalized, normalizeErr := normalizeAPIConfig(draft.APIConfig, existing.APIConfig)
		if normalizeErr != nil {
			return &ValidationError{Message: normalizeErr.Error()}
		}
		draft.APIConfig = normalized
	}
	// costErr 表示单位成本格式或范围错误；未提交时沿用现有成本。
	if costErr := resolveUnitCost(&draft, existing.UnitCostCents); costErr != nil {
		return costErr
	}
	if draft.Type == existing.Type {
		// 未明确提交的多规格字段沿用现有值，避免普通编辑把匹配条件清空。
		if !draft.IsMultiSpecSet {
			draft.IsMultiSpec = existing.IsMultiSpec
		}
		if !draft.SpecNameSet {
			draft.SpecName = existing.SpecName
		}
		if !draft.SpecValueSet {
			draft.SpecValue = existing.SpecValue
		}
	}
	if draft.Type == "data" && existing.Type == "data" && !draft.DataContentSet {
		// err 表示数据卡元数据校验错误；库存正文由数据库保留，不参与本次更新。
		if err := validateDataMetadataDraft(draft); err != nil {
			return err
		}
		// metadataCard 保存不携带库存正文的元数据更新模型。
		metadataCard := cardFromDraft(existing.ID, existing.UserID, draft)
		return s.repository.UpdateDataMetadata(ctx, metadataCard)
	}
	// err 表示卡券草稿未满足类型、内容或延迟范围约束的校验错误。
	if err := validateDraft(draft); err != nil {
		return err
	}
	if existing.Type == "data" && draft.ExpectedDataContentSet {
		// updated、updateErr 保存库存快照守卫更新结果；未命中说明编辑期间库存已被消费或修改。
		updated, updateErr := s.repository.UpdateIfDataUnchanged(ctx, cardFromDraft(existing.ID, existing.UserID, draft), draft.ExpectedDataContent)
		if updateErr != nil {
			return updateErr
		}
		if !updated {
			return ErrDataStockChanged
		}
		return nil
	}
	return s.repository.Update(ctx, cardFromDraft(existing.ID, existing.UserID, draft))
}

// validateDataMetadataDraft 校验数据卡元数据字段，允许库存已经耗尽时继续改名或切换状态。
func validateDataMetadataDraft(draft Draft) error {
	if draft.Name == "" || draft.Type != "data" {
		return &ValidationError{Message: "名称和类型不能为空"}
	}
	if draft.DelaySeconds < 0 || draft.DelaySeconds > 3600 {
		return &ValidationError{Message: "延时发货必须在 0 到 3600 秒之间"}
	}
	return nil
}

// Delete 校验 cardID 归属后删除卡券组；删除仓储错误（含 *InUseError）原样返回。
func (s *Service) Delete(ctx context.Context, userID, cardID int64) error {
	// err 表示用户身份或应用仓储未满足执行条件的错误。
	if err := s.validateUser(userID); err != nil {
		return err
	}
	// err 表示卡券不存在、越权或读取卡券时的基础设施错误。
	if _, err := s.ownedCard(ctx, userID, cardID); err != nil {
		return err
	}
	return s.repository.Delete(ctx, cardID)
}

// DeleteRestricted 供受限身份删除卡券组：归属校验之外拒绝删除 API 卡，因为受限身份无法重建其配置。
func (s *Service) DeleteRestricted(ctx context.Context, userID, cardID int64) error {
	// err 表示调用方身份无效。
	if err := s.validateUser(userID); err != nil {
		return err
	}
	// card、err 是归属已校验的现有卡券组及查询错误。
	card, err := s.ownedCard(ctx, userID, cardID)
	if err != nil {
		return err
	}
	if card.Type == "api" {
		return restrictedAPICard()
	}
	return s.repository.Delete(ctx, cardID)
}

// AppendData 校验卡券归属和类型后追加逐行库存，拒绝空内容和越权操作。
func (s *Service) AppendData(ctx context.Context, userID, cardID int64, content string) (int, error) {
	// err 表示用户身份或应用仓储未满足执行条件的错误。
	if err := s.validateUser(userID); err != nil {
		return 0, err
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return 0, &ValidationError{Message: "内容为空"}
	}
	// card、err 保存已通过当前用户归属校验的卡券组及读取错误。
	card, err := s.ownedCard(ctx, userID, cardID)
	if err != nil {
		return 0, err
	}
	if card.Type != "data" {
		return 0, ErrNotDataType
	}
	return s.repository.AppendData(ctx, cardID, content)
}

// RemoveData 校验卡券归属和类型后批量删除未售卡密。lines 是逐条卡密明文，空行忽略；
// 返回实际删除的行数，以及提交时已不在库存（例如刚被发出）的条数。
func (s *Service) RemoveData(ctx context.Context, userID, cardID int64, lines []string) (removed, missing int, err error) {
	// userErr 表示用户身份或应用仓储未满足执行条件的错误。
	if userErr := s.validateUser(userID); userErr != nil {
		return 0, 0, userErr
	}
	// targets 是去掉空行后的待删除卡密；重复内容保留，表示要删除多行。
	targets := make([]string, 0, len(lines))
	// line 是当前待整理的提交行。
	for _, line := range lines {
		if textenc.TrimLine(line) != "" {
			targets = append(targets, line)
		}
	}
	if len(targets) == 0 {
		return 0, 0, &ValidationError{Message: "请选择要删除的卡密"}
	}
	// card、cardErr 保存已通过归属校验的卡券组及读取错误。
	card, cardErr := s.ownedCard(ctx, userID, cardID)
	if cardErr != nil {
		return 0, 0, cardErr
	}
	if card.Type != "data" {
		return 0, 0, &ValidationError{Message: "只有 data（批量卡密）类型支持删除未售卡密"}
	}
	removed, err = s.repository.RemoveData(ctx, userID, cardID, targets)
	if err != nil {
		return 0, 0, err
	}
	return removed, len(targets) - removed, nil
}

// validateUser 检查应用服务及用户身份是否具备执行卡券用例的条件。
func (s *Service) validateUser(userID int64) error {
	if s == nil || s.repository == nil {
		return errors.New("卡券 repository 未初始化")
	}
	if userID <= 0 {
		return ErrInvalidUser
	}
	return nil
}

// ownedCard 读取 cardID 并验证 userID 所有权，不将数据库故障降级为资源缺失。
func (s *Service) ownedCard(ctx context.Context, userID, cardID int64) (Card, error) {
	if cardID <= 0 {
		return Card{}, ErrInvalidCardID
	}
	// card 是持久化层返回的完整卡券组。
	card, err := s.repository.Get(ctx, cardID)
	if err != nil {
		return Card{}, err
	}
	if card.UserID != userID {
		return Card{}, ErrForbidden
	}
	return card, nil
}

// ownedCardFull 读取更新所需的完整卡券配置并验证所有权，敏感内容只在应用内部短暂流转。
func (s *Service) ownedCardFull(ctx context.Context, userID, cardID int64) (Card, error) {
	if cardID <= 0 {
		return Card{}, ErrInvalidCardID
	}
	// card 是更新保留敏感模板所需的完整卡券记录。
	card, err := s.repository.GetFull(ctx, cardID)
	if err != nil {
		return Card{}, err
	}
	if card.UserID != userID {
		return Card{}, ErrForbidden
	}
	return card, nil
}

// validateDraft 校验类型、必填内容和延迟范围，保持创建与更新使用同一套规则。
func validateDraft(draft Draft) error {
	if draft.Name == "" || draft.Type == "" {
		return &ValidationError{Message: "名称和类型不能为空"}
	}
	switch draft.Type {
	case "text", "data", "image", "api":
	default:
		return &ValidationError{Message: "类型必须为 text、data、image 或 api"}
	}
	if draft.DelaySeconds < 0 || draft.DelaySeconds > 3600 {
		return &ValidationError{Message: "延时发货必须在 0 到 3600 秒之间"}
	}
	switch draft.Type {
	case "text":
		if strings.TrimSpace(draft.TextContent) == "" {
			return &ValidationError{Message: "文本卡密内容不能为空"}
		}
	case "data":
		if strings.TrimSpace(draft.DataContent) == "" {
			return &ValidationError{Message: "数据卡密内容不能为空"}
		}
	case "image":
		if draft.LibraryImageID < 0 || (draft.LibraryImageID > 0 && strings.TrimSpace(draft.ImageURL) != "") {
			return &ValidationError{Message: "图片卡密只能选择图片库图片或填写 URL 之一"}
		}
		if draft.LibraryImageID > 0 {
			return nil
		}
		// imageURL、err 分别保存规范化后的远程图片地址和 URL 解析错误。
		imageURL, err := url.Parse(strings.TrimSpace(draft.ImageURL))
		if strings.TrimSpace(draft.ImageURL) == "" {
			return &ValidationError{Message: "图片卡密需要选择图片库图片或填写 URL"}
		}
		if err != nil || imageURL.Hostname() == "" || imageURL.User != nil || (imageURL.Scheme != "http" && imageURL.Scheme != "https") {
			return &ValidationError{Message: "图片卡密 URL 必须是 HTTP(S) 地址"}
		}
	case "api":
		if strings.TrimSpace(draft.APIConfig) == "" {
			return &ValidationError{Message: "API 卡密配置不能为空"}
		}
	}
	return nil
}

// cardFromDraft 把已校验输入与不可由请求覆盖的标识、所有者组合为持久化模型。
func cardFromDraft(cardID, userID int64, draft Draft) Card {
	return Card{
		ID: cardID, Name: draft.Name, Type: draft.Type, APIConfig: draft.APIConfig,
		TextContent: draft.TextContent, DataContent: draft.DataContent, ImageURL: draft.ImageURL, LibraryImageID: draft.LibraryImageID,
		Description: draft.Description, Enabled: draft.Enabled, DelaySeconds: draft.DelaySeconds,
		IsMultiSpec: draft.IsMultiSpec, SpecName: draft.SpecName, SpecValue: draft.SpecValue, UserID: userID,
		UnitCostCents: draft.unitCostCents,
	}
}

// resolveUnitCost 校验 draft.UnitCost 并写入分值；未提交时使用 fallbackCents（更新沿用旧值，创建为 0）。
// 空字符串表示 0；格式必须为非负、最多两位小数，且不超过单笔订单金额上限。
func resolveUnitCost(draft *Draft, fallbackCents int64) error {
	if !draft.UnitCostSet {
		draft.unitCostCents = fallbackCents
		return nil
	}
	// cents、err 是换算后的分值及校验错误。
	cents, err := parseUnitCost(draft.UnitCost)
	if err != nil {
		return err
	}
	draft.unitCostCents = cents
	return nil
}

// parseUnitCost 把用户填写的成本（元）换算为分；空白表示 0，格式或范围不合法时返回 ValidationError。
func parseUnitCost(value string) (int64, error) {
	// raw 是去除空白后的成本文本。
	raw := strings.TrimSpace(value)
	if raw == "" {
		return 0, nil
	}
	// cents、err 是换算后的分值及格式错误。
	cents, err := money.ParseYuanToCents(raw)
	if err != nil || cents > money.MaxOrderAmountCents {
		return 0, &ValidationError{Message: "成本单价必须是 0 到 10000000 之间、最多两位小数的金额"}
	}
	return cents, nil
}
