// Package chat 提供聊天历史等 HTTP 用例所需的应用层编排，不依赖 HTTP 或数据库模型。
package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ErrInvalidInput 表示聊天历史查询缺少必要的非敏感标识。
var ErrInvalidInput = errors.New("聊天历史查询参数无效")

// ErrSessionUnavailable 表示会话清理、归属或身份持久化端口未装配。
var ErrSessionUnavailable = errors.New("聊天会话服务未启用")

// ErrSubscriptionUnavailable 表示实时聊天事件订阅端口尚未装配。
var ErrSubscriptionUnavailable = errors.New("聊天实时订阅服务未启用")

// ErrRefreshUnavailable 表示聊天平台刷新端口尚未装配。
var ErrRefreshUnavailable = errors.New("聊天刷新服务未启用")

// ErrRefreshPersist 表示平台刷新成功但本地聊天历史持久化失败。
var ErrRefreshPersist = errors.New("聊天刷新结果保存失败")

// ErrSessionForbidden 表示当前用户不拥有目标聊天账号。
var ErrSessionForbidden = errors.New("无权访问聊天账号")

// ErrChatSessionNotFound 表示指定账号下不存在可操作的聊天会话。
var ErrChatSessionNotFound = errors.New("聊天会话不存在")

// Message 是聊天历史用例对外暴露的非敏感消息模型。
type Message struct {
	// ID 是本地消息主键。
	ID int64
	// AccountID 是消息所属账号标识，不包含账号凭证。
	AccountID string
	// ChatID 是平台聊天会话标识。
	ChatID string
	// MessageKey 是消息幂等键。
	MessageKey string
	// Direction 是消息方向，例如 incoming 或 outgoing。
	Direction string
	// SenderID 是平台发送者标识。
	SenderID string
	// SenderName 是发送者展示名称。
	SenderName string
	// MessageType 是消息内容类型。
	MessageType string
	// Content 是文本或媒体地址，不包含平台凭证。
	Content string
	// MediaDuration 是语音消息的秒级时长；非语音或平台未提供时为零。
	MediaDuration int64
	// Status 是消息投递状态。
	Status string
	// ReadStatus 是平台确认的读取状态；值为 2 表示对方已读，其他值表示尚未确认。
	ReadStatus int
	// ReadAt 是平台确认对方已读的 Unix 毫秒时间戳；零值表示尚未收到回执。
	ReadAt int64
	// SentAt 是消息发送时间的 Unix 毫秒时间戳，与平台消息时间及本地清空截止线使用同一单位。
	SentAt int64
}

// Session 是聊天历史用例使用的会话摘要，不包含 Cookie 或其他秘密。
type Session struct {
	// Handoff 仅在本地会话列表或显式切换响应中携带，其他消息响应不读取门禁。
	Handoff *Handoff
	// AccountID 是会话所属账号标识。
	AccountID string
	// ChatID 是平台聊天会话标识。
	ChatID string
	// PeerUserID 是当前账号之外的会话对端平台标识，可能是买家或卖家。
	PeerUserID string
	// PeerName 是会话对端展示名称。
	PeerName string
	// PeerAvatar 是会话对端头像地址。
	PeerAvatar string
	// AccountRole 是当前账号在 RoleItemID 对应商品会话中的角色。
	AccountRole string
	// BuyerUserID 是已确认的买家平台标识；角色未知时为空。
	BuyerUserID string
	// SellerUserID 是已确认的卖家平台标识；角色未知时为空。
	SellerUserID string
	// RoleItemID 是角色结论绑定的商品标识。
	RoleItemID string
	// RoleSource 是角色结论的非敏感证据来源。
	RoleSource string
	// ItemID 是会话关联商品标识。
	ItemID string
	// ItemTitle 是会话关联商品标题。
	ItemTitle string
	// ItemImageURL 是会话关联商品主图的公开地址。
	ItemImageURL string
	// LastMessage 是最近消息摘要。
	LastMessage string
	// LastMessageAt 是最近消息时间的 Unix 毫秒时间戳，与平台会话摘要时间保持一致。
	LastMessageAt int64
	// UnreadCount 是当前会话未读消息数量。
	UnreadCount int
}

// Identity 是平台身份查询返回的非敏感展示信息。
type Identity struct {
	// PeerName 是平台返回的会话对端展示名称。
	PeerName string
	// PeerAvatar 是平台返回的会话对端头像地址。
	PeerAvatar string
}

// IdentityResolver 定义聊天应用获取平台会话展示身份的最小能力。
// 凭证读取、平台请求和凭证刷新均由适配器内部完成，应用层只接收展示字段。
type IdentityResolver interface {
	// Resolve 根据账号和聊天会话查询非敏感的对端展示身份。
	Resolve(ctx context.Context, accountID, chatID string) (Identity, error)
}

// Event 是实时聊天推送使用的非敏感应用层事件模型。
type Event struct {
	// Type 表示事件类别，例如 message.created。
	Type string `json:"type"`
	// Message 保存事件关联的聊天消息；非消息事件可以为空。
	Message *Message `json:"message,omitempty"`
	// Session 保存事件关联的会话摘要；无会话信息时为空。
	Session *Session `json:"session,omitempty"`
}

// SubscriptionProvider 定义实时聊天订阅所需的最小能力。
type SubscriptionProvider interface {
	// Subscribe 按用户归属订阅实时事件，并返回幂等取消函数。
	Subscribe(ctx context.Context, userID int64) (<-chan Event, func(), error)
}

// ConversationPage 是平台联系人刷新后返回的非敏感分页结果。
type ConversationPage struct {
	// HasMore 表示平台是否还存在更早的联系人页。
	HasMore bool
	// NextCursor 保存下一次联系人刷新使用的平台游标。
	NextCursor int64
}

// HistoryPage 是平台聊天历史刷新后返回的非敏感分页结果。
type HistoryPage struct {
	// Messages 保存已写入本地仓储的聊天消息。
	Messages []Message
	// Session 保存当前会话的非敏感摘要。
	Session Session
	// HasMore 表示平台是否还存在更早的消息页。
	HasMore bool
	// NextCursor 保存下一次历史刷新使用的平台游标。
	NextCursor int64
}

// RefreshProvider 定义聊天平台刷新和本地落库所需的最小适配能力。
// 原始平台响应、运行时实例和数据库模型均由适配器持有，不进入 Server。
type RefreshProvider interface {
	// RefreshConversations 拉取并保存指定账号的联系人页。
	RefreshConversations(context.Context, string, int64, int) (ConversationPage, error)
	// RefreshHistory 拉取并保存指定会话的消息页。
	RefreshHistory(context.Context, string, string, int64, int, Session) (HistoryPage, error)
}

// PlatformReadReporter 定义将本地已读动作尽力同步到平台运行时的最小能力。
// 该端口不读取凭证，未装配时调用保持无副作用。
type PlatformReadReporter interface {
	// ReportRead 上报指定会话的已读消息标识；调用方可将失败记录为诊断但不得回滚本地状态。
	ReportRead(context.Context, string, string, []map[string]any) error
}

// Page 是聊天历史查询的分页结果。
type Page struct {
	// Messages 是按时间正序排列的当前页消息。
	Messages []Message
	// Session 是当前会话摘要；找不到摘要时保持零值。
	Session Session
	// HasMore 表示是否可能还有更早消息。
	HasMore bool
}

// SessionCursor 是聊天会话本地键集分页的应用层排序键。
// 它只包含非敏感的展示排序字段，可由 HTTP 传输层编码为不透明游标。
type SessionCursor struct {
	// LastMessageAt 是上一页最后一条会话的最后消息毫秒时间戳。
	LastMessageAt int64
	// ChatID 是同一时间戳下保证排序稳定的会话标识。
	ChatID string
}

// SessionPage 是聊天会话本地分页的应用层结果。
type SessionPage struct {
	// Sessions 是当前页经过用户归属隔离的会话摘要。
	Sessions []Session
	// HasMore 表示本地缓存中是否仍有下一页。
	HasMore bool
	// NextCursor 是下一页使用的键集排序键；没有下一页时为 nil。
	NextCursor *SessionCursor
}

// Repository 定义聊天历史用例需要的最小持久化能力。
type Repository interface {
	// ListMessages 按用户归属查询指定账号和会话的消息。
	ListMessages(ctx context.Context, userID int64, accountID, chatID string, beforeID int64, limit int) ([]Message, error)
	// ListSessions 按用户归属查询账号的会话摘要。
	ListSessions(ctx context.Context, userID int64, accountID string, limit int) ([]Session, error)
	// ListSessionPage 按用户归属读取账号本地会话的稳定键集分页页面。
	ListSessionPage(ctx context.Context, userID int64, accountID string, cursor *SessionCursor, limit int) (SessionPage, error)
}

// SessionRepository 定义会话列表之外的清理、身份写入和账号归属能力。
type SessionRepository interface {
	// Repository 提供聊天消息和会话列表查询能力。
	Repository
	// DeleteEmptySessions 删除指定账号中没有有效消息的空会话壳。
	DeleteEmptySessions(ctx context.Context, accountID string) error
	// UpdateSessionIdentity 更新会话对端的展示名称和头像。
	UpdateSessionIdentity(ctx context.Context, accountID, chatID, peerUserID, peerName, peerAvatar string) error
	// ExistsOwned 判断账号是否归属于指定用户，只返回存在性，不返回敏感字段。
	ExistsOwned(ctx context.Context, userID int64, accountID string) (bool, error)
	// MarkRead 将指定用户拥有的会话未读数归零。
	MarkRead(ctx context.Context, userID int64, accountID, chatID string) error
}

// SessionDeletionRepository 定义用户删除会话所需的最小归属与原子清空能力。
type SessionDeletionRepository interface {
	// ExistsOwned 只判断账号是否归属于当前用户，不读取或解密平台凭证。
	ExistsOwned(ctx context.Context, userID int64, accountID string) (bool, error)
	// HideAndClearSession 原子隐藏会话并物理清空展示消息；false 表示当前用户范围内不存在该会话。
	HideAndClearSession(ctx context.Context, userID int64, accountID, chatID string, clearedAt int64) (bool, error)
}

// SessionLookupRepository 定义发送类用例所需的精确会话归属查询。
type SessionLookupRepository interface {
	// FindSession 返回当前用户在指定账号下的可见会话；不存在时返回仓储错误。
	FindSession(ctx context.Context, userID int64, accountID, chatID string) (Session, error)
}

// ReadMessageIDResolver 定义旧版聊天关联标识解析需要的最小诊断查询能力。
type ReadMessageIDResolver interface {
	// FindInboundParsedJSONContaining 返回可能包含旧关联标识的有限已解密入站诊断帧。
	FindInboundParsedJSONContaining(ctx context.Context, accountID, fragment string, limit int) ([]string, error)
}

// Service 编排聊天历史查询，不持有 HTTP 请求或数据库连接。
type Service struct {
	// handoffs 是构造后只读的账号运行时门禁端口，状态不在应用层复制保存。
	handoffs HandoffProvider
	// repository 保存由调用方注入的最小持久化端口。
	repository Repository
	// outgoing 保存实时发送用例的本地消息写入端口。
	outgoing OutgoingRepository
	// senders 保存按账号解析在线发送实例的端口。
	senders SenderProvider
	// uploader 保存图片上传的平台适配端口。
	uploader ImageUploader
	// imageDownloader 负责把自动回复等 URL 图片转换为消息页面可复用的内存图片输入。
	imageDownloader ImageURLDownloader
	// libraryImages 负责按发送账号的所有者读取图片库图片；未装配时图片库图片回复不可用。
	libraryImages LibraryImageReader
	// identityResolver 保存平台身份查询端口，凭证只在适配器内部短暂存在。
	identityResolver IdentityResolver
	// subscription 保存实时事件订阅端口；平台和领域实现不会泄露到 HTTP 层。
	subscription SubscriptionProvider
	// refresh 保存平台聊天刷新端口；原始响应只在适配器内部解析和持久化。
	refresh RefreshProvider
	// readReporter 保存可选的平台已读上报端口，本地已读持久化不依赖该外部动作。
	readReporter PlatformReadReporter
	// itemCatalog 保存个人会话商品查询端口，凭证和平台响应由适配器封装。
	itemCatalog ChatItemCatalog
	// sessionOperations 按账号和会话串行化人工发送与本地删除，不影响不同会话或后台自动化。
	sessionOperations *sessionOperationGate
	// identityFailureMu 保护 identityFailures；只做内存读写，不得在持有期间发起平台 I/O。
	identityFailureMu sync.Mutex
	// identityFailures 记录“账号+会话”最近一次身份查询失败时间，冷却期内不再重试，防止聊天页轮询放大为批量平台请求。
	identityFailures map[string]time.Time
}

// New 创建聊天历史应用服务；空端口会导致构造结果不可用。
func New(repository Repository) *Service {
	return &Service{repository: repository, sessionOperations: newSessionOperationGate()}
}

// NewWithIdentity 创建支持平台会话身份补全的聊天应用服务。
func NewWithIdentity(repository Repository, resolver IdentityResolver) *Service {
	return &Service{repository: repository, identityResolver: resolver, sessionOperations: newSessionOperationGate()}
}

// ListStoredMessages 查询当前用户有权访问的本地聊天历史。
// userID 用于归属过滤，accountID/chatID 定位账号和会话，beforeID 控制向更早消息翻页，limit 控制页大小；
// 返回的 Page 只含非敏感消息和会话摘要，底层端口错误原样返回。
func (s *Service) ListStoredMessages(ctx context.Context, userID int64, accountID, chatID string, beforeID int64, limit int) (Page, error) {
	accountID = strings.TrimSpace(accountID)
	chatID = strings.TrimSpace(chatID)
	if s == nil || s.repository == nil || userID <= 0 || accountID == "" || chatID == "" {
		return Page{}, ErrInvalidInput
	}
	// messages 保存按用户归属过滤后的聊天消息。
	messages, err := s.repository.ListMessages(ctx, userID, accountID, chatID, beforeID, limit)
	if err != nil {
		return Page{}, err
	}
	// session 保存当前会话摘要；查询失败时保持零值。
	var session Session
	// sessions 和 sessionErr 保存会话摘要列表及其查询错误；摘要失败不影响消息结果。
	if sessions, sessionErr := s.repository.ListSessions(ctx, userID, accountID, 500); sessionErr == nil {
		// candidate 保存当前遍历到的会话摘要。
		for _, candidate := range sessions {
			if candidate.ChatID == chatID {
				session = candidate
				break
			}
		}
	}
	return Page{Messages: messages, Session: session, HasMore: len(messages) == limit}, nil
}

// ListSessions 查询当前用户有权访问的账号会话摘要。
func (s *Service) ListSessions(ctx context.Context, userID int64, accountID string, limit int) ([]Session, error) {
	accountID = strings.TrimSpace(accountID)
	if s == nil || s.repository == nil || userID <= 0 || accountID == "" {
		return nil, ErrInvalidInput
	}
	// sessions 和 err 保存带用户归属的会话摘要及查询错误。
	sessions, err := s.repository.ListSessions(ctx, userID, accountID, limit)
	if err != nil {
		return nil, err
	}
	return sessions, nil
}

// ListSessionPage 查询当前用户有权访问的账号本地会话键集分页结果。
func (s *Service) ListSessionPage(ctx context.Context, userID int64, accountID string, cursor *SessionCursor, limit int) (SessionPage, error) {
	accountID = strings.TrimSpace(accountID)
	if s == nil || s.repository == nil || userID <= 0 || accountID == "" {
		return SessionPage{}, ErrInvalidInput
	}
	if cursor != nil && strings.TrimSpace(cursor.ChatID) == "" {
		return SessionPage{}, ErrInvalidInput
	}
	// page 和 pageErr 保存归属过滤后的本地会话页面及其查询错误。
	page, pageErr := s.repository.ListSessionPage(ctx, userID, accountID, cursor, limit)
	if pageErr != nil {
		return SessionPage{}, pageErr
	}
	return page, nil
}

// FindSession 查询指定账号下的单个会话；找不到时返回零值且不视为错误。
func (s *Service) FindSession(ctx context.Context, userID int64, accountID, chatID string) (Session, error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return Session{}, ErrInvalidInput
	}
	// sessions 和 err 保存会话摘要列表及查询错误。
	sessions, err := s.ListSessions(ctx, userID, accountID, 500)
	if err != nil {
		return Session{}, err
	}
	// session 保存匹配到的会话摘要。
	var session Session
	// candidate 表示当前遍历到的会话摘要。
	for _, candidate := range sessions {
		if candidate.ChatID == chatID {
			session = candidate
			break
		}
	}
	return session, nil
}

// ResolveReadMessageID 将旧版实时消息关联标识转换为闲鱼已读接口要求的 PNM 标识。
func (s *Service) ResolveReadMessageID(ctx context.Context, accountID, chatID, messageID string) string {
	// legacyID 保存去除空白后的待迁移消息关联标识。
	legacyID := strings.TrimSpace(messageID)
	if legacyID == "" || strings.HasSuffix(legacyID, ".PNM") || s == nil || s.repository == nil {
		return legacyID
	}
	// resolver 保存仓储实现的可选诊断帧查询能力。
	resolver, ok := s.repository.(ReadMessageIDResolver)
	if !ok {
		return ""
	}
	// values、err 保存可能匹配旧标识的诊断 JSON 及读取错误。
	values, err := resolver.FindInboundParsedJSONContaining(ctx, accountID, legacyID, 20)
	if err != nil {
		return ""
	}
	// value 保存当前待解析的诊断 JSON。
	for _, value := range values {
		// decoded 保存当前诊断帧反序列化后的动态结构。
		var decoded any
		if json.Unmarshal([]byte(value), &decoded) != nil {
			continue
		}
		// platformID 保存当前诊断帧中解析出的平台 PNM 标识。
		if platformID := FindPlatformMessageID(decoded, chatID, legacyID); platformID != "" {
			return platformID
		}
	}
	return ""
}

// FindPlatformMessageID 在已解密的实时消息结构中定位与旧关联标识对应的 PNM 标识。
func FindPlatformMessageID(value any, chatID, legacyID string) string {
	// walk 递归检查嵌套 map、数组和嵌入 JSON 文本。
	var walk func(any) string
	walk = func(current any) string {
		// typed 保存当前动态节点按容器类别断言后的值。
		switch typed := current.(type) {
		case map[string]any:
			// payload、ok 保存协议第 10 段及其存在标识。
			if payload, ok := typed["10"]; ok && readValueContainsID(payload, legacyID) {
				// candidate 保存当前协议节点提供的平台消息标识。
				candidate := strings.TrimSpace(fmt.Sprint(typed["3"]))
				if strings.HasSuffix(candidate, ".PNM") {
					// currentChatID 保存协议节点所属的聊天会话标识。
					currentChatID := strings.TrimSuffix(strings.TrimSpace(fmt.Sprint(typed["2"])), "@goofish")
					if currentChatID == "" || currentChatID == chatID {
						return candidate
					}
				}
			}
			// child 保存当前 map 的嵌套协议节点。
			for _, child := range typed {
				// candidate 保存递归解析得到的候选 PNM 标识。
				if candidate := walk(child); candidate != "" {
					return candidate
				}
			}
		case []any:
			// child 保存当前数组中的嵌套协议节点。
			for _, child := range typed {
				// candidate 保存递归解析得到的候选 PNM 标识。
				if candidate := walk(child); candidate != "" {
					return candidate
				}
			}
		case string:
			// nested 保存嵌入 JSON 文本反序列化后的结构。
			var nested any
			if json.Unmarshal([]byte(typed), &nested) == nil {
				return walk(nested)
			}
		}
		return ""
	}
	return walk(value)
}

// readValueContainsID 判断嵌套诊断字段是否保存了指定旧关联标识。
func readValueContainsID(value any, legacyID string) bool {
	// typed 保存当前动态节点按容器类别断言后的值。
	switch typed := value.(type) {
	case map[string]any:
		// key、child 保存当前字段名及其嵌套值。
		for key, child := range typed {
			if (strings.EqualFold(key, "messageId") || strings.EqualFold(key, "message_id")) && strings.TrimSpace(fmt.Sprint(child)) == legacyID {
				return true
			}
			if readValueContainsID(child, legacyID) {
				return true
			}
		}
	case []any:
		// child 保存当前数组中的嵌套值。
		for _, child := range typed {
			if readValueContainsID(child, legacyID) {
				return true
			}
		}
	case string:
		// nested 保存嵌入 JSON 文本反序列化后的结构。
		var nested any
		if json.Unmarshal([]byte(typed), &nested) == nil {
			return readValueContainsID(nested, legacyID)
		}
	}
	return false
}

// CleanupEmptySessions 清理平台分页产生的无效空会话壳。
func (s *Service) CleanupEmptySessions(ctx context.Context, accountID string) error {
	accountID = strings.TrimSpace(accountID)
	if s == nil || s.repository == nil || accountID == "" {
		return ErrInvalidInput
	}
	// repository 保存支持会话维护操作的窄端口。
	repository, ok := s.repository.(SessionRepository)
	if !ok {
		return ErrSessionUnavailable
	}
	return repository.DeleteEmptySessions(ctx, accountID)
}

// OwnsAccount 查询当前用户是否拥有指定账号，不读取或解密账号凭证。
func (s *Service) OwnsAccount(ctx context.Context, userID int64, accountID string) (bool, error) {
	accountID = strings.TrimSpace(accountID)
	if s == nil || s.repository == nil || userID <= 0 || accountID == "" {
		return false, ErrInvalidInput
	}
	// repository 保存支持账号归属查询的窄端口。
	repository, ok := s.repository.(SessionRepository)
	if !ok {
		return false, ErrSessionUnavailable
	}
	return repository.ExistsOwned(ctx, userID, accountID)
}

// MarkRead 将当前用户拥有的指定会话标记为已读；底层端口只接收非敏感标识。
func (s *Service) MarkRead(ctx context.Context, userID int64, accountID, chatID string) error {
	accountID = strings.TrimSpace(accountID)
	chatID = strings.TrimSpace(chatID)
	if s == nil || s.repository == nil || userID <= 0 || accountID == "" || chatID == "" {
		return ErrInvalidInput
	}
	// repository 保存支持会话已读更新的窄端口。
	repository, ok := s.repository.(SessionRepository)
	if !ok {
		return ErrSessionUnavailable
	}
	return repository.MarkRead(ctx, userID, accountID, chatID)
}

// DeleteConversation 隐藏当前用户拥有的会话并物理清空聊天页消息，保留自动化定位和独立 AI 记忆。
// userID、accountID 和 chatID 共同限制删除范围；无权访问和会话不存在分别返回稳定应用错误。
func (s *Service) DeleteConversation(ctx context.Context, userID int64, accountID, chatID string) error {
	// normalizedAccountID 和 normalizedChatID 是去除首尾空白后的本地会话定位字段。
	normalizedAccountID, normalizedChatID := strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	if s == nil || s.repository == nil || userID <= 0 || normalizedAccountID == "" || normalizedChatID == "" {
		return ErrInvalidInput
	}
	// repository 是同时提供账号归属和原子会话清空能力的消费者窄端口。
	repository, supported := s.repository.(SessionDeletionRepository)
	if !supported {
		return ErrSessionUnavailable
	}
	// owned 和 ownershipErr 保存账号归属判断及底层读取错误。
	owned, ownershipErr := repository.ExistsOwned(ctx, userID, normalizedAccountID)
	if ownershipErr != nil {
		return ownershipErr
	}
	if !owned {
		return ErrSessionForbidden
	}
	// unlockOperation 保证同一会话已经开始的人工发送先完成，随后删除才能成为最终可见状态。
	unlockOperation := s.sessionOperations.lock(normalizedAccountID, normalizedChatID)
	defer unlockOperation()
	// found 和 deleteErr 保存使用服务端毫秒截止时间执行原子隐藏清空的结果。
	found, deleteErr := repository.HideAndClearSession(ctx, userID, normalizedAccountID, normalizedChatID, time.Now().UTC().UnixMilli())
	if deleteErr != nil {
		return deleteErr
	}
	if !found {
		return ErrChatSessionNotFound
	}
	return nil
}

// WithPlatformReadReporter 为已构造的聊天应用服务注入可选的平台已读上报端口。
func WithPlatformReadReporter(service *Service, reporter PlatformReadReporter) *Service {
	if service != nil {
		service.readReporter = reporter
	}
	return service
}

// WithChatItemCatalog 为已构造的聊天应用服务注入个人会话商品查询能力。
func WithChatItemCatalog(service *Service, catalog ChatItemCatalog) *Service {
	if service != nil {
		service.itemCatalog = catalog
	}
	return service
}

// WithLibraryImages 为已构造的聊天应用服务注入图片库读取能力；仅在装配阶段调用一次。
func WithLibraryImages(service *Service, reader LibraryImageReader) *Service {
	if service != nil {
		service.libraryImages = reader
	}
	return service
}

// ReportPlatformRead 尽力上报平台已读状态；未装配运行时或空消息集合时保持无副作用。
func (s *Service) ReportPlatformRead(ctx context.Context, accountID, chatID string, messageIDs []map[string]any) error {
	if s == nil || s.readReporter == nil || len(messageIDs) == 0 {
		return nil
	}
	return s.readReporter.ReportRead(ctx, strings.TrimSpace(accountID), strings.TrimSpace(chatID), messageIDs)
}

// ResolveSessionIdentity 补全单个会话展示身份并尽力保存到本地。
// 平台查询错误会原样返回，但已获得的会话摘要仍会返回给调用方。
func (s *Service) ResolveSessionIdentity(ctx context.Context, session Session) (Session, error) {
	if s == nil || s.repository == nil || strings.TrimSpace(session.AccountID) == "" || strings.TrimSpace(session.ChatID) == "" {
		return session, ErrInvalidInput
	}
	// resolveErr 保存平台身份查询失败，供 HTTP 层决定是否触发会话恢复。
	var resolveErr error
	if s.needsIdentityLookup(session) {
		// identity 和 err 保存平台适配器返回的非敏感身份及调用错误。
		identity, err := s.identityResolver.Resolve(ctx, session.AccountID, session.ChatID)
		if err != nil {
			resolveErr = err
			s.markIdentityFailure(session)
		} else {
			// name 是去除空白后的平台对端名称。
			if name := strings.TrimSpace(identity.PeerName); name != "" {
				session.PeerName = name
			}
			// avatar 是去除空白后的平台对端头像地址。
			if avatar := strings.TrimSpace(identity.PeerAvatar); avatar != "" {
				session.PeerAvatar = avatar
			}
		}
	}
	// repository 保存会话身份更新所需的窄端口。
	if repository, ok := s.repository.(SessionRepository); ok {
		// _ 表示身份缓存更新失败不应覆盖旧 handler 的展示容错语义。
		_ = repository.UpdateSessionIdentity(ctx, session.AccountID, session.ChatID, session.PeerUserID, session.PeerName, session.PeerAvatar)
	}
	return session, resolveErr
}

// identityFailureCooldown 是单个会话身份查询失败后的静默期；期间打开或轮询该会话不会再次请求平台。
const identityFailureCooldown = 10 * time.Minute

// identityFailureKey 生成失败冷却表使用的“账号+会话”键。
func identityFailureKey(session Session) string {
	return session.AccountID + "\x00" + session.ChatID
}

// needsIdentityLookup 判断会话是否需要向平台补全身份：官方会话、昵称头像已完整、
// 或仍处于失败冷却期的会话都不查询，使一次页面操作最多产生一次有界的平台请求。
func (s *Service) needsIdentityLookup(session Session) bool {
	if s.identityResolver == nil || session.PeerUserID == "1400" {
		return false
	}
	if strings.TrimSpace(session.PeerName) != "" && strings.TrimSpace(session.PeerAvatar) != "" {
		return false
	}
	s.identityFailureMu.Lock()
	defer s.identityFailureMu.Unlock()
	// failedAt 和 failed 保存该会话最近一次失败时间及其是否存在。
	failedAt, failed := s.identityFailures[identityFailureKey(session)]
	return !failed || time.Since(failedAt) >= identityFailureCooldown
}

// markIdentityFailure 记录会话身份查询失败时间，并顺带清理已过期条目以限制内存增长。
func (s *Service) markIdentityFailure(session Session) {
	s.identityFailureMu.Lock()
	defer s.identityFailureMu.Unlock()
	if s.identityFailures == nil {
		s.identityFailures = make(map[string]time.Time)
	}
	// now 是本次失败记录时间，同时作为过期条目清理的基准。
	now := time.Now()
	// key 和 failedAt 是失败冷却表的会话键与最近失败时间。
	for key, failedAt := range s.identityFailures {
		if now.Sub(failedAt) >= identityFailureCooldown {
			delete(s.identityFailures, key)
		}
	}
	s.identityFailures[identityFailureKey(session)] = now
}

// maxIdentityLookupsPerRefresh 是一次列表刷新最多向平台查询的联系人身份数；
// 其余缺失身份留给后续刷新或打开会话时逐步补全，避免一次页面操作扇出成批量平台请求。
const maxIdentityLookupsPerRefresh = 5

// identityLookupTimeout 是单个联系人平台查询的最长时间，包含账号级请求节拍的排队等待。
const identityLookupTimeout = 10 * time.Second

// RefreshSessionIdentities 顺序补全会话列表中缺失的展示身份，返回遇到的第一个平台错误。
// 只处理缺少昵称或头像的普通联系人，单次最多 maxIdentityLookupsPerRefresh 个；
// 出现任何平台错误（含风控、会话过期）立即停止，不再向平台发送后续请求。
func (s *Service) RefreshSessionIdentities(ctx context.Context, accountID string, sessions []Session) ([]Session, error) {
	accountID = strings.TrimSpace(accountID)
	if s == nil || s.repository == nil || accountID == "" {
		return sessions, ErrInvalidInput
	}
	if s.identityResolver == nil {
		return sessions, nil
	}
	// result 复制输入列表，避免身份补全修改 handler 持有的外部切片。
	result := append([]Session(nil), sessions...)
	// lookups 统计本次已发起的平台查询数，用于执行单次上限。
	lookups := 0
	// index 表示当前检查的会话在结果切片中的下标。
	for index := range result {
		if ctx.Err() != nil || lookups >= maxIdentityLookupsPerRefresh {
			break
		}
		// current 是当前待检查的会话；官方会话和身份已完整的会话不需要平台查询。
		current := result[index]
		if current.PeerUserID == "1400" || (strings.TrimSpace(current.PeerName) != "" && strings.TrimSpace(current.PeerAvatar) != "") {
			continue
		}
		lookups++
		// identityCtx 和 cancel 限制单个联系人平台查询的最长时间。
		identityCtx, cancel := context.WithTimeout(ctx, identityLookupTimeout)
		// updated 和 err 保存身份补全后的会话及平台查询错误。
		updated, err := s.ResolveSessionIdentity(identityCtx, current)
		cancel()
		result[index] = updated
		if err != nil {
			return result, err
		}
	}
	return result, nil
}
