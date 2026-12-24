package account

import (
	"context"
	"errors"
	"testing"
)

// disableAwareRepository 记录补偿停用写入时上下文是否仍有效。
type disableAwareRepository struct {
	// fakeSettingsRepository 提供其余默认仓储行为。
	fakeSettingsRepository
	// disabled 表示账号是否已被写回停用。
	disabled bool
}

// SetStatusOwned 在上下文已取消时失败，否则记录停用写入。
func (r *disableAwareRepository) SetStatusOwned(ctx context.Context, _ int64, _ string, enabled bool, _ string) error {
	if !enabled {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.disabled = true
	}
	return nil
}

// TestCompensateDisabledSurvivesRequestCancel 验证请求取消后仍能把启动失败的账号写回停用。
func TestCompensateDisabledSurvivesRequestCancel(t *testing.T) {
	// repository 记录停用写入。
	repository := &disableAwareRepository{}
	// service、err 是设置服务及构造错误。
	service, err := NewSettingsService(repository, &fakeSettingsRuntime{})
	if err != nil {
		t.Fatal(err)
	}
	// ctx 是已取消的请求上下文。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// writeErr 是补偿写入结果。
	if writeErr := service.compensateDisabled(ctx, 1, "acc", "runtime_start_failed"); writeErr != nil || !repository.disabled {
		t.Fatalf("err=%v disabled=%v", writeErr, repository.disabled)
	}
}

// TestQRLoginBindsProxyEvenWhenSnapshotFails 验证新账号快照写入失败时仍完成代理绑定，避免下次启动直连平台。
func TestQRLoginBindsProxyEvenWhenSnapshotFails(t *testing.T) {
	// snapshotErr 是快照写入故障。
	snapshotErr := errors.New("snapshot failed")
	// lifecycle 记录运行时动作。
	lifecycle := &fakeQRLoginLifecycle{}
	// base、err 是扫码登录服务及构造错误。
	base, err := NewQRLoginService(&fakeQRLoginRepository{findErr: ErrNotFound, snapshotErr: snapshotErr}, lifecycle)
	if err != nil {
		t.Fatal(err)
	}
	// binder 记录代理绑定。
	binder := &recordingProxyBinder{lifecycle: lifecycle}
	// proxyID 是所选代理。
	proxyID := int64(5)
	// persistErr 是登录持久化结果。
	_, persistErr := base.WithProxyBinder(binder).PersistSuccess(context.Background(), QRLoginInput{UserID: 1, ScannedAccountID: "new", Cookies: "c", Snapshot: []CookieSnapshot{{}}, ApplyProxy: true, ProxyID: &proxyID})
	if !errors.Is(persistErr, snapshotErr) || len(binder.bound) != 1 || lifecycle.calls != 0 {
		t.Fatalf("err=%v bound=%v lifecycle=%d", persistErr, binder.bound, lifecycle.calls)
	}
}
