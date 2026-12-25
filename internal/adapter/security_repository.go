package adapter

import (
	"context"
	"errors"
	"log/slog"
	"time"

	securityapp "xianyu-go/internal/application/security"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// SecurityRepository 将安全中心只读查询适配到数据库、MTOP 与账号运行时。
type SecurityRepository struct {
	// store 提供账号凭证与归属读取能力。
	store *db.Store
	// client 返回平台 MTOP 客户端，允许运行时注入测试客户端。
	client func() mtop.Client
	// logger 记录不含凭证的查询阶段信息。
	logger *slog.Logger
	// updateRunningCookie 将平台返回的新 Cookie 同步到运行中的账号实例。
	updateRunningCookie func(context.Context, string, string)
	// recoverExpiredSession 仅在平台明确报告 Session 过期时触发账号恢复。
	recoverExpiredSession func(context.Context, string, error)
}

// NewSecurityRepository 构造安全中心基础设施适配器。
func NewSecurityRepository(store *db.Store, client func() mtop.Client, logger *slog.Logger, updateRunningCookie func(context.Context, string, string), recoverExpiredSession func(context.Context, string, error)) *SecurityRepository {
	if client == nil {
		client = func() mtop.Client { return mtop.NewClient() }
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &SecurityRepository{store: store, client: client, logger: logger, updateRunningCookie: updateRunningCookie, recoverExpiredSession: recoverExpiredSession}
}

// OwnsAccount 按非敏感所有者字段判断用户是否拥有账号。
func (r *SecurityRepository) OwnsAccount(ctx context.Context, userID int64, cookieID string) (bool, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil {
		return false, errors.New("安全中心存储未初始化")
	}
	// ownerID、ownerErr 保存只读取账号归属的查询结果。
	ownerID, ownerErr := r.store.Cookies.GetOwnerID(ctx, cookieID)
	if errors.Is(ownerErr, db.ErrNotFound) {
		return false, nil
	}
	if ownerErr != nil {
		return false, ownerErr
	}
	return ownerID == userID, nil
}

// FetchViolations 读取指定账号的一页违规记录并附带闲气值；平台响应中的 Cookie 轮换会写回账号。
func (r *SecurityRepository) FetchViolations(ctx context.Context, query securityapp.Query) (securityapp.Page, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil {
		return securityapp.Page{}, errors.New("安全中心存储未初始化")
	}
	// latest、requestContext、session、unlock 保存远端请求使用的凭证快照、Cookie 会话与账号锁。
	latest, requestContext, session, unlock, err := r.begin(ctx, query)
	if err != nil {
		return securityapp.Page{}, err
	}
	// unlock 在创建完整 Cookie 会话后立即释放，避免慢速平台 I/O 占用账号锁。
	unlock()

	// fetcher、ok 将基础 MTOP 客户端投影为安全中心只读能力。
	fetcher, ok := r.mtopClient().(mtop.SecurityCenterFetcher)
	if !ok {
		return securityapp.Page{}, errors.New("安全中心平台能力未注入")
	}
	// page、pageErr 保存违规列表平台结果。
	page, pageErr := fetcher.FetchViolationListPage(requestContext, latest.Value, query.PageNumber, query.PageSize, query.StatusList)
	// score、scoreErr 保存闲气值平台结果；列表失败时不发起闲气值请求，避免风控时多发一次请求。
	var (
		score    *mtop.SecurityScore
		scoreErr error
	)
	if pageErr == nil && page != nil {
		score, scoreErr = fetcher.FetchSecurityScore(requestContext, latest.Value)
	}

	// finishRemote 复核账号并写回平台请求期间轮换的 Cookie 会话。
	if persistErr := r.finishRemote(ctx, query, latest, session); persistErr != nil {
		return securityapp.Page{}, persistErr
	}
	if pageErr != nil {
		r.recoverExpired(ctx, query.CookieID, pageErr)
		return securityapp.Page{}, securityapp.ErrPlatform
	}
	if page == nil {
		return securityapp.Page{}, securityapp.ErrPlatform
	}
	// 闲气值按尽力而为读取：失败不阻断违规列表，但返回 nil 让页面显示“读取失败”。
	var scoreValue *int
	if scoreErr != nil {
		if r.logger != nil {
			r.logger.Warn("安全中心闲气值读取失败", "account_id", query.CookieID, "err", scoreErr)
		}
	} else if score != nil {
		// value 保存读取到的闲气值，仅供本次响应返回。
		value := score.Score
		scoreValue = &value
	}
	// violations 保存转换后的违规记录视图。
	violations := make([]securityapp.Violation, 0, len(page.Items))
	// item 是当前遍历的违规记录。
	for _, item := range page.Items {
		violations = append(violations, securityapp.Violation{
			PunishID:      item.PunishID,
			Title:         item.Title,
			Reason:        item.Reason,
			Impact:        item.Impact,
			Point:         item.Point,
			PunishTime:    item.PunishTime,
			PunishEndTime: item.PunishEndTime,
			Status:        item.Status,
			StatusText:    item.StatusText,
			RuleCode:      item.RuleCode,
		})
	}
	return securityapp.Page{
		Score:      scoreValue,
		Violations: violations,
		Total:      page.TotalCount,
		Page:       query.PageNumber,
		PageSize:   query.PageSize,
		HasNext:    page.NextPage,
	}, nil
}

// begin 读取并校验账号平台视图，同时创建本次请求的 Cookie 会话。
func (r *SecurityRepository) begin(ctx context.Context, query securityapp.Query) (*db.CookiePlatformRuntimeData, context.Context, *mtop.CookieSession, func(), error) {
	// unlock 保护账号凭证快照的读取和提交。
	unlock := r.store.LockAccountCredentials(query.CookieID)
	// latest、loadErr 保存平台凭证视图及读取错误。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, query.CookieID)
	if errors.Is(loadErr, db.ErrNotFound) {
		unlock()
		return nil, nil, nil, func() {}, securityapp.ErrNotOwned
	}
	if loadErr != nil {
		unlock()
		return nil, nil, nil, func() {}, loadErr
	}
	if latest.UserID != query.UserID {
		unlock()
		return nil, nil, nil, func() {}, securityapp.ErrNotOwned
	}
	if !hasStoredCredential(latest) {
		unlock()
		return nil, nil, nil, func() {}, errors.New("账号凭证缺失，无法查询安全中心")
	}
	// requestContext、session 保存平台调用需要的 Cookie 会话上下文。
	requestContext, session := withCookieSnapshot(ctx, latest)
	return &latest, requestContext, session, unlock, nil
}

// finishRemote 在远端调用后复核账号并写回 Cookie 会话变化。
func (r *SecurityRepository) finishRemote(ctx context.Context, query securityapp.Query, detail *db.CookiePlatformRuntimeData, session *mtop.CookieSession) error {
	// unlock 保护远端调用完成后的凭证复核和写回。
	unlock := r.store.LockAccountCredentials(query.CookieID)
	// notifyValue 保存提交成功后需要同步给运行时的最新 Cookie；通知必须在释放账号锁后执行。
	notifyValue := ""
	defer func() {
		unlock()
		if notifyValue != "" {
			r.notifyRunningCookie(ctx, query.CookieID, notifyValue)
		}
	}()
	// latest、loadErr 保存远端调用后的最新账号凭证视图。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, query.CookieID)
	if loadErr != nil {
		return loadErr
	}
	if latest.UserID != query.UserID {
		return errors.New("账号凭证已变化，请重试")
	}
	// changed 表示远端调用期间凭证是否被其他流程更新。
	if latest.Value != detail.Value || latest.MetadataJSON != detail.MetadataJSON {
		return errors.New("账号凭证已变化，请重试")
	}
	// value、valueChanged、handled、persistErr 保存 Cookie 会话提交结果。
	value, valueChanged, handled, persistErr := r.persistSession(ctx, latest, session)
	if persistErr != nil {
		return persistErr
	}
	if handled && valueChanged {
		notifyValue = value
	}
	return nil
}

// persistSession 保存完整 Cookie Jar 或平面 Cookie 的会话变化。
func (r *SecurityRepository) persistSession(ctx context.Context, detail db.CookiePlatformRuntimeData, session *mtop.CookieSession) (string, bool, bool, error) {
	if session == nil {
		return "", false, false, nil
	}
	// value、snapshot、changed 保存平台会话当前状态。
	value, snapshot, changed := session.State()
	if !changed {
		return detail.Value, false, snapshot != nil, nil
	}
	// metadata 保存移除旧快照后待写入的新 metadata。
	metadata := cookierefresh.MetadataWithoutSnapshot(detail.MetadataJSON)
	if snapshot != nil {
		metadata = cookierefresh.MetadataWithSnapshot(detail.MetadataJSON, snapshot)
	}
	// err 保存 Cookie 会话持久化错误。
	err := r.store.Cookies.UpdateRenewalCookie(ctx, detail.ID, value, metadata, time.Now().Unix())
	return value, value != detail.Value, true, err
}

// notifyRunningCookie 将平台返回的 Cookie 更新到运行中的账号实例。
func (r *SecurityRepository) notifyRunningCookie(ctx context.Context, cookieID, value string) {
	if r.updateRunningCookie != nil && value != "" {
		r.updateRunningCookie(ctx, cookieID, value)
	}
}

// recoverExpired 在平台会话过期时通知账号恢复协调器。
func (r *SecurityRepository) recoverExpired(ctx context.Context, cookieID string, err error) {
	if r.recoverExpiredSession != nil && err != nil {
		r.recoverExpiredSession(ctx, cookieID, err)
	}
}

// mtopClient 返回当前安全中心查询使用的平台客户端，并在测试构造缺失时提供默认实现。
func (r *SecurityRepository) mtopClient() mtop.Client {
	if r != nil && r.client != nil {
		// client 表示当前回调返回的平台客户端。
		if client := r.client(); client != nil {
			return client
		}
	}
	return mtop.NewClient()
}
