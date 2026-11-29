package adapter

import (
	"context"
	"log/slog"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/logsafe"
)

// PublishBatchNotifier 是批次终态上报所需的最小通知能力。
type PublishBatchNotifier interface {
	// NotifyPublishBatchFinished 上报某账号参与的批次已进入终态。
	NotifyPublishBatchFinished(ctx context.Context, accountID, batchID, status string)
}

// NotifyingItemBatchRepository 在批次自然收口成功后为每个参与账号上报一次事件，其余行为与内嵌仓储一致。
type NotifyingItemBatchRepository struct {
	*ItemBatchRepository
	// notifier 写入通知 outbox。
	notifier PublishBatchNotifier
	// logger 记录旁路查询失败。
	logger *slog.Logger
}

var _ itemapp.BatchRepository = (*NotifyingItemBatchRepository)(nil)

// NewNotifyingItemBatchRepository 构造带终态上报的批次仓储；logger 为空时使用默认记录器。
func NewNotifyingItemBatchRepository(repository *ItemBatchRepository, notifier PublishBatchNotifier, logger *slog.Logger) *NotifyingItemBatchRepository {
	if logger == nil {
		logger = slog.Default()
	}
	return &NotifyingItemBatchRepository{ItemBatchRepository: repository, notifier: notifier, logger: logger}
}

// FinalizeBatch 先收口批次，成功后读取明细账号并上报；上报失败不影响批次终态。
func (r *NotifyingItemBatchRepository) FinalizeBatch(ctx context.Context, batchID, workerToken string) (string, bool, error) {
	// status、finished、err 是底层收口结果。
	status, finished, err := r.ItemBatchRepository.FinalizeBatch(ctx, batchID, workerToken)
	if err != nil || !finished || r.notifier == nil {
		return status, finished, err
	}
	// rows、rowsErr 是批次明细，只使用其中的账号标识。
	rows, rowsErr := r.store.PublishBatches.Rows(ctx, batchID)
	if rowsErr != nil {
		r.logger.Warn("读取批次账号失败，跳过批次结束事件", "batch_id", batchID, "err", logsafe.Error(rowsErr))
		return status, finished, nil
	}
	// seen 保证每个账号只上报一次。
	seen := map[string]bool{}
	// row 是当前明细行。
	for _, row := range rows {
		if row.CookieID != "" && !seen[row.CookieID] {
			seen[row.CookieID] = true
			r.notifier.NotifyPublishBatchFinished(ctx, row.CookieID, batchID, status)
		}
	}
	return status, finished, nil
}
