package automation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/logging"
	"xianyu-go/internal/xianyu/mtop"
)

// polishRetryDelay 是擦亮失败后允许定时扫描重新领取的最短间隔。
const polishRetryDelay = 10 * time.Minute

// polishMaxCandidates 是本地商品擦亮失败后，最多从平台列表尝试的商品数；平台按账号生效，仅在前一个商品失败时才尝试下一个。
const polishMaxCandidates = 3

// polishDoneMessage 是擦亮成功后展示给用户的说明。
const polishDoneMessage = "已擦亮账号全部商品"

// polishInterruptedMessage 是擦亮被服务停止中断时写入运行记录的说明。
const polishInterruptedMessage = "服务停止，擦亮已中断；重启后自动重试"

// errAccountTaskInterrupted 表示账号任务因执行上下文取消而中断，可以重新领取。
var errAccountTaskInterrupted = errors.New("账号任务已中断，等待继续执行")

// recoverOrphanedPolish 在服务启动时恢复上次异常退出遗留的执行中擦亮，使其可以续跑且不再显示为执行中。
// 只恢复擦亮：平台对重复擦亮按“今天已经擦亮”处理；评价与求花仍由各自的超时规则处理。
func (c *accountTaskCoordinator) recoverOrphanedPolish(ctx context.Context) {
	if c.repository == nil {
		return
	}
	// count、err 是恢复条数及数据库错误。
	count, err := c.repository.RecoverOrphanedRuns(ctx, TaskAutoPolish, polishInterruptedMessage, c.createdAt.Unix())
	if err != nil {
		c.logger.Warn("恢复异常中断的擦亮任务失败", "err", err)
	} else if count > 0 {
		c.logger.Info("已恢复异常中断的擦亮任务，等待继续执行", "count", count)
	}
}

// resumeInterruptedPolish 继续当天未完成的手动擦亮（服务停止、异常退出或失败后到达重试时间）；定时擦亮由 scanAccountTasks 重新领取。
// 每个账号当天只有一条运行记录，单轮请求量与首次执行相同，并受每日执行次数上限约束；
// 账号暂停、正在执行其他任务、Session 失效或风控阻断期间不请求平台。
func (c *accountTaskCoordinator) resumeInterruptedPolish(ctx context.Context) {
	if c.repository == nil || c.client() == nil || ctx.Err() != nil {
		return
	}
	// now 固定本轮续跑的业务日期，避免处理前面账号期间跨过零点后为后续账号新建次日任务。
	now := beijingNow()
	// accounts、err 是等待续跑的账号及查询错误。
	accounts, err := c.repository.ResumableRunAccounts(ctx, TaskAutoPolish, now.Format("2006-01-02"), now.Unix())
	if err != nil {
		c.logger.Warn("查询待续跑的擦亮任务失败", "err", err)
		return
	}
	// accountID 是当前等待续跑的账号。
	for _, accountID := range accounts {
		if ctx.Err() != nil || beijingNow().Format("2006-01-02") != now.Format("2006-01-02") {
			return
		}
		c.resumePolish(ctx, accountID, now)
	}
}

// resumePolish 在满足执行条件时继续 accountID 于 now 所在业务日期的擦亮；条件不满足时保留续跑登记，留待后续扫描。
func (c *accountTaskCoordinator) resumePolish(ctx context.Context, accountID string, now time.Time) {
	// release、acquired 是账号执行权的释放函数及是否占用成功。
	release, acquired := c.slots.tryAcquire(accountID)
	if !acquired {
		return
	}
	defer release()
	// allowed、allowedErr 是账号启用状态及读取错误。
	if allowed, allowedErr := c.accountAutomationAllowed(ctx, accountID); allowedErr != nil || !allowed {
		return
	}
	// blocked、blockedErr 是风控阻断状态及读取错误，无法确认时保持阻断。
	if blocked, blockedErr := c.accountTaskRiskBlocked(ctx, accountID); blockedErr != nil || blocked {
		return
	}
	// blocked、blockedErr 是 Session 失效阻断状态及读取错误。
	if blocked, blockedErr := c.accountTaskSessionBlocked(ctx, accountID); blockedErr != nil || blocked {
		return
	}
	// summary、err 是续跑结果；续跑标记保持到成功为止。
	summary, err := c.runConfiguredAccountTask(ctx, db.AccountTaskSettings{CookieID: accountID}, TaskAutoPolish, now)
	switch {
	case errors.Is(err, errAccountTaskInterrupted):
		c.logger.Info("续跑擦亮因服务停止中断，重启后自动继续", "account", accountID)
	case err != nil:
		c.logger.Warn("续跑擦亮任务失败", "account", accountID, "err", err)
	default:
		c.logger.Info("已完成续跑的擦亮任务", "account", accountID, "found", summary.Found, "success", summary.Success)
	}
}

// polishRun 是一次已领取的擦亮运行，只由执行该运行的单个协程访问。
type polishRun struct {
	// accountID 是运行所属账号。
	accountID string
	// key 是当日运行的幂等键。
	key string
	// date 是北京时间业务日期。
	date string
	// summary 是本次执行统计；整个账号计为一项，不按商品数统计。
	summary AccountTaskSummary
}

// runAutoPolish 领取并执行账号当日的擦亮任务；now 决定业务日期，manual 表示用户手动触发并跳过重试冷却。
// ctx 取消时把运行记为可立即重领并返回 errAccountTaskInterrupted。
func (c *accountTaskCoordinator) runAutoPolish(ctx context.Context, settings db.AccountTaskSettings, now time.Time, manual bool) (AccountTaskSummary, error) {
	// date 是北京时间业务日期。
	date := now.Format("2006-01-02")
	// run 是本次擦亮的执行状态。
	run := &polishRun{accountID: settings.CookieID, key: "polish:" + settings.CookieID + ":" + date, date: date, summary: AccountTaskSummary{TaskType: TaskAutoPolish}}
	if c.client() == nil {
		return run.summary, fmt.Errorf("擦亮客户端未初始化")
	}
	// claim 是待领取的运行记录；手动运行没有定时扫描兜底，需要登记自动续跑。
	claim := db.AccountTaskRun{RunKey: run.key, CookieID: run.accountID, TaskType: TaskAutoPolish, RunDate: date, AutoResume: manual}
	// claimRun 是按触发方式选择的领取方法。
	claimRun := c.repository.ClaimRun
	if manual {
		claimRun = c.repository.ClaimRunImmediately
	}
	// claimed、err 是领取结果及数据库错误。
	claimed, err := claimRun(ctx, claim, time.Now().UTC().Unix())
	if err != nil {
		return run.summary, err
	}
	if !claimed {
		run.summary.Skipped = 1
		// status、statusErr 是当日运行的状态及读取错误；状态只用于说明跳过原因，读取失败按已执行说明。
		status, statusErr := c.repository.RunStatus(ctx, run.key)
		if statusErr != nil {
			c.logger.Warn("读取擦亮运行状态失败", "account", run.accountID, "err", statusErr)
		}
		switch status {
		case "running":
			run.summary.InProgress = true
			run.summary.Message = "擦亮正在后台执行"
		case "needs_review":
			run.summary.Message = "今天的擦亮结果需要人工核对，今日不再执行"
		default:
			run.summary.Message = "今天已经执行过擦亮"
		}
		return run.summary, nil
	}
	err = c.executePolish(ctx, run)
	return run.summary, err
}

// executePolish 先擦亮一个本地已同步的商品，失败时再读取商品列表第 1 页换其他商品，结束时写入运行终态。
// 平台按账号生效：任一在售商品擦亮成功即擦亮账号全部商品，因此首个成功后立即收口。本地没有商品时直接读取列表。
// 单次请求量固定：1 个本地商品、1 页列表和最多 polishMaxCandidates 个列表商品（每个商品失败时另有一次备用接口请求），
// 全部标记后台节流；遇风控、会话失效或 Token 耗尽立即终止，不再读取列表。
// 平台已经返回的结果使用补偿上下文落库，不受 ctx 取消影响。
func (c *accountTaskCoordinator) executePolish(ctx context.Context, run *polishRun) error {
	// ctx 附带账号标识并要求记录平台响应内容，便于区分接口问题与账号问题（如账号类型不支持擦亮）。
	ctx = mtop.WithResponseLogging(logging.With(ctx, slog.String("account", run.accountID)))
	// credential、err 保存本轮擦亮使用的 Cookie 会话及其读取错误。
	credential, err := c.openAccountTaskCredentialSession(ctx, run.accountID)
	if err != nil {
		return c.failPolish(ctx, run, err)
	}
	// localID、localErr 是本地最近同步的在售商品及读取错误；读取失败不影响改用平台列表。
	localID, localErr := c.repository.LatestActiveItemID(ctx, run.accountID)
	if localErr != nil {
		c.logger.Warn("读取本地商品失败，改用平台商品列表擦亮", "account", run.accountID, "err", localErr)
		localID = ""
	}
	// localFailure 是本地商品的失败原因，未尝试时为空。
	var localFailure string
	if localID != "" {
		// finished 表示运行已经收口，err 是收口结果。
		finished, failure, err := c.tryPolishItem(ctx, run, &credential, credential.cookieValue, localID)
		if finished {
			return err
		}
		localFailure = failure
		c.logger.Info("本地商品擦亮失败，改用平台商品列表", "account", run.accountID, "item_id", localID, "reason", failure)
	}
	return c.polishFromList(ctx, run, &credential, localID, localFailure)
}

// polishFromList 读取商品列表第 1 页并依次尝试擦亮，直到成功或用完候选；triedID、triedFailure 是已失败的本地商品及原因，未尝试时为空。
func (c *accountTaskCoordinator) polishFromList(ctx context.Context, run *polishRun, credential *accountTaskCredentialSession, triedID, triedFailure string) error {
	// page、err 保存第 1 页在售商品和平台查询错误；成功但无 cardList 的响应已统一识别为空列表。
	page, err := c.client().FetchItemsPage(credential.requestContext, credential.cookieValue, 1, polishItemPageSize)
	if err != nil {
		if triedFailure != "" {
			err = fmt.Errorf("本地商品擦亮失败（%s），获取商品列表也失败: %w", triedFailure, err)
		}
		// persistErr 保存商品列表请求失败前已吸收的响应 Cookie 写回错误。
		_, persistErr := c.persistResponseCookie(ctx, run.accountID, credential.cookieValue, "", credential)
		return errors.Join(c.failPolish(ctx, run, err), persistErr)
	}
	// current、err 保存后续请求使用的最新 Cookie 及其落库错误。
	current, err := c.persistResponseCookie(ctx, run.accountID, credential.cookieValue, page.UpdatedCookies, credential)
	if err != nil {
		return c.failPolishCredential(ctx, run, err)
	}
	if len(page.Items) == 0 {
		if page.TotalPages > 1 || page.ReportedTotalCount > page.CurrentCount {
			// 平台明确还有商品但第 1 页没有返回，不能当作空账号记为当日完成。
			return c.failPolish(ctx, run, errors.New("商品列表第 1 页没有返回可擦亮的商品，请稍后重试"))
		}
		// 商品列表查询成功但没有在售商品（本地记录已过时），属于当日任务成功，不应重复请求平台。
		run.summary.Found = 0
		run.summary.Message = "商品列表查询成功，未发现在售商品，今日擦亮任务已完成"
		c.logger.Info("每日擦亮完成，未发现在售商品", "account", run.accountID)
		return c.completePolish(ctx, run)
	}
	c.logger.Info("擦亮读取商品列表完成", "account", run.accountID, "page_items", len(page.Items))
	// tried、lastFailure 是列表中已尝试的商品数和最近一次失败原因。
	tried, lastFailure := 0, triedFailure
	// item 是当前在售商品，保持平台返回顺序。
	for _, item := range page.Items {
		if item.ID == triedID {
			continue
		}
		if tried == polishMaxCandidates {
			break
		}
		tried++
		// finished 表示运行已经收口，err 是收口结果。
		finished, failure, err := c.tryPolishItem(ctx, run, credential, current, item.ID)
		if finished {
			return err
		}
		lastFailure = failure
	}
	if triedID != "" {
		tried++
	}
	return c.failPolish(ctx, run, fmt.Errorf("已尝试 %d 个商品，均擦亮失败: %s", tried, lastFailure))
}

// tryPolishItem 使用 cookies 擦亮商品 itemID。finished 为 true 表示运行已写入终态（成功、中断或必须停止），err 是最终结果；
// finished 为 false 表示仅该商品失败，failure 是原因，可以换下一个商品。
func (c *accountTaskCoordinator) tryPolishItem(ctx context.Context, run *polishRun, credential *accountTaskCredentialSession, cookies, itemID string) (finished bool, failure string, err error) {
	run.summary.Found = 1
	// allowed、allowedErr 是账号是否仍可执行自动化及读取错误；请求之间有节流等待，停用或暂停必须立即生效。
	allowed, allowedErr := c.accountAutomationAllowed(ctx, run.accountID)
	if allowedErr == nil && !allowed {
		allowedErr = errors.New("账号已暂停或停用，擦亮已停止")
	}
	if allowedErr != nil {
		return true, "", c.failPolish(ctx, run, allowedErr)
	}
	// result、polishErr 是平台擦亮结果及错误。
	result, polishErr := c.client().PolishItem(credential.requestContext, cookies, itemID)
	c.logPolishResult(run, itemID, result, polishErr)
	if polishErr == nil && result != nil && result.Success {
		run.summary.Success = 1
		run.summary.Message = polishDoneMessage
		// cookieErr 表示外部动作成功后同步 Cookie 的落库错误。
		if _, cookieErr := c.persistResponseCookie(ctx, run.accountID, cookies, result.UpdatedCookies, credential); cookieErr != nil {
			if !errors.Is(cookieErr, errAccountTaskCredentialChanged) {
				return true, "", c.failPolishCredential(ctx, run, cookieErr)
			}
			// 登录或续期已写入更新的凭证，本次响应 Cookie 作废即可；账号已经擦亮，不需要重试。
			c.logger.Info("擦亮期间凭证已更新，忽略本次响应 Cookie", "account", run.accountID)
		}
		return true, "", c.completePolish(ctx, run)
	}
	// persistErr 保存擦亮失败前已收到的响应 Cookie，避免错误路径丢弃平台轮换的凭证。
	_, persistErr := c.persistResponseCookie(ctx, run.accountID, cookies, "", credential)
	if stopsTaskBatch(polishErr) || ctx.Err() != nil {
		return true, "", errors.Join(c.failPolish(ctx, run, polishErr), persistErr)
	}
	if persistErr != nil {
		return true, "", errors.Join(polishErr, c.failPolishCredential(ctx, run, persistErr))
	}
	if result != nil && result.Message != "" {
		return false, result.Message, nil
	}
	return false, errorString(polishErr), nil
}

// logPolishResult 记录单个商品 itemID 的擦亮判定：本次擦亮、今天已擦亮或失败。
func (c *accountTaskCoordinator) logPolishResult(run *polishRun, itemID string, result *mtop.AccountTaskResult, err error) {
	// outcome、message 是判定结果及平台返回的说明。
	outcome, message := "失败", ""
	if result != nil {
		message = result.Message
		if err == nil && result.Success {
			outcome = "本次擦亮"
			if result.AlreadyDone {
				outcome = "今天已擦亮"
			}
		}
	}
	c.logger.Info("商品擦亮结果", "account", run.accountID, "item_id", itemID, "outcome", outcome, "message", message, "err", errorString(err))
}

// stopsTaskBatch 判断 err 是否要求立即终止整批任务：Session 失效、Token 耗尽或平台风控验证。
func stopsTaskBatch(err error) bool {
	return mtop.IsSessionExpiredErr(err) || mtop.IsMTopTokenExpiredErr(err) || mtop.IsRiskVerificationErr(err)
}

// failPolish 以 cause 结束运行并返回最终错误，账号计为一项失败。
// ctx 已取消且 cause 不是平台阻断时按中断处理：不计失败、不消耗重试次数，可立即续跑。
// 其余失败延后 polishRetryDelay 才能被定时扫描重领，风控另由账号级阻断拦截。
func (c *accountTaskCoordinator) failPolish(ctx context.Context, run *polishRun, cause error) error {
	// saveCtx、cancel 保证终态写入不受已取消的执行上下文影响。
	saveCtx, cancel := newAccountTaskCompensationContext(ctx)
	defer cancel()
	if ctx.Err() != nil && !stopsTaskBatch(cause) {
		// interruptErr 是保存中断状态的数据库错误；失败时隔离，避免运行停留在 running。
		if interruptErr := c.repository.InterruptRun(saveCtx, run.key, run.summary.Success, run.summary.Failed, polishInterruptedMessage); interruptErr != nil {
			return errors.Join(errAccountTaskInterrupted, c.quarantineAccountTaskRun(ctx, run.key, run.summary.Success, run.summary.Failed, interruptErr))
		}
		return fmt.Errorf("%w: %w", errAccountTaskInterrupted, ctx.Err())
	}
	run.summary.Failed = 1
	return errors.Join(cause, c.finishAccountTaskRun(saveCtx, run.key, "failed", run.summary.Success, run.summary.Failed, errorString(cause), time.Now().UTC().Add(polishRetryDelay).Unix()))
}

// failPolishCredential 处理响应 Cookie 无法写回的错误 cause。凭证被登录或续期更新时
// 按普通失败延后重试并在下次使用最新凭证；其他落库故障无法确认本地状态，隔离为人工核对。
func (c *accountTaskCoordinator) failPolishCredential(ctx context.Context, run *polishRun, cause error) error {
	if errors.Is(cause, errAccountTaskCredentialChanged) {
		return c.failPolish(ctx, run, cause)
	}
	return errors.Join(cause, c.quarantineAccountTaskRun(ctx, run.key, run.summary.Success, run.summary.Failed, cause))
}

// completePolish 记录当日擦亮日期并把运行收口为成功；任一步落库失败都返回错误并隔离运行记录。
func (c *accountTaskCoordinator) completePolish(ctx context.Context, run *polishRun) error {
	// saveCtx、cancel 保证平台动作全部完成后的落库不受 ctx 取消影响。
	saveCtx, cancel := newAccountTaskCompensationContext(ctx)
	defer cancel()
	// markErr 是写入当日完成标记的数据库错误。
	if markErr := c.repository.MarkPolished(saveCtx, run.accountID, run.date, time.Now().UTC().Unix()); markErr != nil {
		// persistenceErr 为日期写入失败补充业务上下文，便于人工核对。
		persistenceErr := fmt.Errorf("保存商品擦亮日期: %w", markErr)
		return errors.Join(persistenceErr, c.quarantineAccountTaskRun(ctx, run.key, run.summary.Success, run.summary.Failed, persistenceErr))
	}
	return c.finishAccountTaskRun(saveCtx, run.key, "success", run.summary.Success, run.summary.Failed, run.summary.Message, 0)
}

// persistResponseCookie 在补偿上下文中保存平台已返回的 Cookie，避免服务停止时丢失已轮换的凭证；参数与返回值同 persistTaskCookieSession。
func (c *accountTaskCoordinator) persistResponseCookie(ctx context.Context, accountID, oldValue, newValue string, credential *accountTaskCredentialSession) (string, error) {
	// saveCtx、cancel 保证平台轮换的凭证在 ctx 取消后仍能落库。
	saveCtx, cancel := newAccountTaskCompensationContext(ctx)
	defer cancel()
	return c.persistTaskCookieSession(saveCtx, accountID, oldValue, newValue, credential)
}

// interruptOrderTask 把服务停止时未完成的单个订单任务 runKey 记为可立即重领且不消耗重试次数，并返回中断错误。
// 只能用于确定未执行或重复执行无副作用的动作。
func (c *accountTaskCoordinator) interruptOrderTask(ctx context.Context, runKey string) error {
	// saveCtx、cancel 保证中断状态写入不受已取消的执行上下文影响。
	saveCtx, cancel := newAccountTaskCompensationContext(ctx)
	defer cancel()
	// interruptErr 是保存中断状态的数据库错误；失败时隔离，避免运行停留在 running。
	if interruptErr := c.repository.InterruptRun(saveCtx, runKey, 0, 0, "服务停止，任务已中断；重启后可继续执行"); interruptErr != nil {
		return errors.Join(errAccountTaskInterrupted, c.quarantineAccountTaskRun(ctx, runKey, 0, 0, interruptErr))
	}
	return fmt.Errorf("%w: %w", errAccountTaskInterrupted, ctx.Err())
}
