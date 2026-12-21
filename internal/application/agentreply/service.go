// Package agentreply 定义账号外部 Agent 回复配置与连接测试用例及其消费者侧 Port。
// 本包不依赖 HTTP、数据库模型或具体基础设施实现；真实出站调用由适配器实现 Tester。
package agentreply

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// 以下常量是 Agent 配置允许的取值范围，范围同时受数据库 CHECK 约束保护。
const (
	// DefaultRequestTimeoutSeconds 是单次 Agent 请求的默认超时秒数。
	DefaultRequestTimeoutSeconds = 15
	// MinRequestTimeoutSeconds 与 MaxRequestTimeoutSeconds 是单次请求超时的允许区间。
	MinRequestTimeoutSeconds = 5
	MaxRequestTimeoutSeconds = 30
	// DefaultMaxSessionSeconds 是单轮对话（含轮询）的默认总时长秒数。
	DefaultMaxSessionSeconds = 120
	// MinMaxSessionSeconds 与 MaxMaxSessionSeconds 是单轮总时长的允许区间。
	MinMaxSessionSeconds = 10
	MaxMaxSessionSeconds = 300
	// MaxEndpointURLRunes 是 Agent 地址的最大字符数。
	MaxEndpointURLRunes = 2048
	// MaxTokenRunes 是访问令牌的最大字符数。
	MaxTokenRunes = 512
	// MaxModelRunes 是模型标识的最大字符数。
	MaxModelRunes = 255
	// MaxSystemPromptRunes 是系统提示词的最大字符数。
	MaxSystemPromptRunes = 2000
)

// 以下常量是回复协议取值：v1 是项目自定义的外部 Agent 协议，openai 与 anthropic 直接调用大模型接口，dify 与 fastgpt 调用工作流 Agent 平台。
const (
	// ProtocolV1 表示自定义 Agent 协议 v1；空值按此处理，兼容历史配置。
	ProtocolV1 = "v1"
	// ProtocolOpenAI 表示 OpenAI 兼容的 chat/completions 协议。
	ProtocolOpenAI = "openai"
	// ProtocolAnthropic 表示 Anthropic Messages 协议。
	ProtocolAnthropic = "anthropic"
	// ProtocolDify 表示 Dify 云端或自建应用；会话记忆由 Dify 维护。
	ProtocolDify = "dify"
	// ProtocolFastGPT 表示 FastGPT 应用；会话记忆由 FastGPT 维护。
	ProtocolFastGPT = "fastgpt"
)

// 以下常量是访问令牌写入命令，与系统敏感设置的三态保持一致。
const (
	// TokenRetain 表示保留已保存令牌；空命令按此处理。
	TokenRetain = "retain"
	// TokenReplace 表示用请求中的令牌替换已保存令牌。
	TokenReplace = "replace"
	// TokenClear 表示清空已保存令牌。
	TokenClear = "clear"
)

// 以下常量是连接测试结果的状态。
const (
	// TestStatusOK 表示 Agent 返回 2xx 且响应符合协议。
	TestStatusOK = "ok"
	// TestStatusHTTPError 表示 Agent 返回非 2xx。
	TestStatusHTTPError = "http_error"
	// TestStatusInvalidResponse 表示 Agent 返回 2xx 但响应不符合协议。
	TestStatusInvalidResponse = "invalid_response"
	// TestStatusUnreachable 表示请求未能到达 Agent（网络、超时或出站策略拒绝）。
	TestStatusUnreachable = "unreachable"
)

// ErrInvalidUser 表示调用方没有提供有效的本地用户身份。
var ErrInvalidUser = errors.New("外部 Agent 回复用户身份无效")

// ErrInvalidCookieID 表示调用方没有提供有效的账号标识。
var ErrInvalidCookieID = errors.New("外部 Agent 回复账号标识无效")

// ErrAccountNotFound 表示目标账号不存在。
var ErrAccountNotFound = errors.New("外部 Agent 回复账号不存在")

// ErrForbidden 表示目标账号存在但不属于当前用户。
var ErrForbidden = errors.New("无权操作该账号的 Agent 回复")

// ErrConfigNotFound 表示账号还没有保存过 Agent 配置，调用方按默认关闭值处理。
var ErrConfigNotFound = errors.New("外部 Agent 回复配置不存在")

// ErrInvalidInput 表示配置不满足业务约束；具体原因通过 InvalidInputError 的 Reason 提供。
var ErrInvalidInput = errors.New("外部 Agent 回复配置参数无效")

// ErrUnavailable 表示连接测试能力未装配。
var ErrUnavailable = errors.New("外部 Agent 连接测试不可用")

// InvalidInputError 携带可直接展示给用户的参数错误原因，并匹配 ErrInvalidInput。
type InvalidInputError struct {
	// Reason 是不含敏感信息的中文原因。
	Reason string
}

// Error 返回参数错误原因。
func (e *InvalidInputError) Error() string { return e.Reason }

// Is 让 errors.Is(err, ErrInvalidInput) 对所有参数错误成立。
func (e *InvalidInputError) Is(target error) bool { return target == ErrInvalidInput }

// Settings 是账号 Agent 回复配置的应用层摘要，不包含访问令牌。
type Settings struct {
	// CookieID 是配置所属账号。
	CookieID string
	// Enabled 表示是否启用 Agent 回复。
	Enabled bool
	// EndpointURL 是外部 Agent 的 http(s) 地址。
	EndpointURL string
	// TokenConfigured 表示已保存访问令牌；令牌明文永远不经过应用服务返回。
	TokenConfigured bool
	// RequestTimeoutSeconds 是单次请求超时秒数。
	RequestTimeoutSeconds int
	// MaxSessionSeconds 是单轮对话总时长上限秒数。
	MaxSessionSeconds int
	// OrderContextEnabled 表示 message 事件是否携带买家在当前商品下的本地订单阶段；默认关闭。
	OrderContextEnabled bool
	// Protocol 是回复协议，取 Protocol* 常量。
	Protocol string
	// Model 是 openai/anthropic 协议使用的模型标识；v1 协议忽略。
	Model string
	// SystemPrompt 是 openai/anthropic 协议使用的系统提示词，为空使用内置客服提示词；v1 协议忽略。
	SystemPrompt string
}

// Draft 是保存配置时调用方提交的内容。
type Draft struct {
	// Enabled 表示是否启用。
	Enabled bool
	// EndpointURL 是 Agent 地址；启用时必填。
	EndpointURL string
	// RequestTimeoutSeconds 与 MaxSessionSeconds 为 0 时使用默认值。
	RequestTimeoutSeconds int
	MaxSessionSeconds     int
	// OrderContextEnabled 是订单阶段携带开关；nil 表示调用方未提交该字段，保存时沿用已保存的值（未保存过则为关闭）。
	// 传给仓储 Save 时已由 Update 解析为非 nil。
	OrderContextEnabled *bool
	// Protocol 是回复协议；空值表示调用方未提交该字段，保存时沿用已保存的值（未保存过则为 v1）。
	Protocol string
	// Model 与 SystemPrompt 为 nil 表示调用方未提交，保存时沿用已保存的值。
	Model        *string
	SystemPrompt *string
	// TokenAction 是令牌写入命令，取 Token* 常量。
	TokenAction string
	// Token 是 TokenAction 为 replace 时提交的明文令牌，不得记录日志。
	Token string
}

// TestInput 是连接测试请求，使用表单草稿而不要求先保存。
type TestInput struct {
	// EndpointURL 是待测试的 Agent 地址。
	EndpointURL string
	// TokenAction 与 Token 的含义同 Draft；retain 时使用账号已保存的令牌。
	TokenAction string
	Token       string
	// RequestTimeoutSeconds 为 0 时使用默认值。
	RequestTimeoutSeconds int
	// Protocol 与 Model 是待测试的协议和模型；Protocol 为空按 v1 处理。
	Protocol string
	Model    string
}

// TestResult 是连接测试的非敏感诊断结果，不含响应正文和令牌。
type TestResult struct {
	// Status 取 TestStatus* 常量。
	Status string
	// StatusCode 是 Agent 的 HTTP 状态码；未到达时为 0。
	StatusCode int
	// DurationMillis 是请求耗时毫秒数。
	DurationMillis int64
	// Handled、Working 与 ReplyCount 是协议响应的概要，仅 Status 为 ok 时有意义。
	Handled    bool
	Working    bool
	ReplyCount int
}

// AccountOwnership 是账号所有权 Port 返回的非敏感结果。
type AccountOwnership struct {
	// OwnerID 是账号所属本地用户标识；账号不存在时 Port 应返回 ErrAccountNotFound。
	OwnerID int64
}

// Repository 定义 Agent 配置用例所需的最小持久化能力。
type Repository interface {
	ConfigurationRepository
	// CheckOwnership 查询账号所有者，不读取或解密任何凭证字段。
	CheckOwnership(ctx context.Context, userID int64, cookieID string) (AccountOwnership, error)
}

// ConfigurationRepository 读写已由调用方确定授权范围的配置键；账号和个人配置分别注入独立仓储，不能混用。
type ConfigurationRepository interface {
	// Get 读取配置摘要；不存在返回 ErrConfigNotFound。
	Get(ctx context.Context, cookieID string) (Settings, error)
	// Save 保存配置并按 TokenAction 处理令牌。
	Save(ctx context.Context, cookieID string, draft Draft) error
	// StoredToken 读取已保存的访问令牌明文，仅供连接测试使用；没有配置返回空串。
	StoredToken(ctx context.Context, cookieID string) (string, error)
}

// Endpoint 描述一次连接测试的出站目标，Token 是敏感值。
type Endpoint struct {
	// URL 是 Agent 地址。
	URL string
	// Token 是可选访问令牌。
	Token string
	// Timeout 是单次请求超时。
	Timeout time.Duration
	// Protocol 是回复协议；v1 发送 ping 事件，其余协议发送一次最小对话请求。
	Protocol string
	// Model 是 openai/anthropic 协议使用的模型标识。
	Model string
}

// Tester 定义发送一次 ping 事件的最小出站能力，由适配器基于协议客户端实现。
type Tester interface {
	// Ping 向 endpoint 发送 ping 并返回诊断结果；网络类失败也应编码为 TestResult 而不是 error。
	Ping(ctx context.Context, endpoint Endpoint) (TestResult, error)
}

// Service 编排 Agent 回复配置的归属校验、输入校验、读写与连接测试。
type Service struct {
	// repository 保存调用方注入的持久化 Port。
	repository Repository
	// tester 保存连接测试 Port；为空时测试返回 ErrUnavailable。
	tester Tester
	// global 是独立个人仓储的共用配置流程；旧账号专用构造器不提供个人用例。
	global *configurationService
}

// NewService 创建 Agent 回复应用服务。
func NewService(repository Repository, tester Tester) *Service {
	return &Service{repository: repository, tester: tester}
}

// Get 返回账号的 Agent 配置；没有保存过时返回默认关闭值。
func (s *Service) Get(ctx context.Context, userID int64, cookieID string) (Settings, error) {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return Settings{}, err
	}
	return (&configurationService{repository: s.repository, tester: s.tester}).Get(ctx, cookieID)
}

// configurationService 共用配置读取、输入兼容、令牌换源限制和连接测试；不承担账号或个人身份授权。
type configurationService struct {
	// repository 只处理构造时指定的配置范围，授权由外层应用服务完成。
	repository ConfigurationRepository
	// tester 复用通用 Agent 出站连接测试，不读取平台账号凭证。
	tester Tester
}

// Get 为已授权的 cookieID 配置键读取摘要；不存在时默认关闭。
func (s *configurationService) Get(ctx context.Context, cookieID string) (Settings, error) {
	// settings、err 保存读取结果；不存在时返回默认值而不是错误。
	settings, err := s.repository.Get(ctx, cookieID)
	if errors.Is(err, ErrConfigNotFound) {
		return defaultSettings(cookieID), nil
	}
	return settings, err
}

// Update 校验归属与输入后保存配置，并返回保存后的摘要。
func (s *Service) Update(ctx context.Context, userID int64, cookieID string, draft Draft) (Settings, error) {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return Settings{}, err
	}
	return (&configurationService{repository: s.repository, tester: s.tester}).Update(ctx, cookieID, draft)
}

// Update 对已授权的 cookieID 配置键执行与账号 Agent 相同的兼容补全、令牌限制和保存，返回无密钥摘要。
func (s *configurationService) Update(ctx context.Context, cookieID string, draft Draft) (Settings, error) {
	// normalized、err 保存规整后的草稿及校验错误。
	normalized, err := normalizeDraft(draft)
	if err != nil {
		return Settings{}, err
	}
	// err 表示更换地址来源却沿用已保存令牌的拒绝错误或配置读取错误。
	if err := s.requireTokenReentry(ctx, cookieID, normalized.EndpointURL, normalized.TokenAction); err != nil {
		return Settings{}, err
	}
	if normalized.OrderContextEnabled == nil || normalized.Protocol == "" || normalized.Model == nil || normalized.SystemPrompt == nil {
		// stored、err 保存已保存配置（未保存过为默认值），仅在调用方省略了字段时读取，用来沿用原值。
		stored, err := s.storedSettings(ctx, cookieID)
		if err != nil {
			return Settings{}, err
		}
		if normalized.OrderContextEnabled == nil {
			normalized.OrderContextEnabled = &stored.OrderContextEnabled
		}
		if normalized.Protocol == "" {
			normalized.Protocol = stored.Protocol
		}
		if normalized.Model == nil {
			normalized.Model = &stored.Model
		}
		if normalized.SystemPrompt == nil {
			normalized.SystemPrompt = &stored.SystemPrompt
		}
	}
	// err 表示补全后的协议、模型与提示词组合不满足业务约束。
	if err := validateProtocolFields(normalized.Enabled, normalized.Protocol, derefString(normalized.Model), derefString(normalized.SystemPrompt)); err != nil {
		return Settings{}, err
	}
	// err 表示配置持久化错误，原样返回给调用方。
	if err := s.repository.Save(ctx, cookieID, normalized); err != nil {
		return Settings{}, err
	}
	return s.Get(ctx, cookieID)
}

// Test 使用表单草稿向 Agent 发送一次 ping；retain 令牌时读取账号已保存令牌。
func (s *Service) Test(ctx context.Context, userID int64, cookieID string, input TestInput) (TestResult, error) {
	// err 表示账号标识无效、不存在或不属于当前用户的错误。
	if err := s.ensureOwned(ctx, userID, cookieID); err != nil {
		return TestResult{}, err
	}
	return (&configurationService{repository: s.repository, tester: s.tester}).Test(ctx, cookieID, input)
}

// Test 对已授权的 cookieID 配置键执行单次无买家发送的连接测试；令牌不会离开测试端口。
func (s *configurationService) Test(ctx context.Context, cookieID string, input TestInput) (TestResult, error) {
	if s.tester == nil {
		return TestResult{}, ErrUnavailable
	}
	// draft、err 复用保存时的校验，保证测试与实际运行使用同一套规则。
	draft, err := normalizeDraft(Draft{Enabled: true, EndpointURL: input.EndpointURL, RequestTimeoutSeconds: input.RequestTimeoutSeconds,
		MaxSessionSeconds: DefaultMaxSessionSeconds, TokenAction: input.TokenAction, Token: input.Token, Protocol: input.Protocol})
	if err != nil {
		return TestResult{}, err
	}
	if draft.Protocol == "" {
		draft.Protocol = ProtocolV1
	}
	// model 是去除空白后的待测试模型；测试只校验协议与模型的组合，不涉及提示词。
	model := strings.TrimSpace(input.Model)
	if err = validateProtocolFields(true, draft.Protocol, model, ""); err != nil {
		return TestResult{}, err
	}
	// token 保存本次测试使用的令牌：replace 用草稿，retain 用已保存值，clear 不带令牌。
	token := ""
	switch draft.TokenAction {
	case TokenReplace:
		token = draft.Token
	case TokenRetain:
		// err 表示更换地址来源却沿用已保存令牌的拒绝错误；已保存令牌绝不能发往未经确认的新来源。
		if err = s.requireTokenReentry(ctx, cookieID, draft.EndpointURL, draft.TokenAction); err != nil {
			return TestResult{}, err
		}
		if token, err = s.repository.StoredToken(ctx, cookieID); err != nil {
			return TestResult{}, err
		}
	}
	return s.tester.Ping(ctx, Endpoint{URL: draft.EndpointURL, Token: token, Timeout: time.Duration(draft.RequestTimeoutSeconds) * time.Second,
		Protocol: draft.Protocol, Model: model})
}

// storedSettings 返回账号已保存的配置摘要；尚未保存配置时返回默认值。
// 供未提交某些字段的旧客户端保存配置时沿用原值，避免把订单阶段开关、协议、模型或提示词意外重置。
func (s *configurationService) storedSettings(ctx context.Context, cookieID string) (Settings, error) {
	// stored、err 保存账号已保存配置的非敏感摘要及读取错误。
	stored, err := s.repository.Get(ctx, cookieID)
	if errors.Is(err, ErrConfigNotFound) {
		return defaultSettings(cookieID), nil
	}
	if err != nil {
		return Settings{}, err
	}
	if stored.Protocol == "" {
		stored.Protocol = ProtocolV1
	}
	return stored, nil
}

// derefString 返回字符串指针的值，nil 为空串。
func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// validateProtocolFields 校验协议取值，以及 openai/anthropic 协议下的模型和提示词约束。
// 只在启用时要求 openai 协议必须有模型（该协议没有默认模型）；anthropic 为空时使用默认模型。
func validateProtocolFields(enabled bool, protocol, model, systemPrompt string) error {
	switch protocol {
	case ProtocolV1, ProtocolOpenAI, ProtocolAnthropic, ProtocolDify, ProtocolFastGPT:
	default:
		return &InvalidInputError{Reason: "回复协议无效"}
	}
	switch {
	case utf8.RuneCountInString(model) > MaxModelRunes:
		return &InvalidInputError{Reason: "模型名称过长"}
	case utf8.RuneCountInString(systemPrompt) > MaxSystemPromptRunes:
		return &InvalidInputError{Reason: "系统提示词过长"}
	case enabled && protocol == ProtocolOpenAI && strings.TrimSpace(model) == "":
		return &InvalidInputError{Reason: "OpenAI 兼容协议需要填写模型名称"}
	}
	return nil
}

// requireTokenReentry 阻止已保存的访问令牌被发往新的地址来源：令牌只对保存时的协议、主机和端口有效，
// 更换来源后必须重新输入令牌或选择清除，否则拿到登录会话的人只需改地址再点“测试”就能把令牌发给自己的服务器。
// 只在命令为 retain、账号已保存令牌、新地址非空且来源与已保存地址不同时拒绝；仅修改路径或查询参数不受影响。
func (s *configurationService) requireTokenReentry(ctx context.Context, cookieID, endpointURL, tokenAction string) error {
	if tokenAction != TokenRetain || endpointURL == "" {
		return nil
	}
	// stored、err 保存账号已保存配置的非敏感摘要；没有配置说明也没有令牌，无需限制。
	stored, err := s.repository.Get(ctx, cookieID)
	if errors.Is(err, ErrConfigNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if stored.TokenConfigured && endpointOrigin(stored.EndpointURL) != endpointOrigin(endpointURL) {
		return &InvalidInputError{Reason: "更换 Agent 地址的协议、域名或端口后，需要重新输入访问令牌（或选择清除令牌）"}
	}
	return nil
}

// endpointOrigin 返回地址的来源（协议、小写主机、端口）；省略的默认端口会补全，路径和查询参数不参与比较。
// 无法解析的地址返回空串，与任何合法来源都不相等。
func endpointOrigin(rawURL string) string {
	// parsed、err 保存地址解析结果及格式错误。
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	// scheme、port 是小写协议与补全默认端口后的端口。
	scheme, port := strings.ToLower(parsed.Scheme), parsed.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return scheme + "://" + strings.ToLower(parsed.Hostname()) + ":" + port
}

// defaultSettings 返回账号尚未配置时的默认关闭配置。
func defaultSettings(cookieID string) Settings {
	return Settings{CookieID: cookieID, RequestTimeoutSeconds: DefaultRequestTimeoutSeconds, MaxSessionSeconds: DefaultMaxSessionSeconds, Protocol: ProtocolV1}
}

// normalizeDraft 补默认值、规整空白并校验取值范围；启用时必须有合法地址。
func normalizeDraft(draft Draft) (Draft, error) {
	draft.EndpointURL = strings.TrimSpace(draft.EndpointURL)
	draft.Token = strings.TrimSpace(draft.Token)
	draft.TokenAction = strings.TrimSpace(draft.TokenAction)
	draft.Protocol = strings.ToLower(strings.TrimSpace(draft.Protocol))
	if draft.Model != nil {
		// trimmed 是去除首尾空白后的模型标识，用于长度与必填校验。
		trimmed := strings.TrimSpace(*draft.Model)
		draft.Model = &trimmed
	}
	if draft.SystemPrompt != nil {
		// trimmed 是去除首尾空白后的系统提示词，用于长度校验。
		trimmed := strings.TrimSpace(*draft.SystemPrompt)
		draft.SystemPrompt = &trimmed
	}
	if draft.RequestTimeoutSeconds == 0 {
		draft.RequestTimeoutSeconds = DefaultRequestTimeoutSeconds
	}
	if draft.MaxSessionSeconds == 0 {
		draft.MaxSessionSeconds = DefaultMaxSessionSeconds
	}
	switch draft.TokenAction {
	case "":
		draft.TokenAction = TokenRetain
	case TokenRetain, TokenReplace, TokenClear:
	default:
		return Draft{}, &InvalidInputError{Reason: "访问令牌命令无效"}
	}
	switch {
	case draft.RequestTimeoutSeconds < MinRequestTimeoutSeconds || draft.RequestTimeoutSeconds > MaxRequestTimeoutSeconds:
		return Draft{}, &InvalidInputError{Reason: "单次请求超时需在 5 到 30 秒之间"}
	case draft.MaxSessionSeconds < MinMaxSessionSeconds || draft.MaxSessionSeconds > MaxMaxSessionSeconds:
		return Draft{}, &InvalidInputError{Reason: "单轮对话总时长需在 10 到 300 秒之间"}
	case draft.MaxSessionSeconds < draft.RequestTimeoutSeconds:
		return Draft{}, &InvalidInputError{Reason: "单轮对话总时长不能小于单次请求超时"}
	case utf8.RuneCountInString(draft.EndpointURL) > MaxEndpointURLRunes:
		return Draft{}, &InvalidInputError{Reason: "Agent 地址过长"}
	case utf8.RuneCountInString(draft.Token) > MaxTokenRunes:
		return Draft{}, &InvalidInputError{Reason: "访问令牌过长"}
	case draft.TokenAction == TokenReplace && draft.Token == "":
		return Draft{}, &InvalidInputError{Reason: "替换访问令牌时令牌不能为空"}
	case draft.Enabled && draft.EndpointURL == "":
		return Draft{}, &InvalidInputError{Reason: "启用 Agent 回复前请填写 Agent 地址"}
	}
	if draft.EndpointURL != "" {
		// reason 是地址格式问题的中文说明；空串表示地址合法。
		if reason := endpointProblem(draft.EndpointURL); reason != "" {
			return Draft{}, &InvalidInputError{Reason: reason}
		}
	}
	return draft, nil
}

// endpointProblem 返回地址格式问题；空串表示地址合法。
func endpointProblem(rawURL string) string {
	// parsed、err 保存地址解析结果及格式错误。
	parsed, err := url.Parse(rawURL)
	switch {
	case err != nil || parsed.Hostname() == "":
		return "Agent 地址无效"
	case parsed.Scheme != "http" && parsed.Scheme != "https":
		return "Agent 地址只支持 http 或 https"
	case parsed.User != nil:
		return "Agent 地址不能包含账号密码，请使用访问令牌"
	}
	return ""
}

// validateUser 检查应用服务依赖和用户身份，避免无效请求进入 Port。
func (s *Service) validateUser(userID int64) error {
	if s == nil || s.repository == nil {
		return errors.New("外部 Agent 回复 repository 未初始化")
	}
	if userID <= 0 {
		return ErrInvalidUser
	}
	return nil
}

// ensureOwned 统一执行账号标识校验和非敏感所有权判断。
func (s *Service) ensureOwned(ctx context.Context, userID int64, cookieID string) error {
	// err 表示服务依赖未装配或用户身份无效的错误。
	if err := s.validateUser(userID); err != nil {
		return err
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
