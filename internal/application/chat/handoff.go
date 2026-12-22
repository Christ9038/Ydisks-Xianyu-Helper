package chat

import (
	"context"
	"errors"
	"strings"
)

// ErrHandoffConflict 要求调用方重新读取会话状态后再明确操作。
var ErrHandoffConflict = errors.New("会话接管状态已变化，请刷新后重试")

// ErrHandoffCapacity 表示账号同时接管的会话已达上限，需要先交回部分会话。
var ErrHandoffCapacity = errors.New("同时接管的会话过多，请先交回部分会话")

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
	// ReadMany 一次返回 accountID 下 chatIDs 的内存门禁（与 chatIDs 同序）；账号未运行返回离线错误。
	ReadMany(ctx context.Context, accountID string, chatIDs []string) ([]Handoff, error)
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
	// order 保存账号首次出现的顺序，保证对运行时的读取顺序确定。
	var order []string
	// indexes 按账号归集会话在分页中的位置，同账号会话共用一次批量读取。
	indexes := map[string][]int{}
	// index 是当前已授权分页中的会话位置。
	for index := range sessions {
		// accountID 是该会话的真实账号，不使用列表筛选值替代。
		accountID := sessions[index].AccountID
		// seen 表示该账号此前是否已出现在本页。
		if _, seen := indexes[accountID]; !seen {
			order = append(order, accountID)
		}
		indexes[accountID] = append(indexes[accountID], index)
	}
	// accountID 是待读取的账号；每个账号只向运行时发起一次批量读取。
	for _, accountID := range order {
		// positions 是该账号会话在分页中的位置。
		positions := indexes[accountID]
		// chatIDs 是按 positions 顺序收集的会话标识，作为批量读取参数。
		chatIDs := make([]string, len(positions))
		// offset、position 分别是批内下标与分页位置。
		for offset, position := range positions {
			chatIDs[offset] = sessions[position].ChatID
		}
		// states、err 来自该账号运行时；离线账号省略门禁但不破坏历史会话读取。
		states, err := s.handoffs.ReadMany(ctx, accountID, chatIDs)
		if errors.Is(err, ErrOffline) {
			continue
		}
		if err != nil {
			return err
		}
		if len(states) != len(positions) {
			return errors.New("会话接管状态数量与请求不一致")
		}
		// offset、position 分别是批内下标与分页位置，用于把快照写回原会话。
		for offset, position := range positions {
			// state 是该会话的门禁快照，复制后取址避免共享循环变量。
			state := states[offset]
			sessions[position].Handoff = &state
		}
	}
	return nil
}
