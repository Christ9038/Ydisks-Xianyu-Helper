package adapter

import (
	"context"
	"errors"
	"sync"
	"time"

	chatapp "xianyu-go/internal/application/chat"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/protocol"
)

// identityHoldMinimum 是平台阻断后停止会话资料查询的最短时长，与账号任务的风控阻断一致，不得缩短。
const identityHoldMinimum = 30 * time.Minute

// identityBlock 是一个账号的阻断事实，不含凭证明文。
type identityBlock struct {
	// fingerprint 是阻断时的凭证摘要；为空表示当时读取失败，之后补记。
	fingerprint string
	// scope 是摘要覆盖的凭证范围，由阻断原因决定。
	scope credentialScope
	// heldUntil 是最早可放行时间。
	heldUntil time.Time
}

// chatIdentityHold 记录因风控、会话过期或 Token 耗尽而停止资料查询的账号。
// 状态只在内存中，进程重启清空；解除条件是凭证已变化且满最短时长，凭证不可读时保持阻断。
type chatIdentityHold struct {
	// store 读取账号凭证用于计算摘要。
	store *db.Store
	// now 返回当前时间，测试可替换。
	now func() time.Time
	// mu 保护 blocks；持锁期间不读取数据库。
	mu sync.Mutex
	// blocks 按账号保存阻断事实。
	blocks map[string]identityBlock
}

// newChatIdentityHold 创建资料查询阻断记录。
func newChatIdentityHold(store *db.Store) *chatIdentityHold {
	return &chatIdentityHold{store: store, now: time.Now, blocks: map[string]identityBlock{}}
}

// fingerprint 返回账号当前凭证摘要，供判断 block 能否解除；读取失败返回空串。
func (h *chatIdentityHold) fingerprint(ctx context.Context, accountID string, block identityBlock) string {
	// credential、err 是凭证快照及读取错误；明文只用于计算摘要。
	credential, err := h.store.Cookies.GetCookiePlatformRuntimeData(ctx, accountID)
	if err != nil {
		return ""
	}
	return currentBlockFingerprint(credential, block.scope, block.heldUntil)
}

// Paused 判断账号是否仍应停止资料查询，满足解除条件时同时清除记录。
func (h *chatIdentityHold) Paused(ctx context.Context, accountID string) bool {
	h.mu.Lock()
	// block、held 是账号阻断事实及其是否存在。
	block, held := h.blocks[accountID]
	h.mu.Unlock()
	if !held {
		return false
	}
	// current 是当前凭证摘要。
	current := h.fingerprint(ctx, accountID, block)
	return current == "" || h.settle(accountID, block, current)
}

// settle 用读库得到的凭证摘要 current 重新判断先前读取的 block，返回账号是否仍处于阻断。
func (h *chatIdentityHold) settle(accountID string, block identityBlock, current string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	// latest、stillHeld 是重新加锁后的登记；读库期间被解除或重新登记时以最新登记为准，不得覆盖或删除。
	latest, stillHeld := h.blocks[accountID]
	if !stillHeld || latest != block {
		return stillHeld
	}
	if block.fingerprint == "" {
		// 登记时没有读到摘要，此刻无法证明凭证已更新，只补记比较基准。
		block.fingerprint = current
		h.blocks[accountID] = block
		return true
	}
	if !protocol.EvidenceUpdated(block.fingerprint, current) || h.now().Before(block.heldUntil) {
		return true
	}
	delete(h.blocks, accountID)
	return false
}

// Baseline 返回查询开始前的恢复证据摘要（含登录、续期时间与安全验证票据），供失败时交给 Note；读取失败返回空串。
func (h *chatIdentityHold) Baseline(ctx context.Context, accountID string) string {
	// credential、err 是凭证快照及读取错误；明文只用于计算摘要。
	credential, err := h.store.Cookies.GetCookiePlatformRuntimeData(ctx, accountID)
	if err != nil {
		return ""
	}
	return uploadCredentialFingerprint(credential, credentialScopeRisk)
}

// Note 登记账号级平台错误；网络错误等只影响单个会话的失败返回 false。
// baseline 是查询开始前由 Baseline 取得的摘要，期间完成的登录、续期或安全验证不在其中，满最短时长后即可解除；为空时之后补记。
func (h *chatIdentityHold) Note(ctx context.Context, accountID, baseline string, err error) bool {
	if errors.Is(err, context.Canceled) || !IsBatchAbortError(err) {
		return false
	}
	// scope 是凭证比较范围。
	scope := blockCredentialScope(err)
	// block 是本次登记的阻断事实。
	block := identityBlock{scope: scope, heldUntil: h.now().Add(identityHoldMinimum), fingerprint: baseline}
	if scope == credentialScopeFull {
		// Token 失效以响应写回后的完整凭证为基准，避免响应自带的 Cookie 轮换直接解除阻断；读取失败时摘要留空，之后补记。
		block.fingerprint = h.fingerprint(ctx, accountID, block)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.blocks[accountID] = block
	return true
}

// AccountSession 读取单个会话的展示资料；会话尚未落库时返回只含账号和会话标识的摘要。
func (r chatRepository) AccountSession(ctx context.Context, accountID, chatID string) (chatapp.Session, error) {
	// row、err 是会话资料及读取错误。
	row, err := r.store.Chats.AccountSessionIdentity(ctx, accountID, chatID)
	if errors.Is(err, db.ErrNotFound) {
		return chatapp.Session{AccountID: accountID, ChatID: chatID}, nil
	}
	if err != nil {
		return chatapp.Session{}, err
	}
	return chatApplicationSession(&row), nil
}

// ReuseSiblingIdentities 用同一对方的其他会话补齐资料，返回被更新的会话。
func (r chatRepository) ReuseSiblingIdentities(ctx context.Context, accountID string) ([]chatapp.Session, error) {
	// rows、err 是被更新的会话及写入错误。
	rows, err := r.store.Chats.ReuseSiblingIdentities(ctx, accountID)
	// sessions 保存应用层会话；部分成功时仍返回已更新部分。
	sessions := make([]chatapp.Session, 0, len(rows))
	// index 逐个转换数据库会话。
	for index := range rows {
		sessions = append(sessions, chatApplicationSession(&rows[index]))
	}
	return sessions, err
}

// 编译期确认适配器覆盖资料补全端口。
var (
	_ chatapp.IdentityRepository = chatRepository{}
	_ chatapp.IdentityHold       = (*chatIdentityHold)(nil)
)
