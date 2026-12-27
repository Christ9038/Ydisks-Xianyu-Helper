package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/logsafe"
)

const (
	// refundNoticeMergeWindow 是把先后到达的不同退款消息视为同一次申请的时间窗，与退款 API 回调的重领间隔一致。
	refundNoticeMergeWindow = db.RefundCheckRenewGapSeconds * time.Second
	// refundStatusMergeLimit 是退款消息提醒后等待订单同步报告同一次退款的最长时间；
	// 超过后不再跳过，避免买家撤销后遗留的登记吞掉以后真正的退款。
	refundStatusMergeLimit = 24 * time.Hour
	// refundUntimedCardMerge 是订单同步提醒后，把没有发送时间的退款消息视为同一次退款的最长时间；
	// 无法判断新旧时宁可重复提醒，因此比 refundStatusMergeLimit 短。
	refundUntimedCardMerge = time.Hour
	// refundNoticeMessageLimit 是每笔订单保留的已处理退款消息 ID 上限。
	refundNoticeMessageLimit = 8
	// refundNoticeLimit 是内存中缓存的退款提醒登记上限，超出后淘汰最早的一条，需要时从数据库读回。
	refundNoticeLimit = 2048
	// refundNoticeSaveTimeout 限制登记写库时间；写库不受通知预算和关闭取消影响，避免已提醒的退款在重启后重复提醒。
	refundNoticeSaveTimeout = 3 * time.Second
)

// refundNoticeKey 标识一个账号下的一笔订单。
type refundNoticeKey struct {
	// accountID、orderID 分别是卖家账号标识与订单号。
	accountID, orderID string
}

// refundNoticeState 记录一笔订单最近一次退款提醒，用于合并卡片与订单同步对同一次退款的重复报告。
type refundNoticeState struct {
	// messageIDs 是已提醒或已合并的退款卡片消息 ID，最新的在末尾，最多 refundNoticeMessageLimit 个。
	messageIDs []string
	// at 是最近一次提醒的时间，零值表示尚未提醒；合并的重复消息不延长时间窗。
	at time.Time
	// statusMergeUntil 是订单同步报告同一次退款时无需再提醒的截止时间；零值表示没有待合并的卡片提醒。
	statusMergeUntil time.Time
	// cardMergeUntil 是退款卡片补报同一次退款时无需再提醒的截止时间，只用于没有发送时间的卡片；零值表示没有待合并的同步提醒。
	cardMergeUntil time.Time
	// pendingAt 是收到卡片但暂时无法确认为卖出订单或未能入队的时间；零值表示没有。
	pendingAt time.Time
	// unloaded 表示数据库内容未能读出，本登记只含本次运行的事实，写库前必须先补读合并。
	unloaded bool
}

// requestCovered 判断退款卡片是否属于已提醒的退款。createdAt 是卡片的平台发送时间，未知时为零值；
// refunding 表示本地订单仍处于退款中。满足任一条件即视为已提醒：消息 ID 处理过；
// 发送时间（未知时取到达时间）早于上次提醒后的 refundNoticeMergeWindow，因此断线后迟到的卡片不会重复提醒；
// 发送时间未知，但上次由订单同步提醒、尚未匹配到卡片且订单仍在退款中。
// 被合并的新消息 ID 会记下，之后重推同样不再提醒。调用方必须持有该订单的处理权。
func (d *OrderRefundDispatcher) requestCovered(ctx context.Context, key refundNoticeKey, messageID string, createdAt time.Time, refunding bool) bool {
	// state 是该订单上次提醒的登记。
	state := d.loadNotice(ctx, key)
	if messageID != "" && slices.Contains(state.messageIDs, messageID) {
		return true
	}
	if state.at.IsZero() {
		return false
	}
	// occurredAt 是申请退款的时间；平台时间晚于本机时间时以本机为准。
	occurredAt := d.now()
	if !createdAt.IsZero() && createdAt.Before(occurredAt) {
		occurredAt = createdAt
	}
	if occurredAt.Sub(state.at) >= refundNoticeMergeWindow &&
		(!createdAt.IsZero() || !refunding || !occurredAt.Before(state.cardMergeUntil)) {
		return false
	}
	state.messageIDs = appendRefundMessageID(state.messageIDs, messageID)
	state.cardMergeUntil = time.Time{}
	d.storeNotice(ctx, key, state)
	return true
}

// consumeStatusMerge 返回订单状态变化是否已由退款卡片提醒过，并清除该标记，使下一次退款重新提醒。
func (d *OrderRefundDispatcher) consumeStatusMerge(ctx context.Context, key refundNoticeKey) bool {
	// state 是该订单上次提醒的登记。
	state := d.loadNotice(ctx, key)
	if state.statusMergeUntil.IsZero() {
		return false
	}
	// covered 表示标记仍在有效期内。
	covered := d.now().Before(state.statusMergeUntil)
	state.statusMergeUntil = time.Time{}
	d.storeNotice(ctx, key, state)
	return covered
}

// requestPending 返回该订单是否有尚未提醒的退款卡片；登记无法读出时按有处理，宁可多提醒也不漏提醒。
func (d *OrderRefundDispatcher) requestPending(ctx context.Context, key refundNoticeKey) bool {
	// state 是该订单的登记。
	state := d.loadNotice(ctx, key)
	return state.unloaded || !state.pendingAt.IsZero()
}

// recordPending 登记一张暂时无法确认为卖出订单或未能入队的退款卡片，reason 说明原因；订单首次同步为退款中时补发。
func (d *OrderRefundDispatcher) recordPending(ctx context.Context, key refundNoticeKey, reason string) {
	d.logger.Info("退款申请通知未发出，已登记，订单首次同步为退款中时补发", "account", key.accountID, "order_id", logsafe.ID(key.orderID), "reason", reason)
	// state 是该订单的登记；重复推送保留首次收到的时间。
	state := d.loadNotice(ctx, key)
	if !state.pendingAt.IsZero() {
		return
	}
	state.pendingAt = d.now()
	d.storeNotice(ctx, key, state)
}

// recordNotice 登记一次已成功入队的卡片提醒；messageID 可为空，statusMerge 是随后的订单同步视为同一次退款的时长。
func (d *OrderRefundDispatcher) recordNotice(ctx context.Context, key refundNoticeKey, messageID string, statusMerge time.Duration) {
	// now 是本次提醒时间。
	now := d.now()
	// state 是该订单上次提醒的登记。
	state := d.loadNotice(ctx, key)
	d.storeNotice(ctx, key, refundNoticeState{
		messageIDs: appendRefundMessageID(state.messageIDs, messageID), at: now, statusMergeUntil: now.Add(statusMerge), unloaded: state.unloaded,
	})
}

// recordStatusNotice 登记一次已成功入队的订单同步提醒，并等待随后补到的退款卡片；已处理的消息 ID 保留。
func (d *OrderRefundDispatcher) recordStatusNotice(ctx context.Context, key refundNoticeKey) {
	// now 是本次提醒时间。
	now := d.now()
	// state 是该订单上次提醒的登记。
	state := d.loadNotice(ctx, key)
	d.storeNotice(ctx, key, refundNoticeState{messageIDs: state.messageIDs, at: now, cardMergeUntil: now.Add(refundUntimedCardMerge), unloaded: state.unloaded})
}

// loadNotice 返回订单登记，内存没有时从数据库读回；读取失败返回带 unloaded 标记的登记，后续写入前会先补读合并。
// 调用方必须持有该订单的处理权。
func (d *OrderRefundDispatcher) loadNotice(ctx context.Context, key refundNoticeKey) refundNoticeState {
	d.mu.Lock()
	// cached、exists 是内存中的登记及是否存在。
	cached, exists := d.notices[key]
	d.mu.Unlock()
	if exists && !cached.unloaded {
		return cached
	}
	// state、err 是合并数据库内容后的登记与读取错误。
	state, err := d.mergeStoredNotice(ctx, key, cached)
	if err != nil {
		d.logger.Warn("读取退款提醒登记失败，可能重复提醒", "order_id", logsafe.ID(key.orderID), "err", logsafe.Error(err))
	}
	return state
}

// mergeStoredNotice 把数据库中的登记并入 state：消息 ID 取并集，其余字段在 state 已有新提醒时以 state 为准。
// 读取失败时返回带 unloaded 标记的 state 和错误；没有登记不算失败。
func (d *OrderRefundDispatcher) mergeStoredNotice(ctx context.Context, key refundNoticeKey, state refundNoticeState) (refundNoticeState, error) {
	// stored 是数据库中的登记。
	var stored db.OrderRefundNotice
	// err 是重试后的读取错误。
	err := d.retry(ctx, func() (readErr error) {
		stored, readErr = d.store.RefundNotices.Get(ctx, key.accountID, key.orderID)
		return readErr
	})
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		state.unloaded = true
		return state, err
	}
	state.unloaded = false
	// messageIDs 以较早的数据库内容在前，超过上限时优先保留新的消息 ID。
	messageIDs := stored.MessageKeys
	// messageID 是本次运行中已处理的消息 ID。
	for _, messageID := range state.messageIDs {
		if !slices.Contains(messageIDs, messageID) {
			messageIDs = appendRefundMessageID(messageIDs, messageID)
		}
	}
	state.messageIDs = messageIDs
	if state.at.IsZero() {
		state.at, state.statusMergeUntil = refundTimeFromMillis(stored.NotifiedAt), refundTimeFromMillis(stored.StatusMergeUntil)
		state.cardMergeUntil = refundTimeFromMillis(stored.CardMergeUntil)
		if state.pendingAt.IsZero() {
			state.pendingAt = refundTimeFromMillis(stored.PendingAt)
		}
	}
	return state, nil
}

// storeNotice 写入内存与数据库登记，内存超过上限时淘汰最早的一条；写库失败只影响重启后的去重。
// 登记此前未能读出时先补读合并，仍失败则只留在内存，绝不用不完整内容覆盖数据库。调用方必须持有该订单的处理权。
func (d *OrderRefundDispatcher) storeNotice(ctx context.Context, key refundNoticeKey, state refundNoticeState) {
	// saveCtx、cancel 是独立于通知预算的读写库上下文。
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), refundNoticeSaveTimeout)
	defer cancel()
	// err 是补读或写库错误。
	var err error
	if state.unloaded {
		state, err = d.mergeStoredNotice(saveCtx, key, state)
	}
	d.cacheNotice(key, state)
	if err == nil {
		err = d.retry(saveCtx, func() error {
			return d.store.RefundNotices.Save(saveCtx, db.OrderRefundNotice{
				CookieID: key.accountID, OrderID: key.orderID, MessageKeys: state.messageIDs, NotifiedAt: refundTimeMillis(state.at),
				StatusMergeUntil: refundTimeMillis(state.statusMergeUntil), CardMergeUntil: refundTimeMillis(state.cardMergeUntil), PendingAt: refundTimeMillis(state.pendingAt),
			})
		})
	}
	if err != nil {
		d.logger.Warn("保存退款提醒登记失败，重启后可能重复提醒或漏掉待补发的提醒", "order_id", logsafe.ID(key.orderID), "err", logsafe.Error(err))
	}
}

// cacheNotice 更新内存登记，超过上限时淘汰最早的一条。
func (d *OrderRefundDispatcher) cacheNotice(key refundNoticeKey, state refundNoticeState) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.notices[key] = state
	if len(d.notices) <= refundNoticeLimit {
		return
	}
	// oldest 是当前找到的最早登记键。
	oldest := key
	// candidate、value 是遍历中的登记键与内容。
	for candidate, value := range d.notices {
		if value.at.Before(d.notices[oldest].at) {
			oldest = candidate
		}
	}
	delete(d.notices, oldest)
}

// appendRefundMessageID 追加非空消息 ID，超过上限时丢弃最早的；返回新切片，不修改传入内容。
func appendRefundMessageID(messageIDs []string, messageID string) []string {
	if messageID == "" {
		return messageIDs
	}
	messageIDs = append(slices.Clone(messageIDs), messageID)
	if len(messageIDs) > refundNoticeMessageLimit {
		messageIDs = messageIDs[1:]
	}
	return messageIDs
}

// refundTimeMillis 把时间转为 Unix 毫秒，零值时间保存为 0。
func refundTimeMillis(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.UnixMilli()
}

// refundTimeFromMillis 还原 Unix 毫秒，0 表示零值时间。
func refundTimeFromMillis(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(value)
}

// refundEventTime 返回退款卡片的平台发送时间（常规帧 1.5，Unix 毫秒，小于 1e12 时按秒兼容）；帧中没有时返回零值。
func refundEventTime(raw map[string]any) time.Time {
	// envelope 是常规帧的平台消息主体。
	envelope, _ := raw["1"].(map[string]any)
	// created 是发送时间数值。
	var created int64
	switch // value 是发送时间的原始值，平台可能下发数字或数字字符串。
	value := envelope["5"].(type) {
	case string:
		created, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	case json.Number:
		created, _ = value.Int64()
	case float64:
		created = int64(value)
	case int64:
		created = value
	}
	if created > 0 && created < 1_000_000_000_000 {
		created *= 1000
	}
	return refundTimeFromMillis(created)
}
