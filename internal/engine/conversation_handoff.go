package engine

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// ErrHandoffConflict 表示读到的会话版本已经被新的人工接管替换。
var ErrHandoffConflict = errors.New("会话接管状态已变化，请刷新后重试")

// ErrHandoffCapacity 表示同时显式接管的会话已达上限，刷新无效，必须先交回部分会话。
var ErrHandoffCapacity = errors.New("同时接管的会话过多，请先交回部分会话")

// ConversationHandoff 是账号运行时持有的非敏感会话门禁快照，不表示 Agent 已启用或承诺回复。
type ConversationHandoff struct {
	// Paused 表示本会话人工门禁当前是否暂停自动回复。
	Paused bool
	// Explicit 表示当前是否由显式转人工动作接管全部自动回复。
	Explicit bool
	// ResumeAt 是可知的 Unix 秒截止时间，0 表示手动恢复或未暂停。
	ResumeAt int64
	// Version 是进程内不透明代际，必须原样带回切换操作。
	Version string
	// Scope 是生效的暂停范围，未暂停时为空。
	Scope string
}

// advanceHandoffLocked 更新 key 的接管代际；调用方持有 tracker.mu，不执行 I/O。
func (t *manualTakeoverTracker) advanceHandoffLocked(key string) {
	// version 使用纳秒级时钟并保证同一会话严格递增，便于拒绝并发旧请求。
	version := time.Now().UnixNano()
	if version <= t.handoffVersions[key] {
		version = t.handoffVersions[key] + 1
	}
	if len(t.handoffVersions) >= maxManualMarkedChats {
		// candidate 是容量耗尽时优先淘汰的非接管会话，旧代际随后无法匹配。
		for candidate := range t.handoffVersions {
			// active 表示此记录正在显式接管，不能为缓存容量提前交回。
			if _, active := t.explicitHandoffs[candidate]; !active && candidate != key {
				delete(t.handoffVersions, candidate)
				break
			}
		}
	}
	t.handoffVersions[key] = version
}

// ConversationHandoff 读取 chatID 的实际人工门禁；ctx 限制非敏感账号设置读取，不发平台请求。
func (a *Account) ConversationHandoff(ctx context.Context, chatID string) (ConversationHandoff, error) {
	// setting、err 是账号已有人工暂停策略及本地读取错误。
	setting, err := a.store.Cookies.GetManualTakeoverSetting(ctx, a.CookieID)
	if err != nil {
		return ConversationHandoff{}, err
	}
	return a.outgoing.manualTakeover.handoffSnapshot(chatID, setting.Minutes, setting.Scope), nil
}

// ConversationHandoffs 一次读取同一账号多个 chatID 的人工门禁，返回与 chatIDs 等长且同序的快照。
// 账号级暂停策略只读取一次本地配置，不发平台请求；读取失败时整体返回错误，不返回部分结果。
func (a *Account) ConversationHandoffs(ctx context.Context, chatIDs []string) ([]ConversationHandoff, error) {
	// setting、err 是账号已有人工暂停策略及本地读取错误，同一批会话共用。
	setting, err := a.store.Cookies.GetManualTakeoverSetting(ctx, a.CookieID)
	if err != nil {
		return nil, err
	}
	// snapshots 按输入顺序保存每个会话的快照。
	snapshots := make([]ConversationHandoff, 0, len(chatIDs))
	// chatID 是当前批次中的一个会话标识。
	for _, chatID := range chatIDs {
		snapshots = append(snapshots, a.outgoing.manualTakeover.handoffSnapshot(chatID, setting.Minutes, setting.Scope))
	}
	return snapshots, nil
}

// handoffSnapshot 在 tracker 锁下读取 chatID 快照；minutes、scope 是现有账号自动接管策略。
func (t *manualTakeoverTracker) handoffSnapshot(chatID string, minutes int, scope string) ConversationHandoff {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.handoffSnapshotLocked(normalizeOutgoingIdentity(chatID), minutes, scope)
}

// handoffSnapshotLocked 返回 key 对应的状态并清理到期显式接管；调用方持有 mu。
func (t *manualTakeoverTracker) handoffSnapshotLocked(key string, minutes int, scope string) ConversationHandoff {
	// version 即使有界代际缓存已淘汰也不能把仍存在的人工标记误作初始状态。
	version := t.handoffVersions[key]
	// at 是仍保留的自动人工标记，可在代际淘汰后阻止旧初始版本。
	if at := t.lastManualAt[key]; !at.IsZero() && at.UnixNano() > version {
		version = at.UnixNano()
	}
	// result 携带解除门禁后仍可用于并发比较的版本。
	result := ConversationHandoff{Version: strconv.FormatInt(version, 10)}
	// until、explicit 是显式接管截止；零值代表用户手动恢复。
	until, explicit := t.explicitHandoffs[key]
	if explicit && (until.IsZero() || t.now().Before(until)) {
		result.Paused, result.Explicit, result.Scope = true, true, "all"
		if !until.IsZero() {
			result.ResumeAt = until.Unix()
		}
		return result
	}
	delete(t.explicitHandoffs, key)
	// at、manual 是已有自动人工识别留下的记录；零时长仍保持关闭自动暂停。
	at, manual := t.lastManualAt[key]
	if manual && minutes > 0 && t.now().Before(at.Add(time.Duration(minutes)*time.Minute)) {
		result.Paused, result.Scope, result.ResumeAt = true, scope, at.Add(time.Duration(minutes)*time.Minute).Unix()
	}
	return result
}

// TransferConversation 根据 expectedVersion 将 chatID 转 human 或 ai；只改内存并取消未提交轮次，不发送或重放。
// 已提交且不可中断的投递沿现有契约完成；不持 tracker.mu 等待数据库、网络或分发锁。
func (a *Account) TransferConversation(ctx context.Context, chatID, mode, expectedVersion string) (ConversationHandoff, error) {
	a.handoffMu.Lock()
	defer a.handoffMu.Unlock()
	// setting、err 是本地暂停策略；读取失败不修改任何门禁。
	setting, err := a.store.Cookies.GetManualTakeoverSetting(ctx, a.CookieID)
	if err != nil {
		return ConversationHandoff{}, err
	}
	// tracker、key 是该账号唯一 tracker 与规范化会话键。
	tracker, key := a.outgoing.manualTakeover, normalizeOutgoingIdentity(chatID)
	tracker.mu.Lock()
	// current 是同一临界区内用于比较的最新快照。
	current := tracker.handoffSnapshotLocked(key, setting.Minutes, setting.Scope)
	if (mode == "human" && current.Explicit) || (mode == "ai" && !current.Paused) {
		tracker.mu.Unlock()
		return current, nil
	}
	if current.Version != expectedVersion {
		tracker.mu.Unlock()
		return current, ErrHandoffConflict
	}
	if mode == "human" {
		// candidate、until 清理已到期的显式记录，避免历史会话耗尽有界内存；不淘汰仍生效的人工接管。
		for candidate, until := range tracker.explicitHandoffs {
			if !until.IsZero() && !tracker.now().Before(until) {
				delete(tracker.explicitHandoffs, candidate)
			}
		}
		// 显式接管最多占用半数代际槽，剩余槽供自动人工标记使用；满载时拒绝新操作，不提前恢复现有会话。
		if len(tracker.explicitHandoffs) >= maxManualMarkedChats/2 {
			tracker.mu.Unlock()
			return current, ErrHandoffCapacity
		}
		// until 为零表示显式接管只可手动恢复，不伪造默认期限。
		var until time.Time
		if setting.Minutes > 0 {
			until = tracker.now().Add(time.Duration(setting.Minutes) * time.Minute)
		}
		tracker.explicitHandoffs[key] = until
	} else {
		delete(tracker.explicitHandoffs, key)
		delete(tracker.lastManualAt, key)
	}
	tracker.advanceHandoffLocked(key)
	current = tracker.handoffSnapshotLocked(key, setting.Minutes, setting.Scope)
	tracker.mu.Unlock()
	if mode == "human" {
		a.cancelPendingReply(chatID)
	}
	return current, nil
}
