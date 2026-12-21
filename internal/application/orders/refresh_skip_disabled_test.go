package orders

import (
	"context"
	"strings"
	"testing"
)

// enabledAwareRefreshRepo 在基础测试替身上实现可选的 enabledAccountLister 端口。
type enabledAwareRefreshRepo struct {
	// refreshRepositoryFake 嵌入既有订单刷新仓储替身。
	*refreshRepositoryFake
	// allIDs 保存用户拥有的全部账号标识（含已停用账号）。
	allIDs []string
	// enabledIDs 保存当前测试认为处于启用状态的账号标识列表。
	enabledIDs []string
}

// ListOwnedIDs 返回用户拥有的全部测试账号标识。
func (r *enabledAwareRefreshRepo) ListOwnedIDs(context.Context, int64) ([]string, error) {
	return append([]string(nil), r.allIDs...), nil
}

// ExistsOwned 按真实账号标识校验归属。
func (r *enabledAwareRefreshRepo) ExistsOwned(_ context.Context, _ int64, cookieID string) (bool, error) {
	return r.owned[cookieID], nil
}

// ListOwnedEnabledIDs 返回预设的已启用账号标识列表。
func (r *enabledAwareRefreshRepo) ListOwnedEnabledIDs(context.Context, int64) ([]string, error) {
	return append([]string(nil), r.enabledIDs...), nil
}

// countingSoldRuntime 包装 refreshRuntimeFake 并精确统计 FetchSoldOrders 调用次数。
type countingSoldRuntime struct {
	// refreshRuntimeFake 嵌入既有订单刷新运行时替身。
	*refreshRuntimeFake
	// soldCalls 记录实际向平台发起已售订单列表请求的次数。
	soldCalls int
}

// FetchSoldOrders 记录平台调用次数并转发给嵌入替身。
func (r *countingSoldRuntime) FetchSoldOrders(ctx context.Context, detail *PlatformRuntimeData) (RefreshSoldFetchResult, error) {
	r.soldCalls++
	return r.refreshRuntimeFake.FetchSoldOrders(ctx, detail)
}

// TestRefreshSkipsDisabledAccounts 验证批量与单账号订单同步均跳过已停用账号且不发起平台请求。
func TestRefreshSkipsDisabledAccounts(t *testing.T) {
	// repo 是区分启用与停用账号的内存仓储替身。
	repo := &enabledAwareRefreshRepo{
		refreshRepositoryFake: &refreshRepositoryFake{
			owned:  map[string]bool{"acc-on": true, "acc-off": true},
			detail: &PlatformRuntimeData{ID: "acc-on", UserID: 7, Value: "cookie"},
		},
		allIDs:     []string{"acc-on", "acc-off"},
		enabledIDs: []string{"acc-on"},
	}
	// runtime 是记录平台已售订单调用次数的替身。
	runtime := &countingSoldRuntime{
		refreshRuntimeFake: &refreshRuntimeFake{soldAvailable: true},
	}
	// service 是待测订单刷新应用服务。
	service := NewRefreshService(repo, runtime, 20)

	// result、err 保存批量刷新全部账号后的结果及错误。
	result, err := service.Refresh(context.Background(), 7, "", "")
	if err != nil {
		t.Fatalf("批量刷新不应报错: %v", err)
	}
	if result.PartialFailure || result.Summary.Failed != 0 {
		t.Fatalf("跳过停用账号不应计入失败: summary=%+v results=%+v", result.Summary, result.Results)
	}
	if runtime.soldCalls != 1 {
		t.Fatalf("预期仅同步 1 个已启用账号，实际平台调用次数=%d", runtime.soldCalls)
	}
	// skippedFound 标记结果中是否包含已停用账号的跳过记录。
	skippedFound := false
	// item 是单条账号刷新结果。
	for _, item := range result.Results {
		if item.CookieID == "acc-off" && item.Success && strings.Contains(item.Message, "已停用") {
			skippedFound = true
		}
	}
	if !skippedFound {
		t.Fatalf("结果中缺少已停用账号跳过提示: %+v", result.Results)
	}

	// singleResult、singleErr 验证显式指定停用账号时同样跳过且不调用平台。
	singleResult, singleErr := service.Refresh(context.Background(), 7, "acc-off", "")
	if singleErr != nil || singleResult.PartialFailure {
		t.Fatalf("单账号刷新停用账号不应失败: res=%+v err=%v", singleResult, singleErr)
	}
	if runtime.soldCalls != 1 {
		t.Fatalf("显式同步已停用账号不应发起平台请求，实际调用次数=%d", runtime.soldCalls)
	}
}
