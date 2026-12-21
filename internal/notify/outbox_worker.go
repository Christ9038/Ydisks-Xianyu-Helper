package notify

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/logsafe"
)

// outboxChannelBatch 是单个渠道一次领取的消息上限；各渠道独立发送，因此该上限只约束同渠道内的批量。
const outboxChannelBatch = 20

// runOutbox 周期性派发 outbox 消息，直到 ctx 取消；返回前等待在途发送结束。
func (n *Notifier) runOutbox(ctx context.Context) {
	defer n.senders.Wait()
	n.dispatchOutbox(ctx)
	// ticker 控制领取间隔。
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.dispatchOutbox(ctx)
		}
	}
}

// dispatchOutbox 为每个有到期消息且当前空闲的渠道领取一小批，交给独立 goroutine 串行发送，
// 不等待发送结束。它只能由单个 goroutine 调用（senders 的 Add 与 Wait 依赖该约束）。
func (n *Notifier) dispatchOutbox(ctx context.Context) {
	// channelIDs、err 保存到期渠道和查询错误。
	channelIDs, err := n.repository.DueOutboxChannels(ctx, time.Now())
	if err != nil {
		if ctx.Err() == nil {
			n.logger.Warn("查询待发送通知渠道失败", "err", err)
		}
		return
	}
	// channelID 是当前待派发的渠道。
	for _, channelID := range channelIDs {
		if !n.acquireChannel(channelID) {
			continue
		}
		// workerToken、tokenErr 保存本批租约标识和生成错误。
		workerToken, tokenErr := notificationWorkerToken()
		if tokenErr != nil {
			n.releaseChannel(channelID)
			n.logger.Error("生成通知 worker token 失败", "err", tokenErr)
			return
		}
		// batch、claimErr 保存本渠道领取到的消息和数据库错误。
		batch, claimErr := n.repository.ClaimOutbox(ctx, workerToken, time.Now(), outboxChannelBatch, channelID)
		if claimErr != nil {
			n.releaseChannel(channelID)
			if ctx.Err() == nil {
				n.logger.Warn("领取通知 outbox 失败", "channel_id", channelID, "err", claimErr)
			}
			continue
		}
		n.senders.Add(1)
		// 发送 goroutine 由 outbox worker 持有，结束时释放渠道占用。
		go func() {
			defer n.senders.Done()
			defer n.releaseChannel(channelID)
			n.deliverChannelBatch(ctx, batch, workerToken)
		}()
	}
}

// acquireChannel 尝试占用渠道；返回 false 表示该渠道仍在发送。
func (n *Notifier) acquireChannel(channelID int64) bool {
	n.sendingMu.Lock()
	defer n.sendingMu.Unlock()
	if n.sending[channelID] {
		return false
	}
	if n.sending == nil {
		n.sending = make(map[int64]bool)
	}
	n.sending[channelID] = true
	return true
}

// releaseChannel 解除渠道占用。
func (n *Notifier) releaseChannel(channelID int64) {
	n.sendingMu.Lock()
	defer n.sendingMu.Unlock()
	delete(n.sending, channelID)
}

// deliverChannelBatch 串行投递同一渠道的一组消息，单条失败只影响它自己。
func (n *Notifier) deliverChannelBatch(ctx context.Context, batch []db.NotificationOutboxMessage, workerToken string) {
	// message 是当前待投递消息。
	for _, message := range batch {
		// 关闭中不再发起新的投递；剩余消息在租约过期后重新领取。
		if ctx.Err() != nil {
			return
		}
		// sendErr 是需要重试的投递错误。
		if sendErr := n.deliverOutboxMessage(ctx, message, workerToken); sendErr != nil {
			n.retryOutbox(ctx, message, workerToken, sendErr)
		}
	}
}

// deliverOutboxMessage 投递单条消息并收口 outbox 状态。返回的错误表示需要重试。
func (n *Notifier) deliverOutboxMessage(ctx context.Context, message db.NotificationOutboxMessage, workerToken string) error {
	// channel、getErr 保存渠道配置和查询错误。
	channel, getErr := n.repository.GetChannel(ctx, message.ChannelID)
	if getErr != nil {
		return getErr
	}
	if channel == nil {
		// completed、completeErr 保存无效渠道消息的清理结果和数据库错误。
		completed, completeErr := n.repository.CompleteOutbox(ctx, message.ID, workerToken)
		if completeErr != nil {
			n.logger.Warn("清理无效通知渠道消息失败", "outbox_id", message.ID, "err", logsafe.Error(completeErr))
		} else if !completed {
			n.logger.Warn("清理无效通知渠道消息时租约已转移", "outbox_id", message.ID)
		}
		return nil
	}
	// err 保存外部发送错误。
	if err := n.send(*channel, message.Body); err != nil {
		n.logger.Error("发送通知失败", "channel", channel.Type, "channel_id", message.ChannelID, "outbox_id", message.ID, "event_type", message.EventType, "attempt", message.AttemptCount, "err", logsafe.ExternalError(err))
		return err
	}
	// completionCtx 脱离 worker 取消但保留有界超时，确保外部成功后本地确认仍有机会完成。
	completionCtx, completionCancel := notifierCompletionContext(ctx)
	defer completionCancel()
	// completed、completeErr 保存完成确认结果和数据库错误。
	completed, completeErr := n.repository.CompleteOutbox(completionCtx, message.ID, workerToken)
	switch {
	case completeErr != nil:
		// uncertainCtx 为不确定隔离写入提供独立预算。
		uncertainCtx, uncertainCancel := notifierCompletionContext(ctx)
		defer uncertainCancel()
		// uncertain、uncertainErr 保存不确定隔离写入结果及基础设施错误。
		uncertain, uncertainErr := n.repository.MarkOutboxUncertain(uncertainCtx, message.ID, workerToken, completeErr.Error())
		if uncertainErr != nil {
			n.logger.Error("确认通知投递完成失败且无法隔离消息", "outbox_id", message.ID, "err", logsafe.Error(errors.Join(completeErr, uncertainErr)))
		} else if !uncertain {
			n.logger.Warn("确认通知投递完成失败且租约已转移", "outbox_id", message.ID, "err", logsafe.Error(completeErr))
		} else {
			n.logger.Warn("通知已发送但本地确认失败，消息已隔离", "outbox_id", message.ID, "err", logsafe.Error(completeErr))
		}
	case !completed:
		n.logger.Warn("通知 outbox 租约已转移", "outbox_id", message.ID)
	default:
		n.logger.Info("通知 outbox 发送成功", "outbox_id", message.ID, "channel_id", message.ChannelID, "channel", channel.Type, "event_type", message.EventType, "attempt", message.AttemptCount)
	}
	return nil
}

// notifierCompletionContext 为外部通知已经成功后的本地 outbox 收口创建独立的有界上下文。
func notifierCompletionContext(parent context.Context) (context.Context, context.CancelFunc) {
	// base 是脱离 worker 取消但仍受本地超时限制的上下文根；调用方必须传入 worker 上下文。
	base := context.WithoutCancel(parent)
	return context.WithTimeout(base, 5*time.Second)
}

// retryOutbox 记录一次失败并按 5 秒起翻倍（最长 640 秒）安排重试，达到 10 次后标记为 dead。
func (n *Notifier) retryOutbox(ctx context.Context, message db.NotificationOutboxMessage, workerToken string, cause error) {
	// permanent 表示已达到重试上限。
	permanent := message.AttemptCount >= 10
	// shift 是翻倍次数，限制在 0 到 7。
	shift := min(max(message.AttemptCount-1, 0), 7)
	// delay 是本条消息的重试间隔。
	delay := 5 * time.Second * time.Duration(1<<shift)
	// retryCtx 脱离 worker 取消但保留有界超时，避免关闭瞬间的失败无法写入重试状态。
	retryCtx, retryCancel := notifierCompletionContext(ctx)
	defer retryCancel()
	// updated、err 保存状态更新结果和数据库错误。
	updated, err := n.repository.RetryOutbox(retryCtx, message.ID, workerToken, logsafe.ExternalError(cause), time.Now().Add(delay).Unix(), permanent)
	if err != nil {
		n.logger.Warn("更新通知重试状态失败", "outbox_id", message.ID, "err", err)
	} else if !updated {
		n.logger.Warn("通知重试状态未更新，租约可能已转移", "outbox_id", message.ID)
	}
}

// notificationWorkerToken 生成本轮租约的随机标识。
func notificationWorkerToken() (string, error) {
	// raw 是随机字节缓冲区。
	raw := make([]byte, 16)
	// err 保存随机源读取错误。
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}
