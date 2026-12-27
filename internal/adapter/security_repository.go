package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	securityapp "xianyu-go/internal/application/security"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// securityPersistTimeout 是平台请求结束后写回 Cookie 的独立时限。
const securityPersistTimeout = 30 * time.Second

// errSecurityCredentialChanged 表示平台请求期间账号凭证已被登录或续期流程更新，本次会话不得写回。
var errSecurityCredentialChanged = errors.New("账号凭证已变化，请重试")

// securityPausedCode 是阻断原因没有专用错误码（签名 Token 耗尽）时返回的停止类错误码。
const securityPausedCode = "platform_query_paused"

// securityPausedError 表示账号的安全中心查询已暂停，重试不会请求平台。
type securityPausedError struct {
	// cause 是触发暂停的平台错误。
	cause error
}

// Error 返回触发暂停的平台错误说明。
func (e *securityPausedError) Error() string { return e.cause.Error() }

// Unwrap 返回触发暂停的平台错误。
func (e *securityPausedError) Unwrap() error { return e.cause }

// PlatformBlockCode 优先返回平台错误自身的停止类错误码，没有时返回通用的查询暂停码。
func (e *securityPausedError) PlatformBlockCode() string {
	// blocker 是声明了停止类错误码的平台错误。
	var blocker interface{ PlatformBlockCode() string }
	if errors.As(e.cause, &blocker) {
		// code 是平台错误自身的错误码。
		if code := blocker.PlatformBlockCode(); code != "" {
			return code
		}
	}
	return securityPausedCode
}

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
	// recovery 在平台报告登录失效时后台请求账号续期，可为空。
	recovery *SecurityRecovery
	// hold 是与后台轮询共用的账号阻断记录。
	hold *SecurityHold
	// gates 按账号标识保存容量为 1 的信号量（chan struct{}），使同账号的页面查询逐个执行；只为已通过归属校验的账号创建。
	gates sync.Map
}

// acquire 等待同账号前一个页面查询结束，返回释放函数；ctx 先结束时返回其错误。
// 取得后才读取凭证并检查阻断：排队中的查询不会在前一个触发风控后继续请求平台，也不会用过期凭证覆盖已轮换的 Cookie。
// 持有期间会执行平台请求，因此不得与账号凭证锁嵌套等待：先取本信号量，再短暂持有凭证锁。
func (r *SecurityRepository) acquire(ctx context.Context, cookieID string) (func(), error) {
	// stored 是账号对应的信号量，首次使用时创建。
	stored, _ := r.gates.LoadOrStore(cookieID, make(chan struct{}, 1))
	// gate 是类型还原后的信号量。
	gate := stored.(chan struct{})
	select {
	case gate <- struct{}{}:
		return func() { <-gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// NewSecurityRepository 构造安全中心基础设施适配器。
func NewSecurityRepository(store *db.Store, client func() mtop.Client, logger *slog.Logger, updateRunningCookie func(context.Context, string, string), recovery *SecurityRecovery, hold *SecurityHold) *SecurityRepository {
	if hold == nil {
		hold = NewSecurityHold(store)
	}
	if client == nil {
		client = func() mtop.Client { return mtop.NewClient() }
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &SecurityRepository{store: store, client: client, logger: logger, updateRunningCookie: updateRunningCookie, recovery: recovery, hold: hold}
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
	// release、acquireErr 是同账号查询的释放函数及等待被取消的错误。
	release, acquireErr := r.acquire(ctx, query.CookieID)
	if acquireErr != nil {
		return securityapp.Page{}, acquireErr
	}
	defer release()
	// latest、requestContext、session、unlock 保存远端请求使用的凭证快照、Cookie 会话与账号锁。
	latest, requestContext, session, unlock, err := r.begin(ctx, query.UserID, query.CookieID)
	if err != nil {
		return securityapp.Page{}, err
	}
	// unlock 在创建完整 Cookie 会话后立即释放，避免慢速平台 I/O 占用账号锁。
	unlock()

	// 账号仍处于阻断时直接返回原停止类错误，不向平台发请求；归属已由 begin 复核。
	if cause := r.hold.Cause(ctx, query.CookieID); cause != nil {
		if r.hold.RenewalDue(query.CookieID) {
			r.recovery.Request(ctx, *latest, cause)
		}
		return securityapp.Page{}, fmt.Errorf("%w: %w", securityapp.ErrPlatform, &securityPausedError{cause: cause})
	}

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

	// committed、persistErr 是请求后的凭证与写回错误；平台错误优先返回，写回失败不能掩盖风控或会话失效。
	committed, persistErr := commitSecuritySession(ctx, r.store, *latest, session, r.updateRunningCookie)
	if pageErr != nil {
		if persistErr != nil {
			r.logger.Warn("安全中心写回 Cookie 失败", "account_id", query.CookieID, "err", persistErr)
		}
		if r.hold.Note(committed, pageErr) {
			r.recovery.Request(ctx, committed, pageErr)
			pageErr = &securityPausedError{cause: pageErr}
		}
		return securityapp.Page{}, fmt.Errorf("%w: %w", securityapp.ErrPlatform, pageErr)
	}
	// 闲气值只请求一次且不刷新签名令牌，令牌过期不代表 Token 已耗尽，不登记阻断；风控与会话失效仍须停止。
	if scoreErr != nil && !mtop.IsMTopTokenExpiredErr(scoreErr) && r.hold.Note(committed, scoreErr) {
		r.recovery.Request(ctx, committed, scoreErr)
	}
	if persistErr != nil {
		return securityapp.Page{}, persistErr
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

// FetchViolationDetail 读取指定账号某条违规的关联商品名称与商品 ID；平台响应中的 Cookie 轮换会写回账号。
func (r *SecurityRepository) FetchViolationDetail(ctx context.Context, query securityapp.DetailQuery) (securityapp.ViolationDetail, error) {
	if r == nil || r.store == nil || r.store.Cookies == nil {
		return securityapp.ViolationDetail{}, errors.New("安全中心存储未初始化")
	}
	// release、acquireErr 是同账号查询的释放函数及等待被取消的错误。
	release, acquireErr := r.acquire(ctx, query.CookieID)
	if acquireErr != nil {
		return securityapp.ViolationDetail{}, acquireErr
	}
	defer release()
	// latest、requestContext、session、unlock 保存远端请求使用的凭证快照、Cookie 会话与账号锁。
	latest, requestContext, session, unlock, err := r.begin(ctx, query.UserID, query.CookieID)
	if err != nil {
		return securityapp.ViolationDetail{}, err
	}
	// unlock 在创建完整 Cookie 会话后立即释放，避免慢速平台 I/O 占用账号锁。
	unlock()

	// 账号仍处于阻断时直接返回原停止类错误，不向平台发请求；归属已由 begin 复核。
	if cause := r.hold.Cause(ctx, query.CookieID); cause != nil {
		if r.hold.RenewalDue(query.CookieID) {
			r.recovery.Request(ctx, *latest, cause)
		}
		return securityapp.ViolationDetail{}, fmt.Errorf("%w: %w", securityapp.ErrPlatform, &securityPausedError{cause: cause})
	}

	// fetcher、ok 将基础 MTOP 客户端投影为安全中心只读能力。
	fetcher, ok := r.mtopClient().(mtop.SecurityCenterFetcher)
	if !ok {
		return securityapp.ViolationDetail{}, errors.New("安全中心平台能力未注入")
	}
	// detail、detailErr 保存违规详情的平台结果。
	detail, detailErr := fetcher.FetchViolationDetail(requestContext, latest.Value, query.PunishID)
	// committed、persistErr 是请求后的凭证与写回错误；平台错误优先返回，写回失败不能掩盖风控或会话失效。
	committed, persistErr := commitSecuritySession(ctx, r.store, *latest, session, r.updateRunningCookie)
	if detailErr != nil {
		if persistErr != nil {
			r.logger.Warn("安全中心写回 Cookie 失败", "account_id", query.CookieID, "err", persistErr)
		}
		if r.hold.Note(committed, detailErr) {
			r.recovery.Request(ctx, committed, detailErr)
			detailErr = &securityPausedError{cause: detailErr}
		}
		return securityapp.ViolationDetail{}, fmt.Errorf("%w: %w", securityapp.ErrPlatform, detailErr)
	}
	if persistErr != nil {
		return securityapp.ViolationDetail{}, persistErr
	}
	if detail == nil {
		return securityapp.ViolationDetail{}, securityapp.ErrPlatform
	}
	return securityapp.ViolationDetail{
		PunishID:  detail.PunishID,
		ItemID:    detail.ItemID,
		ItemTitle: detail.ItemTitle,
	}, nil
}

// begin 读取并校验账号平台视图，同时创建本次请求的 Cookie 会话。
func (r *SecurityRepository) begin(ctx context.Context, userID int64, cookieID string) (*db.CookiePlatformRuntimeData, context.Context, *mtop.CookieSession, func(), error) {
	// unlock 保护账号凭证快照的读取和提交。
	unlock := r.store.LockAccountCredentials(cookieID)
	// latest、loadErr 保存平台凭证视图及读取错误。
	latest, loadErr := r.store.Cookies.GetCookiePlatformRuntimeData(ctx, cookieID)
	if errors.Is(loadErr, db.ErrNotFound) {
		unlock()
		return nil, nil, nil, func() {}, securityapp.ErrNotOwned
	}
	if loadErr != nil {
		unlock()
		return nil, nil, nil, func() {}, loadErr
	}
	if latest.UserID != userID {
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

// commitSecuritySession 在平台请求结束后加账号锁复核凭证，仅当凭证仍是请求前的 before 时写回会话轮换的 Cookie，
// 并在释放账号锁后把新值同步给运行中的账号实例。手动查询与后台轮询共用，防止旧会话覆盖请求期间更新的登录凭证。
// 返回值是本次请求最终对应的凭证：写回成功时为写回后的凭证，未写回时为 before。
func commitSecuritySession(ctx context.Context, store *db.Store, before db.CookiePlatformRuntimeData, session *mtop.CookieSession, updateRunningCookie func(context.Context, string, string)) (db.CookiePlatformRuntimeData, error) {
	// persistCtx、persistCancel 给本地写回独立时限：页面切换或关闭不能丢掉平台已换发的 Cookie。
	persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), securityPersistTimeout)
	defer persistCancel()
	ctx = persistCtx
	// unlock 保护凭证复核和写回，锁内不执行平台 I/O。
	unlock := store.LockAccountCredentials(before.ID)
	// notifyValue 保存提交成功后需要同步给运行时的最新 Cookie；通知必须在释放账号锁后执行。
	notifyValue := ""
	defer func() {
		unlock()
		if notifyValue != "" && updateRunningCookie != nil {
			updateRunningCookie(ctx, before.ID, notifyValue)
		}
	}()
	// latest、loadErr 保存远端调用后的最新账号凭证视图。
	latest, loadErr := store.Cookies.GetCookiePlatformRuntimeData(ctx, before.ID)
	if loadErr != nil {
		return before, loadErr
	}
	if latest.UserID != before.UserID || latest.Value != before.Value || latest.MetadataJSON != before.MetadataJSON {
		return before, errSecurityCredentialChanged
	}
	if session == nil {
		return before, nil
	}
	// value、snapshot、changed 保存平台会话当前状态。
	value, snapshot, changed := session.State()
	if !changed {
		return before, nil
	}
	// metadata 保存移除旧快照后待写入的新 metadata。
	metadata := cookierefresh.MetadataWithoutSnapshot(latest.MetadataJSON)
	if snapshot != nil {
		metadata = cookierefresh.MetadataWithSnapshot(latest.MetadataJSON, snapshot)
	}
	// persistErr 保存 Cookie 会话持久化错误。
	if persistErr := store.Cookies.UpdateRenewalCookie(ctx, before.ID, value, metadata, time.Now().Unix()); persistErr != nil {
		return before, persistErr
	}
	if value != before.Value {
		notifyValue = value
	}
	// committed 是写回后的凭证视图，供阻断登记作为比较基准；沿用 before 的登录与续期时间，请求期间完成的登录或续期才会被识别为更新。
	committed := before
	committed.Value, committed.MetadataJSON = value, metadata
	return committed, nil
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
