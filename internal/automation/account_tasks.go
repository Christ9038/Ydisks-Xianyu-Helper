package automation

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"xianyu-go/internal/db"
	"xianyu-go/internal/xianyu/cookierefresh"
	"xianyu-go/internal/xianyu/mtop"
	"xianyu-go/internal/xianyu/protocol"
)

// TaskAutoRate 用于本次流程后续判断的任务AutoRate
const (
	TaskAutoRate   = "auto_rate"
	TaskAutoPolish = "auto_polish"
	// TaskAutoFlower 是买家确认收货后自动向买家索要小红花的账号任务。
	TaskAutoFlower = "auto_flower"
)

// accountTaskRiskMinHold 是账号任务遇到平台风控后必须保持阻断的最短时长。
// 它不是“冷却到点自动重放”的触发条件：解除阻断还要求账号凭证已经变化（用户通过验证后更新了 Cookie），
// 该下限只用于防止例行 Cookie 轮换在风控刚发生时就放行后台批量任务。
const accountTaskRiskMinHold = 30 * time.Minute

// accountTaskRiskBlock 记录一个账号因平台风控验证被暂停后台批量任务时的事实。
type accountTaskRiskBlock struct {
	// fingerprint 是遇到风控时的凭证指纹（不含凭证原文）；为空表示当时无法读取凭证，只能由用户手动执行任务解除。
	fingerprint string
	// blockedAt 是进入阻断的时间，用于计算最短保持时长。
	blockedAt time.Time
	// minHold 是解除前必须保持的最短时长；风控为 accountTaskRiskMinHold，会话类失效为零，只等待凭证变化。
	minHold time.Duration
	// loginOnly 表示 fingerprint 只覆盖登录态 Cookie；会话失效时忽略签名令牌等自动轮换值，避免失败响应的写回被当成重新登录。
	loginOnly bool
	// notified 表示本次阻断已发送过暂停通知，仅延期任务使用。
	notified bool
}

// errAccountTaskSessionInvalid 表示凭证仍是已确认失效的会话，本次没有请求平台。
var errAccountTaskSessionInvalid = errors.New("账号 Session 已失效，已停止自动化 API 请求，等待续期或重新登录")

// errAccountTaskCredentialRenewed 表示本轮任务因凭证已续期而提前结束，等待后续扫描使用新凭证重试。
var errAccountTaskCredentialRenewed = errors.New("账号任务凭证已续期，等待下一轮重试")

// errAccountTaskCredentialChanged 表示任务执行期间凭证已被登录或续期等流程更新，旧会话的 Cookie 不得写回。
var errAccountTaskCredentialChanged = errors.New("账号凭证已被其他流程更新，已拒绝旧任务 Cookie 写回，请使用最新凭证重试")

// AccountTaskClient 用于本次流程后续判断的账号任务Client
type AccountTaskClient interface {
	RateBuyer(ctx context.Context, cookiesStr, tradeID, feedback string) (*mtop.AccountTaskResult, error)
	// FetchPolishState 读取账号类型与当日擦亮状态，最多请求两次。
	FetchPolishState(ctx context.Context, cookiesStr string) (*mtop.PolishState, error)
	// FetchItemsPage 读取第 pageNumber 页在售商品；仅在擦亮后状态未变化时用于确认账号是否没有商品。
	FetchItemsPage(ctx context.Context, cookiesStr string, pageNumber, pageSize int) (*mtop.ItemListResult, error)
	// PolishAccount 发送一次账号级擦亮请求；doTask 按账号类型决定。
	PolishAccount(ctx context.Context, cookiesStr string, doTask bool) (*mtop.AccountTaskResult, error)
	// RequireFlower 为已确认收货订单 tradeID 向买家索要小红花；平台会给买家推送求花卡片。
	RequireFlower(ctx context.Context, cookiesStr, tradeID string) (*mtop.AccountTaskResult, error)
}

// accountTaskCookieWriter 表示能够保留 Cookie 快照 metadata 的账号任务写回能力。
type accountTaskCookieWriter interface {
	// UpdateRenewalCookie 保存平台响应产生的 Cookie 与完整 metadata。
	UpdateRenewalCookie(ctx context.Context, cookieID, cookieValue, metadataJSON string, lastRefreshAt int64) error
}

// accountTaskCredentialSession 保存一次账号任务使用的请求上下文和 Cookie 会话。
// 外部平台请求结束后必须通过该会话收口响应 Cookie，避免失败响应丢失凭证轮换。
type accountTaskCredentialSession struct {
	// requestContext 携带权威 Cookie 快照或历史扁平 Cookie 会话。
	requestContext context.Context
	// cookieSession 吸收本次任务所有 MTOP 响应的 Set-Cookie。
	cookieSession *mtop.CookieSession
	// cookieValue 保存任务开始时读取到的扁平 Cookie，供无快照兼容路径使用。
	cookieValue string
	// persistedValue 和 persistedMetadata 固定最近一次成功读写的凭证版本，仅用于锁内冲突校验。
	persistedValue    string
	persistedMetadata string
}

// AccountTaskSummary 用于本次流程后续判断的账号任务Summary
type AccountTaskSummary struct {
	TaskType string `json:"task_type"`
	Found    int    `json:"found"`
	Success  int    `json:"success"`
	Failed   int    `json:"failed"`
	Skipped  int    `json:"skipped"`
	Message  string `json:"message,omitempty"`
	// InProgress 表示任务仍在后台执行，统计尚不是最终结果。
	InProgress bool `json:"in_progress,omitempty"`
}

// accountTaskCoordinator 负责账号自动评价、商品擦亮和凭证阻断状态。
// 它拥有账号任务专用的 Session 指纹状态，Center 只保留兼容调用入口和依赖装配。
// accountTaskCoordinator 用于本次流程后续判断的账号任务Coordinator
type accountTaskCoordinator struct {
	// repository 提供账号任务所需的最小持久化能力。
	repository AccountTaskRepository
	// client 返回构造期固定的账号任务平台客户端。
	client func() AccountTaskClient
	// senders 用于把任务响应 Cookie 同步到在线账号运行时。
	senders SenderProvider
	// recoverer 返回构造期固定的凭证恢复器。
	recoverer func() CredentialRecoverer
	// logger 记录账号任务扫描、凭证恢复和 Cookie 持久化异常；空商品列表是成功态，使用 Info 记录。
	logger interface {
		Debug(string, ...any)
		Info(string, ...any)
		Warn(string, ...any)
	}
	// sessionExpired 保存 Session 失效时的凭证指纹，阻止同一凭证继续调用平台 API；仅 Token 失效不进入该阻断表。
	sessionExpired sync.Map
	// riskBlocked 保存遇到平台风控验证的账号（accountID → accountTaskRiskBlock），阻止调度扫描继续为该账号发起评价、擦亮请求。
	// 该表只在内存中维护，由 sync.Map 自身保证并发安全；进程重启后清空，届时最多再探测一次。
	riskBlocked sync.Map
	// deferredBlocked 保存延期任务重放时遇到平台阻断的账号，登记与解除方式同 riskBlocked；
	// 两者分开登记，避免擦亮等后台任务触发风控时连带暂停付款发货的续跑。
	deferredBlocked sync.Map
	// createdAt 是本进程创建协调器的时间，早于它的执行中运行必然属于已退出的进程；创建后只读。
	createdAt time.Time
	// manualRuns 管理手动账号任务的后台协程与最近结果，由调度器打开、关闭并等待。
	manualRuns manualTaskGroup
	// slots 串行化同一账号的手动任务、定时扫描与续跑。
	slots accountTaskSlots
}

// taskRiskBaseline 返回账号任务开始前的风控证据摘要；读取失败返回空串。
// 整批请求都使用开始时的凭证，期间登录、续期或通过安全验证得到的新凭证没有触发风控，因此不计入基准。
func (c *accountTaskCoordinator) taskRiskBaseline(ctx context.Context, accountID string) string {
	// data、err 是最小凭证视图及读取错误。
	data, err := c.repository.GetCookieRuntimeData(ctx, accountID)
	if err != nil {
		return ""
	}
	return protocol.RiskEvidence(credentialState(data))
}

// noteAccountTaskRisk 在账号任务返回平台风控验证错误时登记账号级阻断；其他错误不做任何处理。
// baseline 是任务开始前由 taskRiskBaseline 取得的摘要，为空时无法判断凭证是否变化，阻断只能由手动执行解除；taskErr 是任务返回的原始错误。
// 阻断后调度扫描不再为该账号请求平台，直到凭证恢复（且超过最短保持时长）或手动执行一次任务。
func (c *accountTaskCoordinator) noteAccountTaskRisk(accountID, baseline string, taskErr error) {
	if taskErr == nil || !mtop.IsRiskVerificationErr(taskErr) {
		return
	}
	c.riskBlocked.Store(accountID, accountTaskRiskBlock{fingerprint: baseline, blockedAt: time.Now(), minHold: accountTaskRiskMinHold})
	c.logger.Warn("账号任务命中平台风控验证，已暂停该账号的自动评价与擦亮；请通过验证并更新 Cookie，或在确认恢复后手动执行任务", "account", accountID)
}

// accountTaskRiskBlocked 判断账号是否仍因平台风控验证被暂停后台批量任务。
// 只有同时满足“凭证已变化”和“超过最短保持时长”才解除阻断；读取凭证失败时保持阻断并返回错误。
func (c *accountTaskCoordinator) accountTaskRiskBlocked(ctx context.Context, accountID string) (bool, error) {
	return c.platformHoldActive(ctx, &c.riskBlocked, accountID)
}

// platformHoldActive 判断 holds 中登记的账号阻断是否仍有效；满足最短时长且凭证已变化时删除登记并放行。
// holds 只能是本协调器持有的阻断表；凭证指纹不可读时保持阻断。
func (c *accountTaskCoordinator) platformHoldActive(ctx context.Context, holds *sync.Map, accountID string) (bool, error) {
	// stored、found 是该账号登记的阻断事实；未登记表示没有阻断。
	stored, found := holds.Load(accountID)
	if !found {
		return false, nil
	}
	// block 是登记时保存的凭证指纹与阻断时间。
	block := stored.(accountTaskRiskBlock)
	if block.fingerprint == "" || time.Since(block.blockedAt) < block.minHold {
		return true, nil
	}
	// current、fingerprintErr 是当前凭证指纹及读取错误；无法确认凭证变化时不得放行。
	current, fingerprintErr := c.blockFingerprint(ctx, accountID, block, nil)
	if fingerprintErr != nil {
		return true, fingerprintErr
	}
	if !protocol.EvidenceUpdated(block.fingerprint, current) {
		return true, nil
	}
	holds.Delete(accountID)
	return false, nil
}

// accountAutomationAllowed 判断账号是否未暂停且仍处于启用状态。
func (c *accountTaskCoordinator) accountAutomationAllowed(ctx context.Context, accountID string) (bool, error) {
	if c == nil || c.repository == nil {
		return false, fmt.Errorf("账号任务存储未初始化")
	}
	// paused 表示账号是否被用户临时暂停。
	// err 保存读取账号暂停状态的错误。
	// paused、err 用于本次流程后续判断的paused、err
	paused, _, err := c.repository.IsPaused(ctx, accountID)
	if err != nil {
		return false, fmt.Errorf("读取账号暂停状态: %w", err)
	}
	// enabled 表示账号是否处于启用状态。
	// statusErr 保存读取账号启用状态的错误。
	// enabled、statusErr 用于本次流程后续判断的enabled、statusErr
	enabled, statusErr := c.repository.Status(ctx, accountID)
	if statusErr != nil {
		return false, fmt.Errorf("读取账号启用状态: %w", statusErr)
	}
	return !paused && enabled, nil
}

// manualPolishContextKey 标记 context 属于用户点击的立即擦亮。
type manualPolishContextKey struct{}

// runAccountTask 执行指定账号任务，并在执行前检查账号状态门禁。
func (c *accountTaskCoordinator) runAccountTask(ctx context.Context, accountID, taskType string) (AccountTaskSummary, error) {
	// requestedAt 是用户发起时间；此后登记的平台阻断不在用户确认范围内，不得因本次执行解除。
	requestedAt := time.Now()
	// release、slotErr 是账号执行权的释放函数及等待取消错误；同账号其他任务执行期间在此排队。
	release, slotErr := c.slots.acquire(ctx, accountID)
	if slotErr != nil {
		return AccountTaskSummary{TaskType: taskType}, fmt.Errorf("%w: %w", errAccountTaskInterrupted, slotErr)
	}
	defer release()
	// allowed、err 用于本次流程后续判断的allowed、err
	allowed, err := c.accountAutomationAllowed(ctx, accountID)
	if err != nil {
		return AccountTaskSummary{TaskType: taskType}, err
	}
	if !allowed {
		return AccountTaskSummary{TaskType: taskType}, fmt.Errorf("账号已停用或暂停，无法执行任务")
	}
	// 手动执行是用户明确发起的单次操作，视为用户已确认风控解除；若平台仍要求验证，本次执行会重新登记阻断。
	// 排队期间同账号任务新触发的风控例外：用户点击时并不知情，必须保持阻断。
	if stored, found := c.riskBlocked.Load(accountID); found && stored.(accountTaskRiskBlock).blockedAt.After(requestedAt) { // stored、found 是当前风控登记。
		return AccountTaskSummary{TaskType: taskType}, errors.New("排队期间账号触发平台安全验证，本次任务已取消；请通过验证后再执行")
	}
	c.riskBlocked.Delete(accountID)
	// startedAt 是执行开始时间；延期任务的暂停要等本次执行证明平台可用后才解除。
	startedAt := time.Now()
	// riskBaseline 是执行前的风控证据摘要。
	riskBaseline := c.taskRiskBaseline(ctx, accountID)
	// settings、err 用于本次流程后续判断的settings、err
	settings, err := c.repository.Get(ctx, accountID)
	if err != nil {
		return AccountTaskSummary{TaskType: taskType}, err
	}
	// runCtx 在手动擦亮时带上交互节流标记；手动评价和求花是批量循环，仍按后台节流。
	runCtx := ctx
	if taskType == TaskAutoPolish {
		runCtx = context.WithValue(ctx, manualPolishContextKey{}, true)
	}
	// summary、runErr 是本次手动执行结果。
	summary, runErr := c.runConfiguredAccountTask(runCtx, settings, taskType, beijingNow())
	c.settleDeferredHoldAfterManualRun(ctx, accountID, startedAt, riskBaseline, runErr)
	return summary, runErr
}

// runConfiguredAccountTask 按 settings 执行一类账号任务并登记平台阻断；now 决定擦亮的业务日期。调用方必须已持有账号执行权。
func (c *accountTaskCoordinator) runConfiguredAccountTask(ctx context.Context, settings db.AccountTaskSettings, taskType string, now time.Time) (AccountTaskSummary, error) {
	if // blocked、err 用于本次流程后续判断的blocked、err
	blocked, err := c.accountTaskSessionBlocked(ctx, settings.CookieID); err != nil {
		return AccountTaskSummary{TaskType: taskType}, err
	} else if blocked {
		return AccountTaskSummary{TaskType: taskType, Skipped: 1, Message: "Session 已失效，等待续期或重新登录"},
			errAccountTaskSessionInvalid
	}
	// summary 用于本次流程后续判断的summary
	var (
		summary AccountTaskSummary
		err     error
	)
	// riskBaseline 是任务开始前的风控证据摘要。
	riskBaseline := c.taskRiskBaseline(ctx, settings.CookieID)
	switch taskType {
	case TaskAutoRate:
		summary, err = c.runAutoRate(ctx, settings)
	case TaskAutoPolish:
		summary, err = c.runAutoPolish(ctx, settings, now, true)
	case TaskAutoFlower:
		summary, err = c.runAutoFlower(ctx, settings)
	default:
		return AccountTaskSummary{TaskType: taskType}, fmt.Errorf("不支持的账号任务: %s", taskType)
	}
	c.noteAccountTaskRisk(settings.CookieID, riskBaseline, err)
	if err != nil && mtop.IsSessionExpiredErr(err) {
		err = c.recoverAccountTaskCredential(ctx, settings.CookieID, err)
	}
	return summary, err
}

// scanAccountTasks 封装scan账号任务列表业务协调。
func (c *accountTaskCoordinator) scanAccountTasks(ctx context.Context) {
	if c.client() == nil || c.repository == nil {
		return
	}
	// settings、err 用于本次流程后续判断的settings、err
	settings, err := c.repository.Enabled(ctx)
	if err != nil {
		c.logger.Warn("扫描账号任务配置失败", "err", err)
		return
	}
	// now 用于本次流程后续判断的now
	now := beijingNow()
	// setting 表示当前遍历过程中的设置
	for _, setting := range settings {
		if ctx.Err() != nil {
			return
		}
		c.scanAccount(ctx, setting, now)
	}
}

// scanAccount 执行单个账号到期的自动评价、求花与擦亮；now 是本轮扫描的北京时间。
// 账号正在执行手动任务时跳过，由下一轮扫描处理，避免并行会话互相覆盖凭证。
func (c *accountTaskCoordinator) scanAccount(ctx context.Context, setting db.AccountTaskSettings, now time.Time) {
	// release、acquired 是账号执行权的释放函数及是否占用成功。
	release, acquired := c.slots.tryAcquire(setting.CookieID)
	if !acquired {
		return
	}
	defer release()
	// allowed、err 用于本次流程后续判断的allowed、err
	allowed, err := c.accountAutomationAllowed(ctx, setting.CookieID)
	if err != nil {
		c.logger.Warn("检查账号任务账号状态失败", "account", setting.CookieID, "err", err)
		return
	}
	if !allowed {
		return
	}
	if // blocked、blockErr 用于本次流程后续判断的blocked、blockErr
	blocked, blockErr := c.accountTaskSessionBlocked(ctx, setting.CookieID); blockErr != nil || blocked {
		if blockErr != nil {
			c.logger.Warn("检查账号任务 Session 状态失败", "account", setting.CookieID, "err", blockErr)
		} else if blocked {
			c.logger.Info("账号任务因 Session 已失效跳过，等待凭证续期", "account", setting.CookieID)
		}
		return
	}
	if // riskBlocked、riskErr 表示账号是否仍因平台风控验证暂停后台任务，以及读取凭证指纹的错误。
	riskBlocked, riskErr := c.accountTaskRiskBlocked(ctx, setting.CookieID); riskErr != nil || riskBlocked {
		if riskErr != nil {
			c.logger.Warn("检查账号任务风控状态失败", "account", setting.CookieID, "err", riskErr)
		} else {
			c.logger.Debug("账号任务因平台风控验证暂停，等待凭证更新或手动执行", "account", setting.CookieID)
		}
		return
	}
	if setting.AutoRateEnabled {
		// summary、err 保存本轮自动评价扫描结果及其错误；成功结果必须落一条可检索日志。
		summary, err := c.runConfiguredAccountTask(ctx, setting, TaskAutoRate, now)
		if err != nil {
			if errors.Is(err, errAccountTaskInterrupted) {
				c.logger.Info("自动评价扫描因服务停止中断", "account", setting.CookieID)
			} else if errors.Is(err, errAccountTaskCredentialRenewed) {
				c.logger.Info("自动评价扫描因凭证续期暂停，下一轮自动重试", "account", setting.CookieID, "err", err)
			} else {
				c.logger.Warn("自动评价扫描失败", "account", setting.CookieID, "err", err)
			}
		} else {
			c.logger.Debug("自动评价扫描完成", "account", setting.CookieID,
				"found", summary.Found, "success", summary.Success, "failed", summary.Failed, "skipped", summary.Skipped)
		}
	}
	if setting.AutoFlowerEnabled {
		if // blocked 表示本轮自动评价刚把 Session 判定失效；同一轮不得再为该账号发起求花请求。
		blocked, _ := c.accountTaskSessionBlocked(ctx, setting.CookieID); blocked {
			return
		}
		if // riskBlocked 表示本轮自动评价刚刚命中风控；同一轮扫描不得再为该账号发起求花请求。
		riskBlocked, _ := c.accountTaskRiskBlocked(ctx, setting.CookieID); riskBlocked {
			return
		}
		// flowerSummary、flowerErr 保存本轮自动求花结果及其错误；风控与 Session 失效由 runConfiguredAccountTask 统一登记。
		flowerSummary, flowerErr := c.runConfiguredAccountTask(ctx, setting, TaskAutoFlower, now)
		if flowerErr != nil {
			if errors.Is(flowerErr, errAccountTaskInterrupted) {
				c.logger.Info("自动求小红花因服务停止中断", "account", setting.CookieID)
			} else if errors.Is(flowerErr, errAccountTaskCredentialRenewed) {
				c.logger.Info("自动求小红花因凭证续期暂停，下一轮自动重试", "account", setting.CookieID, "err", flowerErr)
			} else {
				c.logger.Warn("自动求小红花失败", "account", setting.CookieID, "err", flowerErr)
			}
		} else if flowerSummary.Found > 0 {
			c.logger.Info("自动求小红花完成", "account", setting.CookieID,
				"found", flowerSummary.Found, "success", flowerSummary.Success, "failed", flowerSummary.Failed, "skipped", flowerSummary.Skipped)
		}
	}
	if setting.AutoPolishEnabled && polishDue(setting, now) {
		if // blocked 用于本次流程后续判断的blocked
		blocked, _ := c.accountTaskSessionBlocked(ctx, setting.CookieID); blocked {
			return
		}
		if // riskBlocked 表示本轮自动评价刚刚命中风控；同一轮扫描不得再为该账号发起擦亮请求。
		riskBlocked, _ := c.accountTaskRiskBlocked(ctx, setting.CookieID); riskBlocked {
			return
		}
		// riskBaseline 是擦亮开始前的风控证据摘要。
		riskBaseline := c.taskRiskBaseline(ctx, setting.CookieID)
		// polishSummary、taskErr 保存本轮擦亮结果及其错误；成功结果必须落一条可检索日志。
		polishSummary, taskErr := c.runAutoPolish(ctx, setting, now, false)
		c.noteAccountTaskRisk(setting.CookieID, riskBaseline, taskErr)
		if taskErr != nil && mtop.IsSessionExpiredErr(taskErr) {
			taskErr = c.recoverAccountTaskCredential(ctx, setting.CookieID, taskErr)
		}
		if taskErr != nil {
			if errors.Is(taskErr, errAccountTaskInterrupted) {
				c.logger.Info("每日擦亮因服务停止中断，重启后自动继续", "account", setting.CookieID)
			} else if errors.Is(taskErr, errAccountTaskCredentialRenewed) {
				c.logger.Info("每日擦亮因凭证续期暂停，下一轮自动重试", "account", setting.CookieID, "err", taskErr)
			} else {
				c.logger.Warn("每日擦亮失败", "account", setting.CookieID, "err", taskErr)
			}
		} else {
			c.logger.Info("每日擦亮完成", "account", setting.CookieID,
				"found", polishSummary.Found, "success", polishSummary.Success,
				"failed", polishSummary.Failed, "skipped", polishSummary.Skipped)
		}
	}
}

// recoverAccountTaskCredential 仅为 accountID 的明确 Session 失效请求账号恢复；ctx 控制存储和续期生命周期。
// c 维护同凭证的自动化阻断；credentialErr 为原始平台错误，返回值保留其分类并说明恢复结果。
func (c *accountTaskCoordinator) recoverAccountTaskCredential(ctx context.Context, accountID string, credentialErr error) error {
	if !mtop.IsSessionExpiredErr(credentialErr) {
		return credentialErr
	}
	// fingerprint、fingerprintErr 保存当前凭证指纹及读取失败；用于阻止同一失效会话继续发送业务请求。
	fingerprint, fingerprintErr := c.accountCredentialFingerprint(ctx, accountID)
	if fingerprintErr == nil {
		c.sessionExpired.Store(accountID, fingerprint)
	}
	c.logger.Warn("自动化 API 检测到 Session 失效，停止后续请求并开始即时续期", "account", accountID, "err", credentialErr)
	// recoverer 是固定装配的账号恢复端口，只接收明确的 Session 失效。
	if recoverer := c.recoverer(); recoverer != nil && recoverer.RecoverExpiredCredential(ctx, accountID) {
		c.sessionExpired.Delete(accountID)
		return fmt.Errorf("%w；%w；Session 续期成功，本次自动化已停止，下一轮将使用新凭证", errAccountTaskCredentialRenewed, credentialErr)
	}
	return fmt.Errorf("%w；已停止该账号自动化 API 请求，等待续期或重新登录", credentialErr)
}

// accountTaskSessionBlocked 封装账号任务会话Blocked业务协调。
func (c *accountTaskCoordinator) accountTaskSessionBlocked(ctx context.Context, accountID string) (bool, error) {
	// blockedFingerprint、ok 用于本次流程后续判断的blockedFingerprint、ok
	blockedFingerprint, ok := c.sessionExpired.Load(accountID)
	if !ok {
		return false, nil
	}
	// current、err 用于本次流程后续判断的current、err
	current, err := c.accountCredentialFingerprint(ctx, accountID)
	if err != nil {
		return true, err
	}
	if current != blockedFingerprint.(string) {
		c.sessionExpired.Delete(accountID)
		return false, nil
	}
	return true, nil
}

// accountCredentialFingerprint 封装账号CredentialFingerprint业务协调。
func (c *accountTaskCoordinator) accountCredentialFingerprint(ctx context.Context, accountID string) (string, error) {
	// data 是生成自动化 Session 阻断指纹所需的最小 Cookie 与 metadata 输入。
	data, err := c.repository.GetCookieRuntimeData(ctx, accountID)
	if err != nil {
		return "", err
	}
	// sum 是不暴露凭证内容的稳定摘要，用于判断续期是否更新了账号凭证。
	sum := sha256.Sum256([]byte(data.Value + "\x00" + data.MetadataJSON))
	return fmt.Sprintf("%x", sum[:]), nil
}

// openAccountTaskCredentialSession 读取账号任务使用的最小凭证视图，并构造可吸收响应 Cookie 的请求上下文。
func (c *accountTaskCoordinator) openAccountTaskCredentialSession(ctx context.Context, accountID string) (accountTaskCredentialSession, error) {
	// data 保存账号任务所需的 Cookie 和 metadata；不读取登录密码或账号资料。
	data, err := c.repository.GetCookieRuntimeData(ctx, accountID)
	if err != nil {
		return accountTaskCredentialSession{}, err
	}
	// cookieValue 保存数据库中的扁平 Cookie；旧测试仓储没有运行时视图时回退到兼容读取接口。
	cookieValue := data.Value
	if strings.TrimSpace(cookieValue) == "" && strings.TrimSpace(data.MetadataJSON) == "" {
		cookieValue, err = c.repository.GetValue(ctx, accountID)
		if err != nil {
			return accountTaskCredentialSession{}, err
		}
	}
	// requestContext 保存携带本轮 Cookie 会话的外部请求上下文。
	var requestContext context.Context
	// 声明出站账号作用域，使该请求按账号绑定的代理出站。
	ctx = mtop.WithAccountScope(ctx, accountID)
	// pacedContext 默认走后台节流；用户点击的立即擦亮请求数固定，按普通用户操作的间隔发送。
	pacedContext := ctx
	if manual, _ := ctx.Value(manualPolishContextKey{}).(bool); !manual { // manual 表示本次是用户点击的擦亮。
		pacedContext = mtop.WithBackgroundPacing(ctx)
	}
	// session 保存本轮平台响应的 Cookie 更新；完整快照优先于扁平 Cookie。
	var session *mtop.CookieSession
	// snapshot、complete 保存 metadata 中的完整 Cookie 快照及其有效性。
	if snapshot, complete := cookierefresh.SnapshotFromMetadataOK(data.MetadataJSON); complete {
		requestContext, session = mtop.WithCookieSnapshot(pacedContext, snapshot)
	} else {
		requestContext, session = mtop.WithFlatCookieSession(pacedContext, cookieValue)
	}
	return accountTaskCredentialSession{requestContext: requestContext, cookieSession: session, cookieValue: cookieValue, persistedValue: data.Value, persistedMetadata: data.MetadataJSON}, nil
}

// finishAccountTaskRun 保存账号任务的最终状态；首次写入失败时立即隔离运行记录，避免外部动作已经成功却被下一轮重复执行。
// 返回值会同时保留首次写入和隔离写入的错误，调用方可据此告警并阻止自动重放。
func (c *accountTaskCoordinator) finishAccountTaskRun(ctx context.Context, runKey, status string, success, failed int, message string, nextRetryAt int64) error {
	// saveCtx、saveCancel 保证平台动作已有结果时，终态写入不受服务停止影响。
	saveCtx, saveCancel := newAccountTaskCompensationContext(ctx)
	defer saveCancel()
	// finishErr 表示尝试写入预期运行状态时的数据库错误。
	finishErr := c.repository.FinishRun(saveCtx, runKey, status, success, failed, message, nextRetryAt)
	if finishErr == nil {
		return nil
	}
	// quarantineMessage 说明外部动作结果已经产生但本地状态未能正常收口，禁止系统自动重放。
	quarantineMessage := fmt.Sprintf("账号任务外部动作结果可能已执行，但运行状态保存失败，请人工核对，禁止自动重放: %v", finishErr)
	// quarantineCtx、cancel 确保人工核对状态写入不受已取消请求影响，并在函数返回时释放计时器。
	quarantineCtx, cancel := newAccountTaskCompensationContext(ctx)
	defer cancel()
	// quarantineErr 表示补偿上下文下写入 needs_review 隔离状态的数据库错误；该错误必须与首次收口失败一并返回。
	quarantineErr := c.repository.FinishRun(quarantineCtx, runKey, "needs_review", success, failed, quarantineMessage, 0)
	if quarantineErr != nil {
		return errors.Join(
			errAutomationNeedsReview,
			fmt.Errorf("保存账号任务运行结果失败: %w", finishErr),
			fmt.Errorf("保存账号任务人工核对状态失败: %w", quarantineErr),
		)
	}
	return errors.Join(errAutomationNeedsReview, fmt.Errorf("保存账号任务运行结果失败: %w", finishErr))
}

// quarantineAccountTaskRun 将外部动作结果未知的账号任务运行记录隔离到人工核对状态。
// 当隔离写入再次失败时，返回值会保留原始原因和第二次数据库错误。
func (c *accountTaskCoordinator) quarantineAccountTaskRun(ctx context.Context, runKey string, success, failed int, reason error) error {
	// quarantineMessage 将本地持久化故障转换为运维可识别的人工核对原因。
	quarantineMessage := fmt.Sprintf("账号任务外部动作结果未知，请人工核对，禁止自动重放: %v", reason)
	// quarantineCtx、cancel 确保人工核对状态写入不受已取消请求影响，并在函数返回时释放计时器。
	quarantineCtx, cancel := newAccountTaskCompensationContext(ctx)
	defer cancel()
	// quarantineErr 表示补偿上下文下再次写入 needs_review 状态的数据库错误；它决定是否需要同时报告两次持久化失败。
	quarantineErr := c.repository.FinishRun(quarantineCtx, runKey, "needs_review", success, failed, quarantineMessage, 0)
	if quarantineErr != nil {
		return errors.Join(
			errAutomationNeedsReview,
			fmt.Errorf("账号任务本地持久化失败: %w", reason),
			fmt.Errorf("保存账号任务人工核对状态失败: %w", quarantineErr),
		)
	}
	return errors.Join(errAutomationNeedsReview, fmt.Errorf("账号任务本地持久化失败: %w", reason))
}

// newAccountTaskCompensationContext 基于调用方值域创建不受其取消影响的短时补偿上下文；返回的取消函数由调用方负责释放计时器。
func newAccountTaskCompensationContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
}

// persistTaskCookieSession 保存 credential 收到的响应；ctx 控制存储，账号和旧新值用于兼容客户端。
// 先在账号锁内校验凭证版本并写回，再在锁外通知运行时；冲突返回错误且不覆盖并发更新。
func (c *accountTaskCoordinator) persistTaskCookieSession(ctx context.Context, accountID, oldValue, newValue string, credential *accountTaskCredentialSession) (string, error) {
	// previousMetadata 记录写回前的作用域版本，只有属性变化时也必须通知运行时。
	previousMetadata := credential.persistedMetadata
	// value、err 保存锁内写回结果；运行时同步必须在锁已经释放后执行。
	value, err := c.persistTaskCredentialLocked(ctx, accountID, oldValue, newValue, credential)
	if err != nil {
		return oldValue, err
	}
	if (value != oldValue || credential.persistedMetadata != previousMetadata) && c.senders != nil {
		// sender、ok 保存当前在线运行时，回调可能重新申请同一账号凭证锁。
		if sender, ok := c.senders.Sender(accountID); ok && sender != nil {
			sender.UpdateCookie(value)
		}
	}
	return value, nil
}

// persistTaskCredentialLocked 以 credential 的最近持久化版本拒绝旧请求覆盖新登录；返回已保存值或不含凭证的错误。
// ctx 控制数据库调用，accountID 定位账号，oldValue/newValue 兼容没有主动更新会话的客户端。
func (c *accountTaskCoordinator) persistTaskCredentialLocked(ctx context.Context, accountID, oldValue, newValue string, credential *accountTaskCredentialSession) (string, error) {
	// value、snapshot、changed 保存本次请求会话内的响应更新，均不得写入日志。
	value, snapshot, changed := credential.cookieSession.State()
	if snapshot == nil && strings.TrimSpace(newValue) != "" && newValue != oldValue {
		value = strings.TrimSpace(newValue)
	}
	if !changed && (strings.TrimSpace(newValue) == "" || value == oldValue) {
		return oldValue, nil
	}
	// locker、ok 提供只覆盖本地校验与写回的账号凭证锁。
	if locker, ok := c.repository.(accountTaskCredentialLocker); ok {
		// unlock 必须在返回运行时通知层之前执行，禁止锁内调用发送器。
		unlock := locker.LockAccountCredentials(accountID)
		defer unlock()
	}
	// data、err 保存最新持久化凭证，用于比较请求开始或上次写回时的版本。
	data, err := c.repository.GetCookieRuntimeData(ctx, accountID)
	if err != nil {
		return oldValue, fmt.Errorf("读取账号任务 Cookie metadata: %w", err)
	}
	if data.Value != credential.persistedValue || data.MetadataJSON != credential.persistedMetadata {
		return oldValue, errAccountTaskCredentialChanged
	}
	// metadata 保留本次响应的完整作用域；扁平会话不伪造完整快照。
	metadata := cookierefresh.MetadataWithoutSnapshot(data.MetadataJSON)
	if snapshot != nil {
		metadata = cookierefresh.MetadataWithSnapshot(data.MetadataJSON, snapshot)
	}
	if value == data.Value && metadata == data.MetadataJSON {
		return data.Value, nil
	}
	// writer、ok 区分生产完整凭证仓储与旧测试仓储，二者都在相同版本校验后写回。
	if writer, ok := c.repository.(accountTaskCookieWriter); ok {
		err = writer.UpdateRenewalCookie(ctx, accountID, value, metadata, time.Now().Unix())
	} else {
		err = c.repository.UpdateValueExisting(ctx, accountID, value)
	}
	if err != nil {
		return oldValue, fmt.Errorf("保存账号任务 Cookie: %w", err)
	}
	credential.persistedValue, credential.persistedMetadata = value, metadata
	return value, nil
}

// persistTaskCookies 保存历史扁平 Cookie；仅在账号没有完整快照或测试替身不支持快照写回时使用。
func (c *accountTaskCoordinator) persistTaskCookies(ctx context.Context, accountID, oldValue, newValue string) (string, error) {
	newValue = strings.TrimSpace(newValue)
	if newValue == "" || newValue == oldValue {
		return oldValue, nil
	}
	if // err 用于本次流程后续判断的err
	err := c.repository.UpdateValueExisting(ctx, accountID, newValue); err != nil {
		c.logger.Warn("保存账号任务响应 Cookie 失败", "account", accountID, "err", err)
		return oldValue, fmt.Errorf("保存账号任务响应 Cookie: %w", err)
	}
	if c.senders != nil {
		if // sender、ok 用于本次流程后续判断的sender、ok
		sender, ok := c.senders.Sender(accountID); ok && sender != nil {
			sender.UpdateCookie(newValue)
		}
	}
	return newValue, nil
}

// beijingNow 封装beijingNow业务协调。
func beijingNow() time.Time {
	return time.Now().In(time.FixedZone("Asia/Shanghai", 8*60*60))
}

// polishDue 封装polishDue业务协调。
func polishDue(settings db.AccountTaskSettings, now time.Time) bool {
	if settings.LastPolishDate == now.Format("2006-01-02") {
		return false
	}
	// target、err 用于本次流程后续判断的target、err
	target, err := time.Parse("15:04", settings.PolishTime)
	if err != nil {
		target, _ = time.Parse("15:04", "03:00")
	}
	return now.Hour() > target.Hour() || now.Hour() == target.Hour() && now.Minute() >= target.Minute()
}
