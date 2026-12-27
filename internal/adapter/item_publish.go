package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	itemapp "xianyu-go/internal/application/items"
	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
)

// ItemPublishPort 将 MTOP、Cookie 会话与运行时同步适配为商品发布端口。
type ItemPublishPort struct {
	// store 提供平台凭证读取、凭证锁和 Cookie 写回能力。
	store *db.Store
	// client 返回商品发布平台客户端，允许运行时注入测试客户端。
	client func() mtop.Client
	// logger 记录不含凭证内容的发布适配阶段信息。
	logger *slog.Logger
	// updateRunningCookie 将平台返回的新 Cookie 同步到运行中的账号实例。
	updateRunningCookie func(context.Context, string, string)
	// recoverExpiredSession 仅在平台明确报告 Session 过期时触发账号恢复；Token 由底层请求内部刷新。
	recoverExpiredSession func(context.Context, string, error) bool
}

// NewItemPublishPort 构造单商品发布基础设施端口。
func NewItemPublishPort(store *db.Store, client func() mtop.Client, logger *slog.Logger, updateRunningCookie func(context.Context, string, string), recoverExpiredSession func(context.Context, string, error) bool) *ItemPublishPort {
	// resolvedLogger 保存可用于记录发布适配错误的日志器。
	resolvedLogger := logger
	if resolvedLogger == nil {
		resolvedLogger = slog.Default()
	}
	return &ItemPublishPort{store: store, client: client, logger: resolvedLogger, updateRunningCookie: updateRunningCookie, recoverExpiredSession: recoverExpiredSession}
}

// categoryRecommender 是 MTOP 类目推荐能力的适配器内部契约。
type categoryRecommender interface {
	// RecommendPublishCategory 根据关键词返回平台类目及可能刷新的 Cookie。
	RecommendPublishCategory(context.Context, string, string) (mtop.PublishCategory, string, error)
}

// categoryCandidateRecommender 是可选的 MTOP 候选类目能力；未实现时退回只返回主推荐的单项接口。
type categoryCandidateRecommender interface {
	// RecommendPublishCategoryCandidates 根据关键词一次性返回主推荐在首位的候选类目及可能刷新的 Cookie。
	RecommendPublishCategoryCandidates(context.Context, string, string) ([]mtop.PublishCategory, string, error)
}

// RecommendCategory 读取账号平台凭证、调用类目推荐并提交响应会话变化。
func (p *ItemPublishPort) RecommendCategory(ctx context.Context, userID int64, cookieID, keyword string) (itemapp.CategoryRecommendation, error) {
	if p == nil || p.store == nil || p.store.Cookies == nil {
		return itemapp.CategoryRecommendation{}, errors.New("商品发布存储未初始化")
	}
	// recommender 和 ok 表示当前 MTOP 客户端是否支持类目推荐。
	recommender, ok := p.mtopClient().(categoryRecommender)
	if !ok {
		return itemapp.CategoryRecommendation{}, itemapp.ErrCategoryUnsupported
	}
	// unlock 保护凭证快照读取，远端调用前会释放该锁。
	unlock := p.store.LockAccountCredentials(cookieID)
	// latest 和 loadErr 保存账号平台凭证视图及读取错误。
	latest, loadErr := p.store.Cookies.GetCookiePlatformRuntimeData(ctx, cookieID)
	if loadErr != nil || latest.UserID != userID || !hasStoredCredential(latest) {
		unlock()
		return itemapp.CategoryRecommendation{}, itemapp.ErrCategoryCredentialChanged
	}
	// requestCtx 和 cancel 控制类目推荐远端调用的最长时间。
	requestCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// mtopCtx 和 cookieSession 保存带凭证快照的平台上下文及会话。
	mtopCtx, cookieSession := withCookieSnapshot(requestCtx, latest)
	// initialValue 和 initialMetadata 保存远端调用前的凭证版本。
	initialValue, initialMetadata := latest.Value, latest.MetadataJSON
	unlock()

	// candidates、updatedCookies 和 callErr 保存平台候选类目、刷新 Cookie 与调用错误。
	candidates, updatedCookies, callErr := recommendCategoryCandidates(mtopCtx, recommender, latest.Value, strings.TrimSpace(keyword))
	// runtimeCookie 和 persistErr 保存会话写回后的运行时 Cookie 与错误。
	runtimeCookie, persistErr := p.persistCategorySession(ctx, userID, cookieID, initialValue, initialMetadata, cookieSession, updatedCookies)
	if runtimeCookie != "" && p.updateRunningCookie != nil {
		p.updateRunningCookie(ctx, cookieID, runtimeCookie)
	}
	if persistErr != nil {
		return itemapp.CategoryRecommendation{}, errors.Join(itemapp.ErrCategoryPersistence, persistErr)
	}
	if callErr != nil {
		if errors.Is(callErr, mtop.ErrPublishCategoryUnrecognized) {
			return itemapp.CategoryRecommendation{}, errors.Join(itemapp.ErrCategoryUnrecognized, callErr)
		}
		return itemapp.CategoryRecommendation{}, callErr
	}
	// applicationCandidates 保存转换为应用层模型的候选类目，首项即主推荐。
	applicationCandidates := make([]itemapp.BatchPreviewCategory, 0, len(candidates))
	// candidate 表示当前待转换的平台候选类目。
	for _, candidate := range candidates {
		applicationCandidates = append(applicationCandidates, itemapp.BatchPreviewCategory{CatID: candidate.CatID, CatName: candidate.CatName, ChannelCatID: candidate.ChannelCatID, TBCatID: candidate.TBCatID})
	}
	if len(applicationCandidates) == 0 {
		return itemapp.CategoryRecommendation{}, errors.Join(itemapp.ErrCategoryUnrecognized, mtop.ErrPublishCategoryUnrecognized)
	}
	return itemapp.CategoryRecommendation{Category: applicationCandidates[0], Candidates: applicationCandidates}, nil
}

// recommendCategoryCandidates 优先使用候选类目能力；客户端只支持单项推荐时返回仅含主推荐的列表。
func recommendCategoryCandidates(ctx context.Context, recommender categoryRecommender, cookies, keyword string) ([]mtop.PublishCategory, string, error) {
	// candidateRecommender、ok 表示客户端是否实现候选类目能力。
	if candidateRecommender, ok := recommender.(categoryCandidateRecommender); ok {
		return candidateRecommender.RecommendPublishCategoryCandidates(ctx, cookies, keyword)
	}
	// category、updated、err 保存单项推荐结果、刷新 Cookie 和错误。
	category, updated, err := recommender.RecommendPublishCategory(ctx, cookies, keyword)
	if err != nil {
		return nil, updated, err
	}
	return []mtop.PublishCategory{category}, updated, nil
}

// persistCategorySession 在远端调用后复核凭证并保存完整会话或平面 Cookie。
func (p *ItemPublishPort) persistCategorySession(ctx context.Context, userID int64, cookieID, initialValue, initialMetadata string, session *mtop.CookieSession, updatedCookies string) (string, error) {
	return p.persistPlatformSession(ctx, userID, cookieID, initialValue, initialMetadata, session, updatedCookies, itemapp.ErrCategoryCredentialChanged)
}

// persistPlatformSession 在平台调用后复核账号归属和凭证版本，再保存 Cookie Jar 或平面 Cookie。
// credentialChanged 是凭证在调用期间变化时返回给调用方的领域错误；updatedCookies 为空表示没有平面 Cookie 需要写回。
func (p *ItemPublishPort) persistPlatformSession(ctx context.Context, userID int64, cookieID, initialValue, initialMetadata string, session *mtop.CookieSession, updatedCookies string, credentialChanged error) (string, error) {
	// unlock 保护远端调用完成后的凭证复核与会话写回。
	unlock := p.store.LockAccountCredentials(cookieID)
	defer unlock()
	// latest 和 loadErr 保存远端调用后的凭证视图及读取错误。
	latest, loadErr := p.store.Cookies.GetCookiePlatformRuntimeData(ctx, cookieID)
	if loadErr != nil || latest.UserID != userID || latest.Value != initialValue || latest.MetadataJSON != initialMetadata {
		return "", credentialChanged
	}
	// value、valueChanged、handled 和 persistErr 保存会话转换结果及写回错误。
	value, valueChanged, handled, persistErr := p.persistSession(ctx, latest, session)
	if persistErr != nil {
		return "", persistErr
	}
	if handled && valueChanged {
		return value, nil
	}
	if !handled && updatedCookies != "" && updatedCookies != latest.Value {
		// err 表示平面 Cookie 写回错误。
		if err := p.store.Cookies.UpdateValueOwned(ctx, cookieID, updatedCookies, userID); err != nil {
			return "", err
		}
		return updatedCookies, nil
	}
	return "", nil
}

// DownShelf 在闲鱼平台下架商品，并按账号凭证锁和会话快照规则提交响应 Cookie。
func (p *ItemPublishPort) DownShelf(ctx context.Context, userID int64, cookieID, itemID string) (itemapp.DownShelfOutcome, error) {
	if p == nil || p.store == nil || p.store.Cookies == nil {
		return itemapp.DownShelfOutcome{}, errors.New("商品下架存储未初始化")
	}
	// lifecycleClient、ok 保存当前 MTOP 客户端的可选商品生命周期能力。
	lifecycleClient, ok := p.mtopClient().(mtop.ItemLifecycleClient)
	if !ok {
		return itemapp.DownShelfOutcome{}, itemapp.ErrDownShelfUnsupported
	}
	// unlock 保护账号凭证快照读取与远端调用后的提交复核。
	unlock := p.store.LockAccountCredentials(cookieID)
	// latest、loadErr 保存加锁后读取的平台凭证视图。
	latest, loadErr := p.store.Cookies.GetCookiePlatformRuntimeData(ctx, cookieID)
	if loadErr != nil || latest.UserID != userID || !hasStoredCredential(latest) {
		unlock()
		return itemapp.DownShelfOutcome{}, itemapp.ErrDownShelfCredentialChanged
	}
	// requestCtx、cancel 控制单次下架请求及其 Token 续期流程的最长执行时间。
	requestCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// mtopCtx、cookieSession 保存带当前凭证快照的平台调用上下文。
	mtopCtx, cookieSession := withCookieSnapshot(requestCtx, latest)
	// initialValue、initialMetadata 保存远端调用前的凭证版本，用于提交阶段防止覆盖并发更新。
	initialValue, initialMetadata := latest.Value, latest.MetadataJSON
	unlock()
	// result、callErr 保存平台下架结果和 MTOP 错误。
	result, callErr := lifecycleClient.DownShelfItem(mtopCtx, latest.Value, itemID)
	// runtimeCookie、persistErr 保存响应 Cookie 写回后的运行时同步值和持久化错误。
	runtimeCookie, persistErr := p.persistDownShelfSession(ctx, userID, cookieID, initialValue, initialMetadata, cookieSession, result, callErr)
	if runtimeCookie != "" && p.updateRunningCookie != nil {
		p.updateRunningCookie(ctx, cookieID, runtimeCookie)
	}
	if callErr != nil {
		if persistErr != nil {
			callErr = errors.Join(callErr, fmt.Errorf("保存下架响应 Cookie: %w", persistErr))
		}
		if mtop.IsSessionExpiredErr(callErr) {
			p.recoverExpired(ctx, cookieID, callErr)
		}
		return itemapp.DownShelfOutcome{}, callErr
	}
	if result == nil || !result.Success {
		return itemapp.DownShelfOutcome{}, errors.New("闲鱼下架接口未确认成功")
	}
	// outcome 明确区分平台下架结果与本地会话写回结果，避免将写回故障伪装成完全成功。
	outcome := itemapp.DownShelfOutcome{ItemID: itemID, Status: "off_sale", Message: result.Message, PlatformSuccess: true, CookiePersisted: persistErr == nil}
	if persistErr != nil {
		return outcome, errors.Join(itemapp.ErrDownShelfSessionPersistence, persistErr)
	}
	return outcome, nil
}

// persistDownShelfSession 在远端调用后复核账号归属和凭证版本，再保存 Cookie Jar 或平面 Cookie。
func (p *ItemPublishPort) persistDownShelfSession(ctx context.Context, userID int64, cookieID, initialValue, initialMetadata string, session *mtop.CookieSession, result *mtop.AccountTaskResult, callErr error) (string, error) {
	// updatedCookies 只在调用成功时采用平台响应中的平面 Cookie。
	updatedCookies := ""
	if callErr == nil && result != nil {
		updatedCookies = result.UpdatedCookies
	}
	return p.persistPlatformSession(ctx, userID, cookieID, initialValue, initialMetadata, session, updatedCookies, itemapp.ErrDownShelfCredentialChanged)
}

// Publish 执行单商品平台发布及响应 Cookie 持久化，不向应用层泄露 MTOP 类型。
func (p *ItemPublishPort) Publish(ctx context.Context, input itemapp.PublishInput) (itemapp.PublishOutcome, error) {
	return p.publish(ctx, input, true)
}

// publishTimeout 返回单商品发布的总时限；图片逐张串行上传且受账号节流约束，固定时限会让多图商品必然失败。
func publishTimeout(imageCount int) time.Duration {
	return 2*time.Minute + time.Duration(imageCount)*20*time.Second
}

// publishSubmitReserve 是提交最终发布请求前必须剩余的时间。
const publishSubmitReserve = 30 * time.Second

// ensurePublishBudget 在图片上传完成后、最终发布请求发出前检查剩余时间。上传重试可能耗尽总时限，
// 此时提交会在平台处理途中被取消，商品可能已上架而界面显示失败；提前停止可保证尚未提交，用户能放心重试。
func ensurePublishBudget(ctx context.Context) error {
	if err := ctx.Err(); err != nil { // err 是任务取消或到期原因。
		return err
	}
	// deadline、limited 是任务截止时间及是否设置。
	if deadline, limited := ctx.Deadline(); limited && time.Until(deadline) < publishSubmitReserve {
		return &mtop.PublishImageUploadError{Err: errors.New("图片上传耗时过长，商品尚未提交发布，请稍后重试")}
	}
	return nil
}

// publish 执行一次商品发布；会话恢复成功时最多用新凭证重试一次。
func (p *ItemPublishPort) publish(ctx context.Context, input itemapp.PublishInput, allowRetry bool) (itemapp.PublishOutcome, error) {
	if p == nil || p.store == nil || p.store.Cookies == nil {
		return itemapp.PublishOutcome{}, errors.New("商品发布存储未初始化")
	}
	// unlock 保护账号凭证快照读取与远端调用后的提交复核。
	unlock := p.store.LockAccountCredentials(input.CookieID)
	// latest、loadErr 保存加锁后读取的平台凭证视图。
	latest, loadErr := p.store.Cookies.GetCookiePlatformRuntimeData(ctx, input.CookieID)
	if loadErr != nil || latest.UserID != input.UserID || !hasStoredCredential(latest) {
		unlock()
		return itemapp.PublishOutcome{}, errors.New("账号凭证已变化，请重试")
	}
	// requestCtx、cancel 控制单商品平台发布的最长执行时间。
	requestCtx, cancel := context.WithTimeout(ctx, publishTimeout(len(input.Images)+len(input.SpecImages)))
	defer cancel()
	// images 保存应用图片转换后的平台图片请求。
	images := make([]mtop.PublishImage, 0, len(input.Images))
	// image 表示当前待转换的应用图片。
	for _, image := range input.Images {
		images = append(images, mtop.PublishImage{Filename: image.Filename, ContentType: image.ContentType, Data: image.Data})
	}
	// location 保存应用发货地转换后的平台位置请求。
	var location *mtop.PublishLocation
	if input.Location != nil {
		location = &mtop.PublishLocation{
			Area: input.Location.Area, City: input.Location.City, DivisionID: input.Location.DivisionID,
			Longitude: input.Location.Longitude, Latitude: input.Location.Latitude, POIID: input.Location.POIID,
			POIName: input.Location.POIName, Province: input.Location.Province,
		}
	}
	// preferredCategory 保存应用层人工类目转换后的 MTOP 请求类目；为空时由 MTOP 自动推荐并兜底。
	var preferredCategory *mtop.PublishCategory
	if input.Category != nil {
		preferredCategory = &mtop.PublishCategory{
			CatID: input.Category.CatID, CatName: input.Category.CatName,
			ChannelCatID: input.Category.ChannelCatID, TBCatID: input.Category.TBCatID,
		}
	}
	// specs、skuRows 保存应用层规格转换后的平台规格维度与规格组合的价格库存。
	specs, skuRows := mtopSpecsFromApplication(input.Specs, input.SKUs)
	// specImages 保存规格值图片转换后的平台图片请求。
	specImages := make([]mtop.PublishImage, 0, len(input.SpecImages))
	// image 表示当前待转换的规格值图片。
	for _, image := range input.SpecImages {
		specImages = append(specImages, mtop.PublishImage{Filename: image.Filename, ContentType: image.ContentType, Data: image.Data})
	}
	// mtopCtx、cookieSession 保存带 Cookie 快照的平台调用上下文。
	mtopCtx, cookieSession := withCookieSnapshot(requestCtx, latest)
	// initialValue、initialMetadata 保存远端调用前的凭证快照，用于提交阶段复核。
	initialValue, initialMetadata := latest.Value, latest.MetadataJSON
	// unlock 在远端调用前释放，避免慢速平台 I/O 占用账号凭证锁。
	unlock()
	// result、callErr 保存平台发布结果及调用错误。
	result, callErr := p.mtopClient().PublishItem(mtopCtx, latest.Value, mtop.PublishItemRequest{
		Title: input.Title, Description: input.Description, PriceCents: input.PriceCents,
		OriginalPriceCents: input.OriginalPriceCents, Quantity: input.Quantity,
		PostageMode: input.PostageMode, PostageCents: input.PostageCents, Virtual: true,
		Location: location, PreferredCategory: preferredCategory, Images: images, Specs: specs, SKUs: skuRows, SpecImages: specImages,
		BeforePublish: ensurePublishBudget,
	})
	// callErr 由适配器转换为应用层错误，保留原始错误链供基础设施恢复逻辑使用。
	callErr = publishErrorToApplication(callErr)
	// runtimeCookie、persistErr 保存响应 Cookie 提交后的运行时同步值和错误。
	runtimeCookie, persistErr := p.persistPublishSession(ctx, input, initialValue, initialMetadata, cookieSession, result, callErr)
	if runtimeCookie != "" && p.updateRunningCookie != nil {
		p.updateRunningCookie(ctx, input.CookieID, runtimeCookie)
	}
	if callErr != nil {
		if persistErr != nil {
			callErr = errors.Join(callErr, fmt.Errorf("保存发布响应 Cookie: %w", persistErr))
		}
		if allowRetry && mtop.IsSessionExpiredErr(callErr) && p.recoverExpired(ctx, input.CookieID, callErr) {
			return p.publish(ctx, input, false)
		}
		p.recoverExpired(ctx, input.CookieID, callErr)
		return itemapp.PublishOutcome{ResponseCookieErr: persistErr}, callErr
	}
	if result == nil {
		return itemapp.PublishOutcome{ResponseCookieErr: persistErr}, nil
	}
	return itemapp.PublishOutcome{Result: &itemapp.PublishResult{
		ItemID: result.ItemID, ItemURL: result.ItemURL, Title: result.Title, PriceText: result.PriceText,
		CategoryID: result.CategoryID, CategoryName: result.CategoryName, ImageURL: result.ImageURL,
		Quantity: result.Quantity, RawData: result.RawData,
	}, ResponseCookieErr: persistErr}, nil
}

// publishErrorToApplication 将平台发布错误转换为不依赖平台包的应用错误。
func publishErrorToApplication(err error) error {
	if err == nil {
		return nil
	}
	// platformErr 保存平台客户端返回的发布错误；其文本已由平台客户端截断或脱敏。
	var platformErr *mtop.PublishError
	if !errors.As(err, &platformErr) {
		return err
	}
	return &itemapp.PublishError{
		Code: itemapp.PublishErrorCode(platformErr.Code), Ret: append([]string(nil), platformErr.Ret...),
		Body: platformErr.Body, Err: err,
	}
}

// persistPublishSession 在远端调用结束后复核凭证并保存 Cookie 会话变化。
func (p *ItemPublishPort) persistPublishSession(ctx context.Context, input itemapp.PublishInput, initialValue, initialMetadata string, session *mtop.CookieSession, result *mtop.PublishItemResult, callErr error) (string, error) {
	// unlock 保护远端调用完成后的凭证复核和写回。
	unlock := p.store.LockAccountCredentials(input.CookieID)
	defer unlock()
	// latest、loadErr 保存远端调用完成后重新读取的平台凭证视图。
	latest, loadErr := p.store.Cookies.GetCookiePlatformRuntimeData(ctx, input.CookieID)
	if loadErr != nil || latest.UserID != input.UserID || latest.Value != initialValue || latest.MetadataJSON != initialMetadata {
		return "", errors.New("账号凭证已变化，请重试")
	}
	// value、valueChanged、handled、persistErr 保存 Cookie 会话提交结果。
	value, valueChanged, handled, persistErr := p.persistSession(ctx, latest, session)
	if persistErr != nil {
		if p.logger != nil {
			p.logger.Error("保存发布响应 Cookie Jar 失败", "cookie_id", input.CookieID, "err", persistErr)
		}
		return "", persistErr
	}
	if handled && valueChanged {
		return value, nil
	}
	if !handled && callErr == nil && result != nil && result.UpdatedCookies != "" && result.UpdatedCookies != latest.Value {
		// saveErr 保存平台返回新 Cookie 的错误。
		if saveErr := p.store.Cookies.UpdateValueOwned(ctx, input.CookieID, result.UpdatedCookies, input.UserID); saveErr != nil {
			return "", saveErr
		}
		return result.UpdatedCookies, nil
	}
	return "", nil
}

// persistSession 保存完整 Cookie Jar 或平面 Cookie 的会话变化。
func (p *ItemPublishPort) persistSession(ctx context.Context, detail db.CookiePlatformRuntimeData, session *mtop.CookieSession) (string, bool, bool, error) {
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
	err := p.store.Cookies.UpdateRenewalCookie(ctx, detail.ID, value, metadata, time.Now().Unix())
	return value, value != detail.Value, true, err
}

// ItemPublishRepository 将本地商品写入适配为应用层商品仓储端口。
type ItemPublishRepository struct {
	// store 提供商品基础信息持久化能力。
	store *db.Store
}

// NewItemPublishRepository 构造本地商品发布仓储适配器。
func NewItemPublishRepository(store *db.Store) *ItemPublishRepository {
	return &ItemPublishRepository{store: store}
}

// Upsert 保存应用层商品记录，并转换为数据库行模型。
func (r *ItemPublishRepository) Upsert(ctx context.Context, record itemapp.ItemRecord) error {
	if r == nil || r.store == nil || r.store.Items == nil {
		return errors.New("商品发布存储未初始化")
	}
	return r.store.Items.Upsert(ctx, &db.ItemInfoRow{
		CookieID: record.CookieID, ItemID: record.ItemID, ItemTitle: record.ItemTitle,
		ItemDescription: record.ItemDescription, ItemCategory: record.ItemCategory,
		ItemPrice: record.ItemPrice, ItemDetail: record.ItemDetail,
		IsMultiSpec: record.IsMultiSpec, MultiQuantityDelivery: record.MultiQuantityDelivery,
	})
}

// mtopClient 返回当前商品发布使用的平台客户端，并在测试构造缺失时提供默认实现。
func (p *ItemPublishPort) mtopClient() mtop.Client {
	if p != nil && p.client != nil {
		// client 保存当前回调返回的平台客户端。
		if client := p.client(); client != nil {
			return client
		}
	}
	return mtop.NewClient()
}

// recoverExpired 在平台会话过期时通知账号恢复协调器。
func (p *ItemPublishPort) recoverExpired(ctx context.Context, cookieID string, err error) bool {
	if p != nil && p.recoverExpiredSession != nil && err != nil {
		return p.recoverExpiredSession(ctx, cookieID, err)
	}
	return false
}

// 确保发布端口和仓储实现覆盖应用层定义的最小接口。
var _ itemapp.PublishPort = (*ItemPublishPort)(nil)
var _ itemapp.PlatformLifecyclePort = (*ItemPublishPort)(nil)
var _ itemapp.ItemRepository = (*ItemPublishRepository)(nil)
