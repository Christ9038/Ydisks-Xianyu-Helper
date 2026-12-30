package engine

import (
	"sync"
	"time"
)

// agentDeliveredRetention 是被买家新消息中断的已送达轮次的保留时长；超过后 Agent 不能再凭它补确认。
const agentDeliveredRetention = 30 * time.Minute

// maxAgentDeliveredChats 限制保留记录的会话数量，超过后淘汰最早的一条。
const maxAgentDeliveredChats = 1024

// agentDeliveredTurn 描述一轮已完整送达内容、但在 Agent 确认发货前被买家新消息中断的对话。
type agentDeliveredTurn struct {
	// buyerID、itemID 是该轮的买家与商品；下一轮必须完全一致才能沿用。
	buyerID, itemID string
	// at 是中断时刻，用于过期清理和淘汰最早记录。
	at time.Time
}

// agentDeliveredTurns 由单个账号的 AgentReplier 拥有，让下一轮对话能为上一轮已送达的内容补确认发货。
// 状态只存内存，服务重启后清空。mu 保护 chats；锁内只做内存操作，不获取其他锁。
type agentDeliveredTurns struct {
	// mu 串行化登记与取出。
	mu sync.Mutex
	// chats 按会话标识保存最近一次中断的已送达轮次；首次登记时创建。
	chats map[string]agentDeliveredTurn
}

// remember 登记会话 m 的一轮已送达内容在 now 时刻被中断。
func (d *agentDeliveredTurns) remember(m ChatMessage, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.chats == nil {
		d.chats = make(map[string]agentDeliveredTurn)
	}
	d.chats[m.ChatID] = agentDeliveredTurn{buyerID: m.SenderUserID, itemID: m.ItemID, at: now}
	// oldestID、oldest 是清理后仍保留的最早记录。
	oldestID, oldest := "", now
	// chatID、turn 是当前检查的会话及其记录。
	for chatID, turn := range d.chats {
		if now.Sub(turn.at) > agentDeliveredRetention {
			delete(d.chats, chatID)
			continue
		}
		if turn.at.Before(oldest) {
			oldestID, oldest = chatID, turn.at
		}
	}
	if len(d.chats) > maxAgentDeliveredChats {
		delete(d.chats, oldestID)
	}
}

// take 取出并删除会话 m 的中断记录；返回 true 表示记录未过期且买家、商品与本轮一致。
func (d *agentDeliveredTurns) take(m ChatMessage, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	// turn、found 是该会话的记录及其是否存在。
	turn, found := d.chats[m.ChatID]
	delete(d.chats, m.ChatID)
	return found && now.Sub(turn.at) <= agentDeliveredRetention && turn.buyerID == m.SenderUserID && turn.itemID == m.ItemID
}
