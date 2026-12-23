package ws

import (
	"errors"
	"sync"

	"github.com/coder/websocket"
)

// pushQueueLimit 是读循环与 ReceiveLoop 之间最多缓存的推送帧数。
// 读循环永远不等待业务处理：响应与心跳回包必须持续被读走，否则业务处理一慢，
// 心跳就会超时并触发重连；只有积压超过上限时才主动断开，交给重连和同步恢复补齐。
const pushQueueLimit = 4096

// errPushQueueOverflow 表示业务处理长时间跟不上推送速度，连接被主动关闭。
var errPushQueueOverflow = errors.New("WebSocket 推送积压超过上限，主动断开连接")

// incomingFrame 是读循环交给 ReceiveLoop 的一帧推送原文及解析结果。
type incomingFrame struct {
	messageType websocket.MessageType
	data        []byte
	parsed      map[string]any
}

// pushQueue 是有上限的先进先出推送队列；push 从不阻塞，消费者通过 ready 信号等待新帧。
type pushQueue struct {
	// mu 保护 items；持锁期间不执行 I/O。
	mu sync.Mutex
	// items 是按到达顺序排队的推送帧。
	items []incomingFrame
	// notify 是容量为 1 的唤醒信号，push 后非阻塞写入。
	notify chan struct{}
	// limit 是 items 的最大长度。
	limit int
}

// newPushQueue 创建最多缓存 limit 帧的推送队列。
func newPushQueue(limit int) *pushQueue {
	return &pushQueue{notify: make(chan struct{}, 1), limit: limit}
}

// push 追加一帧并唤醒消费者；队列已满时返回 false 且不修改队列。
func (q *pushQueue) push(frame incomingFrame) bool {
	q.mu.Lock()
	if len(q.items) >= q.limit {
		q.mu.Unlock()
		return false
	}
	q.items = append(q.items, frame)
	q.mu.Unlock()
	select {
	case q.notify <- struct{}{}:
	default:
	}
	return true
}

// tryPop 取出最早的一帧；队列为空时返回 false。
func (q *pushQueue) tryPop() (incomingFrame, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.items) == 0 {
		return incomingFrame{}, false
	}
	// frame 是队首帧。
	frame := q.items[0]
	q.items[0] = incomingFrame{}
	q.items = q.items[1:]
	if len(q.items) == 0 {
		q.items = nil
	}
	return frame, true
}

// ready 返回新帧到达的唤醒信号；收到信号后应再次调用 tryPop。
func (q *pushQueue) ready() <-chan struct{} {
	return q.notify
}
