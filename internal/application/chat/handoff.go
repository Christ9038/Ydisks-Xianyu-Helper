package chat

import (
	"context"
	"errors"
	"strings"
)

// ErrHandoffConflict 要求调用方重新读取会话状态后再明确操作。
var ErrHandoffConflict = errors.New("会话接管状态已变化，请刷新后重试")

// Handoff 是聊天用例的人工门禁快照，不承诺 Agent 或 AI 已启用。
type Handoff struct {
	// Paused 是会话人工暂停是否生效。
	Paused bool
	// Explicit 是显式转人工是否生效。
	Explicit bool
	// ResumeAt 是 Unix 秒截止时间；零值代表手动恢复或未暂停。
	ResumeAt int64
	// Version 是必须原样提交的不透明进程内版本。
	Version string
	// Scope 是 ai 或 all，仅人工暂停时非空。
	Scope string
}

// HandoffProvider 是本地账号运行时门禁端口；不得发送平台请求。
type HandoffProvider interface {
	// Read 返回 accountID、chatID 的内存门禁；账号未运行返回离线错误。
	Read(ctx context.Context, accountID, chatID string) (Handoff, error)
	// Transfer 仅修改指定双键门禁，mode 为 human/ai，version 防止清除新接管。
	Transfer(ctx context.Context, accountID, chatID, mode, version string) (Handoff, error)
}

// WithHandoff 在构造阶段装配唯一账号门禁来源，不建立第二份状态。
func WithHandoff(service *Service, provider HandoffProvider) *Service {
	service.handoffs = provider
	return service
}

// TransferConversation 对 userID 校验 accountID 和 chatID 精确归属后切换，mode/version 是外部明确操作与快照版本。
func (s *Service) TransferConversation(ctx context.Context, userID int64, accountID, chatID, mode, version string) (Session, error) {
	accountID, chatID = strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	if userID <= 0 || accountID == "" || chatID == "" || (mode != "human" && mode != "ai") || version == "" {
		return Session{}, ErrInvalidInput
	}
	// owned、err 先验证账号归属，不读取平台凭证。
	owned, err := s.OwnsAccount(ctx, userID, accountID)
	if err != nil {
		return Session{}, err
	}
	if !owned {
		return Session{}, ErrSessionForbidden
	}
	// repository、ok 是精确会话查询能力，禁止用有限列表猜测存在性。
	repository, ok := s.repository.(SessionLookupRepository)
	if !ok || s.handoffs == nil {
		return Session{}, ErrSessionUnavailable
	}
	// unlock 与人工发送和删除共用双键串行边界，不串行化其他会话。
	unlock := s.sessionOperations.lock(accountID, chatID)
	defer unlock()
	// session、lookupErr 是当前属主范围的实际会话与查询错误。
	session, lookupErr := repository.FindSession(ctx, userID, accountID, chatID)
	if lookupErr != nil {
		return Session{}, lookupErr
	}
	// state、transferErr 是唯一 tracker 返回的实际状态，操作不会产生消息。
	state, transferErr := s.handoffs.Transfer(ctx, accountID, chatID, mode, version)
	if transferErr != nil {
		return Session{}, transferErr
	}
	session.Handoff = &state
	return session, nil
}

// AttachHandoffs 为已授权、已分页的 sessions 附加本地状态；不改变查询范围，不发 MTOP 请求。
func (s *Service) AttachHandoffs(ctx context.Context, sessions []Session) error {
	if s.handoffs == nil {
		return nil
	}
	// index 是当前已授权分页中的会话位置。
	for index := range sessions {
		// state、err 来自该会话真实账号的运行时，不使用列表筛选值替代。
		state, err := s.handoffs.Read(ctx, sessions[index].AccountID, sessions[index].ChatID)
		if errors.Is(err, ErrOffline) {
			continue
		}
		if err != nil {
			return err
		}
		sessions[index].Handoff = &state
	}
	return nil
}
