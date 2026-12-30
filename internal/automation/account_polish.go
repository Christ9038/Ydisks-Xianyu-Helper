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

// polishDoneMessage 是擦亮成功后展示给用户的说明。
const polishDoneMessage = "已擦亮，平台状态已确认"

// polishAlreadyMessage 是平台显示当天已经擦亮、本次无需处理时的说明。
const polishAlreadyMessage = "平台显示今天已经擦亮"

// polishNoItemsMessage 是账号没有在售商品时的说明。
const polishNoItemsMessage = "账号没有在售商品，无需擦亮"

// polishItemPageSize 是确认账号是否有在售商品时读取的条数。
const polishItemPageSize = 20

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
	// accountType 是本次读到的账号类型，读取状态前为零。
	accountType int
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

// executePolish 执行账号级擦亮：读取账号类型和当日状态，未擦亮时发送一次擦亮请求，再读状态核实，结束时写入运行终态。
// 平台对参数不符的请求同样返回成功，因此只有状态变为已擦亮才算成功。
// 单次请求量固定：状态读取两次（鱼小铺每次可能多一个接口）和一次擦亮，状态未变化时再读一页商品列表。定时与续跑按后台节流，用户点击的立即擦亮按交互节流；
// 任一请求失败即结束本次运行，不换接口重试。平台已经返回的结果使用补偿上下文落库，不受 ctx 取消影响。
func (c *accountTaskCoordinator) executePolish(ctx context.Context, run *polishRun) error {
	// ctx 附带账号标识并要求记录平台响应内容，便于区分接口问题与账号问题。
	ctx = mtop.WithResponseLogging(logging.With(ctx, slog.String("account", run.accountID)))
	// credential、err 保存本轮擦亮使用的 Cookie 会话及其读取错误。
	credential, err := c.openAccountTaskCredentialSession(ctx, run.accountID)
	if err != nil {
		return c.failPolish(ctx, run, err)
	}
	run.summary.Found = 1
	// before、err 是擦亮前的账号状态及查询错误。
	before, err := c.client().FetchPolishState(credential.requestContext, credential.cookieValue)
	if err != nil {
		// 识别不出账号类型时仍按普通失败限次重试：无法确认是账号固有属性还是平台暂时未返回。
		return c.failPolishRequest(ctx, run, &credential, credential.cookieValue, err)
	}
	run.accountType = before.AccountType
	// current、err 保存后续请求使用的最新 Cookie 及其落库错误。
	current, err := c.persistResponseCookie(ctx, run.accountID, credential.cookieValue, before.UpdatedCookies, &credential)
	if err != nil {
		return c.failPolishCredential(ctx, run, err)
	}
	if before.Polished {
		return c.succeedPolish(ctx, run, polishAlreadyMessage)
	}
	// allowedErr 表示账号在节流等待期间已暂停、停用或状态不可读。
	if allowedErr := c.polishStillAllowed(ctx, run.accountID); allowedErr != nil {
		return c.failPolish(ctx, run, allowedErr)
	}
	// result、err 是擦亮请求的受理结果及错误。
	result, err := c.client().PolishAccount(credential.requestContext, current, before.AccountType == mtop.PolishAccountNormal)
	if err != nil {
		return c.failPolishRequest(ctx, run, &credential, current, err)
	}
	// current、cookieErr 保存擦亮响应轮换后的 Cookie；凭证已被登录或续期更新时仍继续核实状态。
	current, cookieErr := c.keepPolishCookie(ctx, run.accountID, current, result.UpdatedCookies, &credential)
	if cookieErr != nil {
		return c.failPolishCredential(ctx, run, cookieErr)
	}
	// allowedErr 表示擦亮发出后账号已暂停；本次不再请求，重试时会先读状态。
	if allowedErr := c.polishStillAllowed(ctx, run.accountID); allowedErr != nil {
		return c.failPolish(ctx, run, allowedErr)
	}
	// after、err 是擦亮后的账号状态及查询错误；读取失败时重试会先读状态，不会重复擦亮已生效的账号。
	after, err := c.client().FetchPolishState(credential.requestContext, current)
	if err != nil {
		return c.failPolishRequest(ctx, run, &credential, current, fmt.Errorf("擦亮请求已发送，但核实结果失败: %w", err))
	}
	// current、cookieErr 保存核实响应轮换后的 Cookie 及落库错误。
	current, cookieErr = c.keepPolishCookie(ctx, run.accountID, current, after.UpdatedCookies, &credential)
	if cookieErr != nil {
		return c.failPolishCredential(ctx, run, cookieErr)
	}
	if !after.Polished {
		return c.finishUnchangedPolish(ctx, run, &credential, current)
	}
	if result.AlreadyDone {
		return c.succeedPolish(ctx, run, polishAlreadyMessage)
	}
	return c.succeedPolish(ctx, run, polishDoneMessage)
}

// finishUnchangedPolish 处理擦亮后状态未变化的情况：读取一次在售商品第 1 页，
// 账号确实没有在售商品时记为当日完成，避免空账号每天反复重试；否则记为失败。
func (c *accountTaskCoordinator) finishUnchangedPolish(ctx context.Context, run *polishRun, credential *accountTaskCredentialSession, current string) error {
	// allowedErr 表示核实后账号已暂停，不再读取商品列表。
	if allowedErr := c.polishStillAllowed(ctx, run.accountID); allowedErr != nil {
		return c.failPolish(ctx, run, allowedErr)
	}
	// page、err 是在售商品第 1 页和查询错误；成功但无 cardList 的响应已识别为空列表。
	page, err := c.client().FetchItemsPage(credential.requestContext, current, 1, polishItemPageSize)
	if err != nil {
		return c.failPolishRequest(ctx, run, credential, current, fmt.Errorf("擦亮后状态未变化，读取商品列表失败: %w", err))
	}
	// cookieErr 是商品列表响应 Cookie 的落库错误。
	if _, cookieErr := c.keepPolishCookie(ctx, run.accountID, current, page.UpdatedCookies, credential); cookieErr != nil {
		return c.failPolishCredential(ctx, run, cookieErr)
	}
	if len(page.Items) > 0 || page.TotalPages > 1 || page.ReportedTotalCount > page.CurrentCount {
		return c.failPolish(ctx, run, errors.New("平台接受了擦亮请求，但状态仍显示未擦亮，请在手机上确认"))
	}
	run.summary.Found = 0
	run.summary.Message = polishNoItemsMessage
	c.logPolishResult(run, polishNoItemsMessage)
	return c.completePolish(ctx, run)
}

// polishStillAllowed 在发出下一个平台请求前确认账号仍可执行自动化；请求之间有节流等待，停用或暂停必须立即生效。
func (c *accountTaskCoordinator) polishStillAllowed(ctx context.Context, accountID string) error {
	// allowed、err 是账号是否可执行自动化及读取错误。
	allowed, err := c.accountAutomationAllowed(ctx, accountID)
	if err == nil && !allowed {
		return errors.New("账号已暂停或停用，擦亮已停止")
	}
	return err
}

// keepPolishCookie 保存擦亮已发出之后的响应 Cookie，返回后续请求应使用的 Cookie。
// 凭证已被登录或续期更新时丢弃本次 Cookie，并把 credential 换成最新凭证的会话，
// 使后续核实不会用旧凭证请求平台；其他落库错误原样返回。
func (c *accountTaskCoordinator) keepPolishCookie(ctx context.Context, accountID, current, updated string, credential *accountTaskCredentialSession) (string, error) {
	// next、err 是落库后的最新 Cookie 及错误。
	next, err := c.persistResponseCookie(ctx, accountID, current, updated, credential)
	if !errors.Is(err, errAccountTaskCredentialChanged) {
		return next, err
	}
	c.logger.Info("擦亮期间凭证已更新，改用最新凭证核实结果", "account", accountID)
	// fresh、openErr 是按最新凭证重建的会话及读取错误。
	fresh, openErr := c.openAccountTaskCredentialSession(ctx, accountID)
	if openErr != nil {
		// 凭证确实已被更新，重建失败按可重试处理：重试时会先读状态，不需要人工核对。
		return current, fmt.Errorf("%w: 读取最新凭证失败: %w", errAccountTaskCredentialChanged, openErr)
	}
	*credential = fresh
	return fresh.cookieValue, nil
}

// failPolishRequest 在平台请求失败时先保存已收到的响应 Cookie，再以 cause 结束运行。
func (c *accountTaskCoordinator) failPolishRequest(ctx context.Context, run *polishRun, credential *accountTaskCredentialSession, cookies string, cause error) error {
	// persistErr 保存失败响应已轮换凭证的写回错误，避免错误路径丢弃平台凭证。
	// 写回失败不转人工核对：重试会先读状态，不会重复擦亮，自动恢复优于停下等待处理。
	_, persistErr := c.persistResponseCookie(ctx, run.accountID, cookies, "", credential)
	return errors.Join(c.failPolish(ctx, run, cause), persistErr)
}

// logPolishResult 记录本次运行的账号类型与结论，成功和失败共用同一条日志便于排查。
func (c *accountTaskCoordinator) logPolishResult(run *polishRun, message string) {
	c.logger.Info("账号擦亮结果", "account", run.accountID, "account_type", run.accountType, "message", message)
}

// succeedPolish 记录 message，并把运行收口为成功。
func (c *accountTaskCoordinator) succeedPolish(ctx context.Context, run *polishRun, message string) error {
	run.summary.Success = 1
	run.summary.Message = message
	c.logPolishResult(run, message)
	return c.completePolish(ctx, run)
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
	c.logPolishResult(run, errorString(cause))
	return errors.Join(cause, c.finishAccountTaskRun(saveCtx, run.key, "failed", run.summary.Success, run.summary.Failed, errorString(cause), time.Now().UTC().Add(polishRetryDelay).Unix()))
}

// failPolishCredential 处理响应 Cookie 无法写回的错误 cause。凭证被登录或续期更新时
// 按普通失败延后重试并在下次使用最新凭证；其他落库故障无法确认本地状态，隔离为人工核对。
func (c *accountTaskCoordinator) failPolishCredential(ctx context.Context, run *polishRun, cause error) error {
	if errors.Is(cause, errAccountTaskCredentialChanged) {
		return c.failPolish(ctx, run, cause)
	}
	c.logPolishResult(run, errorString(cause))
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
