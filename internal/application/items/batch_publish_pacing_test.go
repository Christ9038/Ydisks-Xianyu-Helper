package items

import (
	"context"
	"errors"
	"testing"
	"time"
)

// classifiedFinalizeRepository 记录未完成行收口时使用的失败分类与续租次数。
type classifiedFinalizeRepository struct {
	// batchRunnerRepository 提供其余默认仓储行为。
	*batchRunnerRepository
	// failureKind 是最近一次收口使用的失败分类。
	failureKind string
	// renewals 是租约续期次数。
	renewals int
	// renewed 是续租是否仍命中当前 worker。
	renewed bool
}

// FinalizeInterrupted 记录失败分类后沿用默认收口行为。
func (r *classifiedFinalizeRepository) FinalizeInterrupted(ctx context.Context, batchID, token, message, failureKind string) (string, bool, error) {
	r.failureKind = failureKind
	return r.batchRunnerRepository.FinalizeInterrupted(ctx, batchID, token, message, failureKind)
}

// RenewBatchLease 统计续租并返回预置的命中结果。
func (r *classifiedFinalizeRepository) RenewBatchLease(context.Context, string, string, int64) (bool, error) {
	r.renewals++
	return r.renewed, nil
}

// TestBatchRunnerPlatformAbortIsNotAutoResumable 验证平台阻断的批次以“需手动重试”分类收口，恢复扫描不会自动续跑。
func TestBatchRunnerPlatformAbortIsNotAutoResumable(t *testing.T) {
	// riskErr 模拟平台风控错误。
	riskErr := errors.New("RGV587")
	// repository 保存两条待发布明细。
	repository := &classifiedFinalizeRepository{renewed: true, batchRunnerRepository: &batchRunnerRepository{rows: []BatchRow{{ID: 1, BatchID: "b"}, {ID: 2, BatchID: "b"}}, batch: BatchInfo{ID: "b", UserID: 7, Status: "running", WorkerToken: "worker"}}}
	// runner、err 是把任何发布错误都视为平台阻断的 worker 及构造错误。
	runner, err := NewBatchRunner(repository, &batchRunnerPublisher{err: riskErr}, BatchRunOptions{
		Wait:             func(context.Context, time.Duration) error { return nil },
		ShouldAbortBatch: func(error) bool { return true },
	})
	if err != nil {
		t.Fatal(err)
	}
	// runErr 是批次运行结果，必须保留平台错误。
	if runErr := runner.Run(context.Background(), 7, "b", "worker", false); !errors.Is(runErr, riskErr) {
		t.Fatalf("runErr=%v", runErr)
	}
	if repository.failureKind != BatchFailurePlatformBlocked {
		t.Fatalf("failureKind=%q", repository.failureKind)
	}
}

// TestBatchRunnerWaitPublishSlotRenewsLease 验证长等待分段续租、总时长不变，租约丢失或取消时立即停止。
func TestBatchRunnerWaitPublishSlotRenewsLease(t *testing.T) {
	// repository 只用于统计续租。
	repository := &classifiedFinalizeRepository{renewed: true, batchRunnerRepository: &batchRunnerRepository{}}
	// waited 累计实际等待时长。
	var waited time.Duration
	// waitErr 是等待函数返回的预置错误。
	var waitErr error
	// runner、err 是租约为 3 分钟的 worker 及构造错误。
	runner, err := NewBatchRunner(repository, &batchRunnerPublisher{}, BatchRunOptions{LeaseDuration: 3 * time.Minute, Wait: func(_ context.Context, step time.Duration) error { // step 是本段等待时长。
		waited += step
		return waitErr
	}})
	if err != nil {
		t.Fatal(err)
	}
	// slotErr 是等待发布时隙的结果。
	if slotErr := runner.waitPublishSlot(context.Background(), "b", "worker", 150*time.Second); slotErr != nil || waited != 150*time.Second || repository.renewals != 3 {
		t.Fatalf("err=%v waited=%v renewals=%d", slotErr, waited, repository.renewals)
	}
	repository.renewed = false
	// slotErr 是租约被接管后的结果。
	if slotErr := runner.waitPublishSlot(context.Background(), "b", "worker", 150*time.Second); slotErr == nil || repository.renewals != 4 {
		t.Fatalf("租约丢失后应停止等待: err=%v renewals=%d", slotErr, repository.renewals)
	}
	waitErr = context.Canceled
	// slotErr 是等待被取消后的结果。
	if slotErr := runner.waitPublishSlot(context.Background(), "b", "worker", time.Second); !errors.Is(slotErr, context.Canceled) {
		t.Fatalf("取消应原样返回: %v", slotErr)
	}
}
