package adapter

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"xianyu-go/internal/automation"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// FetchOrderDetail 实现 automation.OrderDetailFetcher。只在本地订单缺少关键字段时
// 调用共享协调器；协调器按账号限流并合并同订单并发访问，避免成交事件触发短时间高频访问闲鱼。
func (a *Adapter) FetchOrderDetail(ctx context.Context, cookieID, orderID, itemID, buyerID, _ string) (*automation.OrderDetail, error) {
	if // detail、ok 用于本次流程后续判断的detail、ok
	detail, ok := a.localOrderDetail(ctx, orderID); ok {
		return detail, nil
	}
	if a.orderMTop == nil {
		return nil, fmt.Errorf("订单详情 MTOP 客户端未配置")
	}
	// detail、err 用于本次流程后续判断的detail、err
	detail, err := a.fetchOrderDetailAttempt(ctx, cookieID, orderID)
	if err == nil || !mtop.IsSessionExpiredErr(err) {
		return detail, err
	}
	a.logger.Warn("订单详情检测到凭证失效，开始即时续期", "account", cookieID, "order_id", orderID)
	if !a.OnPasswordLoginRefresh(ctx, cookieID) {
		return nil, fmt.Errorf("订单详情凭证失效且即时续期失败: %w", err)
	}
	a.logger.Info("Cookie 即时续期成功，重新请求订单详情", "account", cookieID, "order_id", orderID)
	return a.fetchOrderDetailAttempt(ctx, cookieID, orderID)
}

// CheckBuyerReviewStatus 实现 automation.BuyerReviewStatusChecker。
// 强制请求平台订单详情核对买家是否已评卖家，禁止本地订单字段短路；调用方应标记后台节流。
func (a *Adapter) CheckBuyerReviewStatus(ctx context.Context, cookieID, orderID string) (automation.BuyerReviewStatus, error) {
	if a == nil || a.orderMTop == nil {
		return automation.BuyerReviewStatus{}, fmt.Errorf("订单详情 MTOP 客户端未配置")
	}
	// raw、err 保存强制平台详情结果；会话失效时续期后重试一次。
	raw, err := a.fetchOrderDetailPlatformRaw(ctx, cookieID, orderID)
	if err == nil {
		return buyerReviewStatusFromDetail(raw), nil
	}
	if !mtop.IsSessionExpiredErr(err) {
		return automation.BuyerReviewStatus{}, err
	}
	a.logger.Warn("评价状态核对检测到凭证失效，开始即时续期", "account", cookieID, "order_id", orderID)
	if !a.OnPasswordLoginRefresh(ctx, cookieID) {
		return automation.BuyerReviewStatus{}, fmt.Errorf("评价状态核对凭证失效且即时续期失败: %w", err)
	}
	a.logger.Info("Cookie 即时续期成功，重新核对买家评价状态", "account", cookieID, "order_id", orderID)
	raw, err = a.fetchOrderDetailPlatformRaw(ctx, cookieID, orderID)
	if err != nil {
		return automation.BuyerReviewStatus{}, err
	}
	return buyerReviewStatusFromDetail(raw), nil
}

// buyerReviewStatusFromDetail 把平台订单详情中的买家评价字段映射为自动化核对结果。
func buyerReviewStatusFromDetail(detail *mtop.OrderDetailResult) automation.BuyerReviewStatus {
	if detail == nil {
		return automation.BuyerReviewStatus{}
	}
	return automation.BuyerReviewStatus{Known: detail.BuyerRatedKnown, Rated: detail.BuyerRated}
}

// fetchOrderDetailAttempt 封装fetch订单Detail尝试次数业务协调。
func (a *Adapter) fetchOrderDetailAttempt(ctx context.Context, cookieID, orderID string) (*automation.OrderDetail, error) {
	// 等待其他同订单调用期间本地事实可能已经补齐，再检查一次避免无意义平台请求。
	if detail, ok := a.localOrderDetail(ctx, orderID); ok {
		return detail, nil
	}
	// raw、err 保存强制平台详情及错误。
	raw, err := a.fetchOrderDetailPlatformRaw(ctx, cookieID, orderID)
	if err != nil {
		return nil, err
	}
	return &automation.OrderDetail{
		Quantity: raw.Quantity, SpecName: raw.SpecName, SpecValue: raw.SpecValue,
		Amount: raw.Amount, OrderStatus: raw.OrderStatus,
	}, nil
}

// fetchOrderDetailPlatformRaw 始终访问平台订单详情，不读取本地订单短路结果。
// 评价赠品平台核对必须使用该路径，避免“本地规格齐全”被误当成买家已评证据。
func (a *Adapter) fetchOrderDetailPlatformRaw(ctx context.Context, cookieID, orderID string) (*mtop.OrderDetailResult, error) {
	if a.orderMTop == nil {
		return nil, fmt.Errorf("订单详情 MTOP 客户端未配置")
	}
	// credentialUnlock 用于本次流程后续判断的credentialUnlock
	credentialUnlock := a.store.LockAccountCredentials(cookieID)
	// credentialLocked 标识当前调用是否持有账号凭证锁。
	credentialLocked := true
	defer func() {
		if credentialLocked {
			credentialUnlock()
		}
	}()
	platformData, err := a.store.Cookies.GetCookiePlatformRuntimeData(ctx, cookieID) // platformData 只包含订单 MTOP 请求所需的 Cookie 与 metadata。
	if err != nil {
		return nil, fmt.Errorf("读取订单账号最新 Cookie: %w", err)
	}
	if strings.TrimSpace(platformData.Value) == "" && !hasCompleteCookieSnapshot(platformData.MetadataJSON) {
		return nil, fmt.Errorf("订单账号 %s Cookie 为空", cookieID)
	}
	// cookieStr 用于本次流程后续判断的登录凭证Str
	cookieStr := platformData.Value
	// requestCtx 用于本次流程后续判断的请求Ctx
	var requestCtx context.Context
	// cookieSession 用于本次流程后续判断的登录凭证会话
	var cookieSession *mtop.CookieSession
	if // snapshot、complete 用于本次流程后续判断的snapshot、complete
	snapshot, complete := cookierefresh.SnapshotFromMetadataOK(platformData.MetadataJSON); complete {
		requestCtx, cookieSession = mtop.WithCookieSnapshot(ctx, snapshot)
	} else {
		requestCtx, cookieSession = mtop.WithFlatCookieSession(ctx, cookieStr)
	}
	// 账号凭证快照已读取完成；慢速 MTOP 请求不得继续持有共享凭证锁。
	credentialUnlock()
	credentialLocked = false
	// detail、fetchErr 保存共享限流和同订单去重后的平台详情结果及错误。
	detail, fetchErr := a.orderDetails.Fetch(requestCtx, cookieID, orderID, cookieStr, a.orderMTop)
	// authoritativeCookies、authoritativeSnapshot、sessionChanged 用于本次流程后续判断的authoritativeCookies、authoritativeSnapshot、sessionChanged
	authoritativeCookies, authoritativeSnapshot, sessionChanged := cookieSession.State()
	// credentialUnlock 保存重新进入凭证提交临界区的释放函数。
	credentialUnlock = a.store.LockAccountCredentials(cookieID)
	credentialLocked = true
	// latestPlatformData 和 reloadErr 保存外部调用完成后的最新凭证快照及重读错误。
	latestPlatformData, reloadErr := a.store.Cookies.GetCookiePlatformRuntimeData(ctx, cookieID)
	if reloadErr != nil {
		fetchErr = errors.Join(fetchErr, fmt.Errorf("重读订单账号最新 Cookie: %w", reloadErr))
	} else if latestPlatformData.Value != platformData.Value || latestPlatformData.MetadataJSON != platformData.MetadataJSON {
		// 凭证在外部调用期间已被其他流程更新，丢弃旧快照响应，避免覆盖更新后的状态。
		sessionChanged = false
		authoritativeSnapshot = nil
	} else if sessionChanged {
		// metadata 用于本次流程后续判断的metadata
		metadata := cookierefresh.MetadataWithoutSnapshot(latestPlatformData.MetadataJSON)
		if authoritativeSnapshot != nil {
			metadata = cookierefresh.MetadataWithSnapshot(latestPlatformData.MetadataJSON, authoritativeSnapshot)
		}
		if // persistErr 用于本次流程后续判断的persistErr
		persistErr := a.store.Cookies.UpdateRenewalCookie(ctx, cookieID, authoritativeCookies, metadata, time.Now().Unix()); persistErr != nil {
			fetchErr = errors.Join(fetchErr, fmt.Errorf("保存订单详情响应 Cookie: %w", persistErr))
		} else {
			cookieStr = authoritativeCookies
			a.wakeCredentialBlockedAutomation(ctx, cookieID)
		}
	}
	if fetchErr != nil {
		return nil, fetchErr
	}
	if detail == nil {
		return nil, errors.New("订单详情 MTOP 接口返回空结果")
	}
	if reloadErr == nil && latestPlatformData.Value == platformData.Value && latestPlatformData.MetadataJSON == platformData.MetadataJSON && !sessionChanged && authoritativeSnapshot == nil && detail.UpdatedCookies != "" && detail.UpdatedCookies != cookieStr {
		// metadata 用于本次流程后续判断的metadata
		metadata := cookierefresh.MetadataWithoutSnapshot(latestPlatformData.MetadataJSON)
		if // err 用于本次流程后续判断的err
		err := a.store.Cookies.UpdateRenewalCookie(ctx, cookieID, detail.UpdatedCookies, metadata, time.Now().Unix()); err != nil {
			return nil, fmt.Errorf("保存订单详情响应 Cookie: %w", err)
		}
		a.wakeCredentialBlockedAutomation(ctx, cookieID)
	}
	// 外部调用产生的凭证结果已处理完成，释放短暂提交临界区。
	credentialUnlock()
	credentialLocked = false
	return detail, nil
}

// wakeCredentialBlockedAutomation 封装wakeCredentialBlocked自动化业务协调。
func (a *Adapter) wakeCredentialBlockedAutomation(ctx context.Context, cookieID string) {
	if a.credentialWake == nil {
		return
	}
	if // err 用于本次流程后续判断的err
	err := a.credentialWake.WakeCredentialBlocked(ctx, cookieID); err != nil {
		a.logger.Warn("Cookie 更新后唤醒自动化任务失败", "account", cookieID, "err", err)
	}
}

// hasCompleteCookieSnapshot 封装hasComplete登录凭证Snapshot业务协调。
func hasCompleteCookieSnapshot(metadata string) bool {
	// ok 用于本次流程后续判断的ok
	_, ok := cookierefresh.SnapshotFromMetadataOK(metadata)
	return ok
}

// localOrderDetail 命中本地完整订单时直接返回，避免不必要的 MTOP 请求。
func (a *Adapter) localOrderDetail(ctx context.Context, orderID string) (*automation.OrderDetail, bool) {
	// order、err 用于本次流程后续判断的order、err
	order, err := a.store.Orders.Get(ctx, orderID)
	if err != nil || order == nil {
		return nil, false
	}
	if order.Amount == "" || order.Quantity == "" || order.SpecName == "" || order.SpecValue == "" {
		return nil, false
	}
	return &automation.OrderDetail{
		Quantity: order.Quantity, SpecName: order.SpecName, SpecValue: order.SpecValue,
		Amount: order.Amount, OrderStatus: order.OrderStatus,
	}, true
}

// 编译期保证 *Adapter 同时实现订单详情查询与买家评价状态核对。
var (
	_ automation.OrderDetailFetcher       = (*Adapter)(nil)
	_ automation.BuyerReviewStatusChecker = (*Adapter)(nil)
)
