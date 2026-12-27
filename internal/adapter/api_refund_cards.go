// api_refund_cards.go 判断一张退款卡片是新的申请、同一次申请的重复消息，还是已被取代的旧消息。
// 判断按整笔订单只做一次，再统一用于该订单的全部卡密组，避免各组因回调耗时不同得出不同结论。
package adapter

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/logsafe"
)

// refundCardsLimit 是内存中保留退款卡片登记的订单上限，超出后淘汰最早更新的一笔。
const refundCardsLimit = 2048

// refundOrderGate 让同一订单的退款事件逐个处理；零值不可用，必须由 newRefundOrderGate 构造。
// 并发：mu 只保护 inflight，等待期间不持锁。
type refundOrderGate struct {
	// mu 保护 inflight。
	mu sync.Mutex
	// inflight 保存正在处理的订单；对应通道由持有者在处理结束时关闭，用于唤醒等待者。
	inflight map[refundNoticeKey]chan struct{}
}

// newRefundOrderGate 构造没有持有者的订单处理权登记。
func newRefundOrderGate() *refundOrderGate {
	return &refundOrderGate{inflight: map[refundNoticeKey]chan struct{}{}}
}

// acquire 等待并取得一笔订单的处理权；ctx 取消时返回 false。
func (g *refundOrderGate) acquire(ctx context.Context, key refundNoticeKey) bool {
	for {
		g.mu.Lock()
		// busy、held 是当前持有者的完成通道及是否有人持有。
		busy, held := g.inflight[key]
		if !held {
			g.inflight[key] = make(chan struct{})
			g.mu.Unlock()
			return true
		}
		g.mu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return false
		}
	}
}

// release 交还订单处理权并唤醒等待者；只能由 acquire 成功的协程调用一次。
func (g *refundOrderGate) release(key refundNoticeKey) {
	g.mu.Lock()
	defer g.mu.Unlock()
	close(g.inflight[key])
	delete(g.inflight, key)
}

// refundCards 记录一笔订单当前的退款申请及其相关卡片；仅在内存中，重启后由回调记录恢复当前申请。
type refundCards struct {
	// current 是当前申请的卡片消息 ID，回调记录以它为 event_key；平台没有给出 ID 时为空。
	current string
	// at 是当前申请首张卡片的到达时间；重复消息不延长合并窗口。
	at time.Time
	// seen 表示本进程亲自收到过 current；从数据库恢复时为 false，此时无法确认它与后到卡片的先后。
	seen bool
	// duplicates 是并入当前申请的其他消息 ID，重推时等同于重推 current，只会重试失败的回调。
	duplicates []string
	// superseded 是已被更新申请取代的消息 ID，重推时直接忽略。
	superseded []string
	// updatedAt 是最近一次登记时间，用于超过上限时淘汰。
	updatedAt time.Time
}

// admitCard 判定 messageID 对应的退款卡片，返回回调应使用的消息 ID；ok 为 false 表示旧消息或读取失败，不应处理。
// createdAt 是平台创建时间，未知时为零值；arrival 是卡片到达时间，必须在等待处理权之前取得。调用方必须持有 key 的处理权。
func (c *apiRefundChecker) admitCard(ctx context.Context, key refundNoticeKey, ownerID int64, messageID string, createdAt, arrival time.Time) (eventKey string, ok bool) {
	// cards、found、err 是该订单现有的登记、是否已有申请及读取错误。
	cards, found, err := c.loadCards(ctx, key, ownerID)
	if err != nil {
		c.logger.WarnContext(ctx, "退款回调读取现有记录失败", "order_id", logsafe.ID(key.orderID), "err", err)
		return "", false
	}
	switch {
	case !found:
		cards = refundCards{current: messageID, at: arrival, seen: true}
	case slices.Contains(cards.superseded, messageID):
		return "", false
	case messageID == cards.current:
		cards.seen = true
	case messageID == "" || slices.Contains(cards.duplicates, messageID):
		// 没有 ID 的消息无法证明是新申请，与已并入的消息一样只重试失败的回调。
	case arrival.Sub(cards.at) < db.RefundCheckRenewGapSeconds*time.Second,
		// 重启后重推的旧卡片创建于现有回调之前，现有结论已覆盖它，不能顶替更新的申请。
		!cards.seen && !createdAt.IsZero() && createdAt.Before(cards.at):
		cards.duplicates = appendRefundMessageID(cards.duplicates, messageID)
	default:
		if cards.seen {
			cards.superseded = appendRefundMessageID(cards.superseded, cards.current)
		}
		// duplicate 是随旧申请一起被取代的消息 ID。
		for _, duplicate := range cards.duplicates {
			cards.superseded = appendRefundMessageID(cards.superseded, duplicate)
		}
		cards.current, cards.at, cards.seen, cards.duplicates = messageID, arrival, true, nil
	}
	c.storeCards(key, cards)
	return cards.current, true
}

// loadCards 返回订单的退款卡片登记；内存中没有时用最近一次领取的回调记录恢复当前申请，都没有时 found 为 false。
func (c *apiRefundChecker) loadCards(ctx context.Context, key refundNoticeKey, ownerID int64) (cards refundCards, found bool, err error) {
	c.mu.Lock()
	cards, found = c.cards[key]
	c.mu.Unlock()
	if found {
		return cards, true, nil
	}
	// checks 是该订单各卡密组的回调记录。
	checks, err := c.store.RefundChecks.ListByOrders(ctx, ownerID, []string{key.orderID})
	if err != nil {
		return refundCards{}, false, err
	}
	// latest 是最近一次领取的 Unix 秒，对应的卡片即当前申请。
	latest := int64(0)
	// check 是当前比较的回调记录。
	for _, check := range checks {
		if check.CookieID == key.accountID && (!found || check.ClaimedAt > latest) {
			found, latest, cards.current = true, check.ClaimedAt, check.EventKey
		}
	}
	// earliest 是当前申请最早一次领取的 Unix 秒，近似卡片到达时间。
	earliest := latest
	// check 是当前核对领取时间的回调记录。
	for _, check := range checks {
		if check.CookieID == key.accountID && check.EventKey == cards.current {
			earliest = min(earliest, check.ClaimedAt)
		}
	}
	cards.at = time.Unix(earliest, 0)
	return cards, found, nil
}

// storeCards 写入登记，超过上限时淘汰最早更新的一笔订单。
func (c *apiRefundChecker) storeCards(key refundNoticeKey, cards refundCards) {
	cards.updatedAt = c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cards[key] = cards
	if len(c.cards) <= refundCardsLimit {
		return
	}
	// oldest 是当前找到的最早更新的键。
	oldest := key
	// candidate、value 是遍历中的登记键与内容。
	for candidate, value := range c.cards {
		if value.updatedAt.Before(c.cards[oldest].updatedAt) {
			oldest = candidate
		}
	}
	delete(c.cards, oldest)
}

// refundCardCreatedAt 返回常规帧 1.5 中的平台创建时间，兼容毫秒与秒；新版卡片帧没有该字段或格式无效时返回零值。
func refundCardCreatedAt(raw map[string]any) time.Time {
	// envelope 是常规帧的平台消息主体，缺失时读取结果为空。
	envelope, _ := raw["1"].(map[string]any)
	// text 是创建时间的十进制整数文本。
	var text string
	switch // value 是创建时间的原始值，按实际类型转为文本。
	value := envelope["5"].(type) {
	case string:
		text = strings.TrimSpace(value)
	case json.Number:
		text = value.String()
	case float64:
		text = strconv.FormatFloat(value, 'f', 0, 64)
	case int64:
		text = strconv.FormatInt(value, 10)
	}
	// created、err 是解析出的时间戳及解析错误。
	created, err := strconv.ParseInt(text, 10, 64)
	if err != nil || created <= 0 {
		return time.Time{}
	}
	if created < 1_000_000_000_000 {
		return time.Unix(created, 0)
	}
	return time.UnixMilli(created)
}
