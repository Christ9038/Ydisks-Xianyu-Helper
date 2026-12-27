package automation

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// manualTaskWait 是手动账号任务请求等待后台结果的最长时间；超过后返回“后台执行中”，任务本身不受影响。
// 该时长足以让首个平台请求返回，使风控与会话失效仍能直接反馈给调用方。
const manualTaskWait = 20 * time.Second

// errManualTasksClosed 表示服务正在停止，不再接受新的手动任务。
var errManualTasksClosed = errors.New("服务正在停止，请在重启后重试")

// ManualTaskStatus 是账号某类任务最近一次手动执行的状态；只保存在内存中，服务重启后清空。
type ManualTaskStatus struct {
	// Summary 是执行统计；InProgress 为 true 时统计尚不是最终结果。
	Summary AccountTaskSummary
	// Error 是执行失败的非敏感原因，成功或执行中为空。
	Error string
}

// manualTaskKey 标识一个账号的一类手动任务。
type manualTaskKey struct {
	// accountID 是任务所属账号。
	accountID string
	// taskType 是账号任务类型。
	taskType string
}

// manualTaskGroup 管理手动触发的后台账号任务。
// 协程由 startAccountTask 启动，以调度器 Context 为取消源，由 closeAndWait 等待退出。
type manualTaskGroup struct {
	// mu 保护 ctx、closed 与 tasks，并保证 wg.Add 不会与 closeAndWait 的 Wait 竞争；持锁期间不执行 I/O。
	mu sync.Mutex
	// ctx 是调度器生命周期上下文；为 nil 表示调度器从未启动。
	ctx context.Context
	// closed 表示已停止接受新任务。
	closed bool
	// tasks 保存每个账号每类任务最近一次手动执行的状态，每个账号最多三条。
	tasks map[manualTaskKey]ManualTaskStatus
	// wg 统计仍在执行的后台任务。
	wg sync.WaitGroup
}

// open 以 ctx 为取消源开始接受后台任务。
func (g *manualTaskGroup) open(ctx context.Context) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ctx, g.closed = ctx, false
}

// reserve 登记 key 对应的后台任务并返回其执行上下文，登记成功的调用方必须在任务结束时调用 finish。
// 调度器从未启动时返回 nil 上下文且不登记；同一任务仍在执行时 busy 为 true；正在停止时返回 errManualTasksClosed。
func (g *manualTaskGroup) reserve(key manualTaskKey) (ctx context.Context, busy bool, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ctx == nil {
		return nil, false, nil
	}
	if g.closed || g.ctx.Err() != nil {
		return nil, false, errManualTasksClosed
	}
	if g.tasks[key].Summary.InProgress {
		return nil, true, nil
	}
	if g.tasks == nil {
		g.tasks = make(map[manualTaskKey]ManualTaskStatus)
	}
	g.tasks[key] = ManualTaskStatus{Summary: AccountTaskSummary{TaskType: key.taskType, InProgress: true}}
	g.wg.Add(1)
	return g.ctx, false, nil
}

// finish 保存 key 的最终结果并注销后台任务；err 为空表示执行成功。
func (g *manualTaskGroup) finish(key manualTaskKey, summary AccountTaskSummary, err error) {
	g.mu.Lock()
	g.tasks[key] = ManualTaskStatus{Summary: summary, Error: errorString(err)}
	g.mu.Unlock()
	g.wg.Done()
}

// list 返回 accountID 各类任务最近一次手动执行的状态，按任务类型排序。
func (g *manualTaskGroup) list(accountID string) []ManualTaskStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	// result 收集该账号的任务状态副本。
	var result []ManualTaskStatus
	// key、status 是当前遍历的任务标识与状态。
	for key, status := range g.tasks {
		if key.accountID == accountID {
			result = append(result, status)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Summary.TaskType < result[j].Summary.TaskType }) // i、j 是待比较的下标。
	return result
}

// closeAndWait 停止接受新任务并等待已登记任务退出；可重复调用。
func (g *manualTaskGroup) closeAndWait() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.wg.Wait()
}

// ManualTasks 返回 accountID 各类任务最近一次手动执行的状态，供页面查询后台结果。
func (c *Center) ManualTasks(accountID string) []ManualTaskStatus {
	if c == nil {
		return nil
	}
	return c.taskRunner.manualRuns.list(accountID)
}

// StartAccountTask 手动执行账号任务（评价、擦亮、求小红花）。任务按节流间隔逐个请求平台，因此在后台执行：
// ctx 只控制调用方等待结果的时间，页面关闭或请求超时不会中断任务；manualTaskWait 内完成时直接返回最终结果，
// 否则返回 InProgress 摘要，最终结果通过 ManualTasks 或运行记录查询。同一账号的同类任务仍在执行时不会重复启动。
// 调度器未启动的独立装配没有后台协程的所有者，改为同步执行。
func (c *Center) StartAccountTask(ctx context.Context, accountID, taskType string) (AccountTaskSummary, error) {
	return c.startAccountTask(ctx, accountID, taskType, manualTaskWait)
}

// startAccountTask 是 StartAccountTask 的实现；wait 是等待后台结果的最长时间，测试可缩短。
func (c *Center) startAccountTask(ctx context.Context, accountID, taskType string, wait time.Duration) (AccountTaskSummary, error) {
	if c == nil {
		return c.RunAccountTask(ctx, accountID, taskType)
	}
	// group 是后台任务登记表。
	group := &c.taskRunner.manualRuns
	// key 标识本次任务。
	key := manualTaskKey{accountID: accountID, taskType: taskType}
	// runCtx、busy、reserveErr 是后台执行上下文、重复执行标志及拒绝原因。
	runCtx, busy, reserveErr := group.reserve(key)
	if reserveErr != nil {
		return AccountTaskSummary{TaskType: taskType}, reserveErr
	}
	if busy {
		return AccountTaskSummary{TaskType: taskType, Skipped: 1, InProgress: true, Message: "任务正在后台执行"}, nil
	}
	if runCtx == nil {
		return c.RunAccountTask(ctx, accountID, taskType)
	}
	// outcome 是后台任务的最终结果。
	type outcome struct {
		// summary 是执行统计。
		summary AccountTaskSummary
		// err 是执行错误。
		err error
	}
	// finished 由后台协程发送一次结果；容量为 1，调用方提前离开时协程也不会阻塞。
	finished := make(chan outcome, 1)
	go func() {
		// summary、err 是后台执行结果，失败与中断已由 RunAccountTask 记录日志。
		summary, err := c.RunAccountTask(runCtx, accountID, taskType)
		group.finish(key, summary, err)
		finished <- outcome{summary: summary, err: err}
	}()
	// timer 限制调用方的等待时间，返回前停止。
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case result := <-finished: // result 是等待时间内完成的最终结果。
		return result.summary, result.err
	case <-ctx.Done():
		return AccountTaskSummary{TaskType: taskType, InProgress: true}, ctx.Err()
	case <-timer.C:
		return AccountTaskSummary{TaskType: taskType, InProgress: true, Message: "任务已转入后台执行，关闭页面不影响"}, nil
	}
}
