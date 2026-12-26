package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

const (
	// maxIdentityLookupsPerRefresh 是一次列表刷新最多排队的联系人身份查询数；
	// 其余缺失身份留给后续刷新、打开会话或新消息逐步补全，避免一次页面操作扇出成批量平台请求。
	maxIdentityLookupsPerRefresh = 5
	// maxIdentityQueue 是单账号等待补全的会话上限；超出后丢弃，留待下次按需补全。
	maxIdentityQueue = 20
	// maxIdentityMessageTried 是新消息触发记录的条数上限，只为限制内存；达到后清空重新计。
	maxIdentityMessageTried = 5000
	// identityLookupTimeout 是单次后台查询的最长时间，包含账号级请求节拍的排队等待。
	identityLookupTimeout = 30 * time.Second
	// identityFailureCooldown 是单个会话查询失败或平台没有给全资料后的静默期，期间不再请求平台。
	identityFailureCooldown = 10 * time.Minute
	// identityMessageDelay 是新消息触发的查询等待时长：后台请求会占用账号级时隙，
	// 延后执行可避免拖慢紧随付款消息的订单详情查询和自动发货。
	identityMessageDelay = 15 * time.Second
	// identityPageDelay 是页面触发的查询等待时长：先让列表或消息响应到达页面，避免推送早于响应而被旧数据覆盖。
	identityPageDelay = time.Second
)

var (
	// ErrIdentityCoolingDown 表示该会话最近查询失败，静默期内没有请求平台。
	ErrIdentityCoolingDown = errors.New("会话资料查询处于静默期")
	// ErrIdentityPaused 表示该账号因平台风控或登录失效暂停资料查询，没有请求平台。
	ErrIdentityPaused = errors.New("账号已暂停会话资料查询")
)

// IdentityRepository 定义资料补全需要的本地持久化能力；全部方法只涉及非敏感展示字段。
type IdentityRepository interface {
	// AccountSession 按账号和会话读取摘要；会话尚未落库时返回只含账号和会话标识的摘要。
	AccountSession(ctx context.Context, accountID, chatID string) (Session, error)
	// ReuseSiblingIdentities 用同账号同一对方的其他会话补齐缺失资料，返回被更新的会话。
	ReuseSiblingIdentities(ctx context.Context, accountID string) ([]Session, error)
	// UpdateSessionIdentity 写入会话对端的展示名称和头像，空值不覆盖已有内容。
	UpdateSessionIdentity(ctx context.Context, accountID, chatID, peerUserID, peerName, peerAvatar string) error
}

// IdentityHold 管理账号级平台阻断；凭证读取和平台错误分类由适配器完成。
type IdentityHold interface {
	// Paused 判断账号是否仍应停止资料查询。
	Paused(ctx context.Context, accountID string) bool
	// Baseline 返回查询开始前的凭证摘要，供 Note 识别查询期间完成的登录、续期或安全验证；读取失败返回空串。
	Baseline(ctx context.Context, accountID string) string
	// Note 登记查询返回的平台错误，baseline 是查询开始前的凭证摘要；属于账号级阻断时返回 true，调用方必须放弃该账号的其余查询。
	Note(ctx context.Context, accountID, baseline string, err error) bool
}

// IdentityRuntime 是资料补全的可选运行期能力，构造期固定。
type IdentityRuntime struct {
	// Publish 在会话资料变化后通知在线页面；为空时不推送。
	Publish func(ctx context.Context, session Session)
	// Hold 是账号级平台阻断；为空时不做账号级阻断。
	Hold IdentityHold
	// Background 把上下文标记为后台批量请求，使其采用更长的账号级间隔；为空时不标记。
	Background func(ctx context.Context) context.Context
}

// identityKey 是会话的复合标识。
type identityKey struct {
	// accountID 是账号标识。
	accountID string
	// chatID 是会话标识。
	chatID string
}

// identityItem 是等待后台补全的一个会话。
type identityItem struct {
	// chatID 是会话标识。
	chatID string
	// notBefore 是最早执行时间。
	notBefore time.Time
	// priority 表示来自新消息或用户打开会话，优先于列表刷新。
	priority bool
	// foreground 表示用户正在查看该会话，使用普通而非后台请求间隔。
	foreground bool
}

// identityQueue 是单账号的待补全队列；wake 容量为一，只用于提醒等待中的协程重新选择任务。
type identityQueue struct {
	// items 是待补全会话，由 identityLookup.mu 保护。
	items []identityItem
	// wake 通知协程队列有变化。
	wake chan struct{}
}

// identityCall 是一次进行中的资料查询，供并发调用方共享结果；done 关闭后其余字段只读。
type identityCall struct {
	// done 在查询结束后关闭。
	done chan struct{}
	// session 是查询结束时的会话摘要。
	session Session
	// err 是查询错误。
	err error
}

// identityLookup 按需补全会话昵称和头像。
//
// 所有者与生命周期：由聊天应用服务持有，start 注入根 Context，wait 取消并等待全部协程退出。
// 每个账号最多一个后台协程，队列清空即退出；start 之前和 wait 之后的排队请求直接忽略。
// 并发契约：mu 保护下方全部可变字段，持锁期间不访问数据库或平台。
type identityLookup struct {
	// resolver 查询平台会话资料。
	resolver IdentityResolver
	// repository 读写本地会话资料。
	repository IdentityRepository
	// runtime 是推送、阻断和请求间隔能力，启动前固定。
	runtime IdentityRuntime
	// messageDelay 是新消息触发的延后时长，仅测试会缩短。
	messageDelay time.Duration
	// pageDelay 是页面触发的延后时长，仅测试会缩短。
	pageDelay time.Duration

	// mu 保护以下字段。
	mu sync.Mutex
	// ctx 是后台协程的上下文；为空表示尚未启动。
	ctx context.Context
	// cancel 取消后台协程。
	cancel context.CancelFunc
	// closed 表示已进入关闭阶段。
	closed bool
	// wg 跟踪后台协程；仅在持锁且未关闭时增加计数。
	wg sync.WaitGroup
	// queues 保存正在运行协程的账号队列。
	queues map[string]*identityQueue
	// calls 保存进行中的查询。
	calls map[identityKey]*identityCall
	// failures 保存会话最近一次查询未得到完整资料的时间。
	failures map[identityKey]time.Time
	// messageTried 记录已由新消息触发过的会话，保证每个会话最多触发一次。
	messageTried map[identityKey]struct{}
}

// newIdentityLookup 创建资料补全器；平台端口或本地仓储缺失时返回 nil，nil 接收者的所有方法均安全。
func newIdentityLookup(repository Repository, resolver IdentityResolver) *identityLookup {
	// store、supported 是仓储及其是否支持资料补全。
	store, supported := repository.(IdentityRepository)
	if resolver == nil || !supported {
		return nil
	}
	return &identityLookup{resolver: resolver, repository: store, messageDelay: identityMessageDelay, pageDelay: identityPageDelay,
		queues: map[string]*identityQueue{}, calls: map[identityKey]*identityCall{},
		failures: map[identityKey]time.Time{}, messageTried: map[identityKey]struct{}{}}
}

// identityMissing 判断会话是否缺少昵称或头像；官方会话和没有对方标识的会话不需要补全。
func identityMissing(session Session) bool {
	// peer 是去除协议后缀的对方标识。
	peer := strings.TrimSuffix(strings.TrimSpace(session.PeerUserID), "@goofish")
	return peer != "" && peer != "0" && peer != "1400" && identityIncomplete(session)
}

// identityIncomplete 判断会话是否缺少昵称或头像，不要求已知对方标识；用于调用方已确认该会话需要资料的场景。
func identityIncomplete(session Session) bool {
	return strings.TrimSpace(session.PeerName) == "" || strings.TrimSpace(session.PeerAvatar) == ""
}

// start 注入后台协程使用的根 Context；重复调用或关闭后调用不生效。
func (l *identityLookup) start(ctx context.Context) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx != nil || l.closed {
		return
	}
	l.ctx, l.cancel = context.WithCancel(ctx)
}

// wait 停止接收新任务、取消在途查询并等待协程退出；ctx 到期时返回其错误，可重复调用。
func (l *identityLookup) wait(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	l.closed = true
	if l.cancel != nil {
		l.cancel()
	}
	l.mu.Unlock()
	// done 在全部后台协程结束后关闭。
	done := make(chan struct{})
	go func() {
		l.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// enqueue 把会话加入账号队列并按需启动协程；已排队的会话只会提前执行，不会重复。
func (l *identityLookup) enqueue(accountID string, item identityItem) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx == nil || l.closed || l.ctx.Err() != nil || l.coolingLocked(identityKey{accountID, item.chatID}) {
		return
	}
	// queue、running 是账号队列及其协程是否存在。
	queue, running := l.queues[accountID]
	if !running {
		queue = &identityQueue{wake: make(chan struct{}, 1)}
		l.queues[accountID] = queue
		l.wg.Add(1)
		go l.run(l.ctx, accountID, queue)
	}
	// index 查找已排队的同一会话。
	for index := range queue.items {
		if queue.items[index].chatID != item.chatID {
			continue
		}
		// existing 是可原地提升优先级的排队项。
		existing := &queue.items[index]
		existing.priority = existing.priority || item.priority
		existing.foreground = existing.foreground || item.foreground
		if item.notBefore.Before(existing.notBefore) {
			existing.notBefore = item.notBefore
		}
		queue.signal()
		return
	}
	if len(queue.items) >= maxIdentityQueue && !queue.evictLocked(item.priority) {
		return
	}
	queue.items = append(queue.items, item)
	queue.signal()
}

// signal 非阻塞地提醒协程重新选择任务。
func (q *identityQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// evictLocked 为高优先级会话移除最后一个低优先级会话；没有可移除项时返回 false。调用方必须持有补全器的 mu。
func (q *identityQueue) evictLocked(priority bool) bool {
	if !priority {
		return false
	}
	// index 从队尾查找低优先级会话。
	for index := len(q.items) - 1; index >= 0; index-- {
		if !q.items[index].priority {
			q.items = append(q.items[:index], q.items[index+1:]...)
			return true
		}
	}
	return false
}

// takeLocked 取出一个到期会话，高优先级在前；没有到期项时返回距最近一项的等待时长。调用方必须持有补全器的 mu。
func (q *identityQueue) takeLocked(now time.Time) (identityItem, time.Duration, bool) {
	// chosen 是选中下标；delay 是最近一项的剩余等待时长。
	chosen, delay := -1, time.Duration(0)
	// index、item 遍历排队项。
	for index, item := range q.items {
		// remaining 是该项距最早执行时间的时长。
		if remaining := item.notBefore.Sub(now); remaining > 0 {
			if delay == 0 || remaining < delay {
				delay = remaining
			}
			continue
		}
		if chosen < 0 || item.priority && !q.items[chosen].priority {
			chosen = index
		}
	}
	if chosen < 0 {
		return identityItem{}, delay, false
	}
	// item 是选中的排队项。
	item := q.items[chosen]
	q.items = append(q.items[:chosen], q.items[chosen+1:]...)
	return item, 0, true
}

// run 逐个处理账号队列，清空或取消后退出；同一账号只有一个 run，因此后台查询不会并发。
func (l *identityLookup) run(ctx context.Context, accountID string, queue *identityQueue) {
	defer l.wg.Done()
	for {
		l.mu.Lock()
		if ctx.Err() != nil || len(queue.items) == 0 {
			delete(l.queues, accountID)
			l.mu.Unlock()
			return
		}
		// item、delay、ready 是选中的会话、需要等待的时长及是否已有到期项。
		item, delay, ready := queue.takeLocked(time.Now())
		l.mu.Unlock()
		if ready {
			l.process(ctx, accountID, item)
			continue
		}
		// timer 等待最近一项到期。
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-queue.wake:
		case <-ctx.Done():
		}
		timer.Stop()
	}
}

// process 处理一个排队会话；错误已在 resolve 内登记，后台没有调用方需要接收。
func (l *identityLookup) process(ctx context.Context, accountID string, item identityItem) {
	if !item.foreground && l.runtime.Background != nil {
		ctx = l.runtime.Background(ctx)
	}
	// lookupCtx、cancel 限制单次查询时长。
	lookupCtx, cancel := context.WithTimeout(ctx, identityLookupTimeout)
	defer cancel()
	_, _ = l.resolve(lookupCtx, accountID, item.chatID)
}

// coolingLocked 判断会话是否仍在静默期，过期记录顺带删除。调用方必须持有 mu。
func (l *identityLookup) coolingLocked(key identityKey) bool {
	// failedAt、failed 是最近一次未得到完整资料的时间及其是否存在。
	failedAt, failed := l.failures[key]
	if failed && time.Since(failedAt) >= identityFailureCooldown {
		delete(l.failures, key)
		return false
	}
	return failed
}

// resolve 返回会话资料，缺失时最多请求平台一次；同一会话的并发调用共享同一次查询。
// 失败时仍返回已读到的本地会话，供调用方使用其中的部分资料。
func (l *identityLookup) resolve(ctx context.Context, accountID, chatID string) (Session, error) {
	if l == nil {
		return Session{}, ErrUnavailable
	}
	// key 是会话的复合标识。
	key := identityKey{accountID, chatID}
	l.mu.Lock()
	// inflight、joined 是进行中的同一会话查询及其是否存在。
	if inflight, joined := l.calls[key]; joined {
		l.mu.Unlock()
		select {
		case <-inflight.done:
			return inflight.session, inflight.err
		case <-ctx.Done():
			return Session{}, ctx.Err()
		}
	}
	// call 是本次查询；cooling 表示不得请求平台，但仍允许使用本地资料。
	call, cooling := &identityCall{done: make(chan struct{})}, l.coolingLocked(key)
	l.calls[key] = call
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.calls, key)
		l.mu.Unlock()
		close(call.done)
	}()
	call.session, call.err = l.lookup(ctx, key, cooling)
	return call.session, call.err
}

// lookup 依次使用本地资料、同一对方的其他会话和平台查询；仅由 resolve 在登记 call 后调用。
func (l *identityLookup) lookup(ctx context.Context, key identityKey, cooling bool) (Session, error) {
	// session、err 是当前本地会话及读取错误。
	session, err := l.repository.AccountSession(ctx, key.accountID, key.chatID)
	// 买家没聊天直接付款时会话可能尚未落库、没有对方标识，仍需查询；官方和占位会话不查询。
	if err != nil || !identityMissing(session) && (session.PeerUserID != "" || !identityIncomplete(session)) {
		return session, err
	}
	// reused、reuseErr 是用其他会话补齐的会话；失败不影响后续平台查询。
	if reused, reuseErr := l.repository.ReuseSiblingIdentities(ctx, key.accountID); reuseErr == nil {
		// updated 是一个已补齐的会话。
		for _, updated := range reused {
			l.publish(ctx, updated)
			if updated.ChatID == key.chatID {
				session = updated
			}
		}
	}
	if !identityIncomplete(session) {
		return session, nil
	}
	if cooling {
		return session, ErrIdentityCoolingDown
	}
	if l.runtime.Hold != nil && l.runtime.Hold.Paused(ctx, key.accountID) {
		l.dropQueue(key.accountID)
		return session, ErrIdentityPaused
	}
	// baseline 是查询开始前的凭证摘要，用于识别查询期间完成的登录、续期或安全验证。
	baseline := ""
	if l.runtime.Hold != nil {
		baseline = l.runtime.Hold.Baseline(ctx, key.accountID)
	}
	// identity、resolveErr 是平台返回的展示资料及查询错误。
	identity, resolveErr := l.resolver.Resolve(ctx, key.accountID, key.chatID)
	if resolveErr != nil {
		l.markFailure(key)
		// 查询可能因自身超时失败，登记阻断不能受其影响。
		if l.runtime.Hold != nil && l.runtime.Hold.Note(context.WithoutCancel(ctx), key.accountID, baseline, resolveErr) {
			l.dropQueue(key.accountID)
		}
		return session, resolveErr
	}
	// name 是平台返回的对方昵称。
	if name := strings.TrimSpace(identity.PeerName); name != "" {
		session.PeerName = name
	}
	// avatar 是平台返回的对方头像地址。
	if avatar := strings.TrimSpace(identity.PeerAvatar); avatar != "" {
		session.PeerAvatar = avatar
	}
	if identityIncomplete(session) {
		l.markFailure(key)
	}
	// updateErr 保存资料写入错误；写入失败时本次结果仍可使用，但进入静默期避免每次都重新请求平台。
	if updateErr := l.repository.UpdateSessionIdentity(ctx, key.accountID, key.chatID, "", session.PeerName, session.PeerAvatar); updateErr != nil {
		l.markFailure(key)
		return session, nil
	}
	l.publish(ctx, session)
	return session, nil
}

// publish 通知在线页面会话资料已更新。
func (l *identityLookup) publish(ctx context.Context, session Session) {
	if l.runtime.Publish != nil {
		l.runtime.Publish(ctx, session)
	}
}

// dropQueue 放弃账号其余排队会话；协程随后因队列为空退出。
func (l *identityLookup) dropQueue(accountID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// queue、exists 是账号队列及其是否存在。
	if queue, exists := l.queues[accountID]; exists {
		queue.items = nil
	}
}

// markFailure 让会话进入静默期，并清理已过期记录以限制内存。
func (l *identityLookup) markFailure(key identityKey) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// other 遍历已有记录，过期项由 coolingLocked 删除。
	for other := range l.failures {
		_ = l.coolingLocked(other)
	}
	l.failures[key] = time.Now()
}

// noteMessage 登记会话已由新消息触发；返回 false 表示此前触发过。
func (l *identityLookup) noteMessage(key identityKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx == nil || l.closed {
		return false
	}
	// tried 表示该会话是否已触发过。
	if _, tried := l.messageTried[key]; tried {
		return false
	}
	if len(l.messageTried) >= maxIdentityMessageTried {
		clear(l.messageTried)
	}
	l.messageTried[key] = struct{}{}
	return true
}

// WithIdentityRuntime 固定资料补全的推送、阻断和请求间隔能力；必须在 StartIdentityLookups 之前调用。
func WithIdentityRuntime(service *Service, runtime IdentityRuntime) *Service {
	if service != nil && service.identities != nil {
		service.identities.runtime = runtime
	}
	return service
}

// StartIdentityLookups 允许后台补全会话资料；ctx 是进程根 Context。
func (s *Service) StartIdentityLookups(ctx context.Context) error {
	if s != nil {
		s.identities.start(ctx)
	}
	return nil
}

// WaitIdentityLookups 停止后台补全并等待其协程退出。
func (s *Service) WaitIdentityLookups(ctx context.Context) error {
	if s == nil {
		return nil
	}
	return s.identities.wait(ctx)
}

// ResolvePeerIdentity 立即返回会话资料，缺失时最多请求平台一次并与后台同一会话的查询合并。
// 供自动发货等确实需要昵称的用例使用；调用方用 ctx 限制等待时长。
func (s *Service) ResolvePeerIdentity(ctx context.Context, accountID, chatID string) (Session, error) {
	accountID, chatID = strings.TrimSpace(accountID), strings.TrimSpace(chatID)
	if s == nil || accountID == "" || chatID == "" {
		return Session{}, ErrInvalidInput
	}
	return s.identities.resolve(ctx, accountID, chatID)
}

// RequestSessionIdentity 在用户打开会话时请求补全资料，立即返回；资料齐全时不做任何事。
func (s *Service) RequestSessionIdentity(session Session) {
	if s == nil || s.identities == nil || session.AccountID == "" || session.ChatID == "" || !identityMissing(session) {
		return
	}
	s.identities.enqueue(session.AccountID, identityItem{chatID: session.ChatID, notBefore: time.Now().Add(s.identities.pageDelay), priority: true, foreground: true})
}

// RequestSessionIdentities 在列表刷新时为缺少资料的会话排队，立即返回；单次最多 maxIdentityLookupsPerRefresh 个。
func (s *Service) RequestSessionIdentities(accountID string, sessions []Session) {
	if s == nil || s.identities == nil || strings.TrimSpace(accountID) == "" {
		return
	}
	// queued 是本次已排队数量。
	queued := 0
	// session 是当前检查的会话。
	for _, session := range sessions {
		if queued >= maxIdentityLookupsPerRefresh {
			return
		}
		if session.ChatID == "" || !identityMissing(session) || s.identities.cooling(identityKey{accountID, session.ChatID}) {
			continue
		}
		s.identities.enqueue(accountID, identityItem{chatID: session.ChatID, notBefore: time.Now().Add(s.identities.pageDelay)})
		queued++
	}
}

// RequestIdentityForMessage 在收到对方新消息后请求补全资料，每个会话在进程内最多触发一次；资料是否齐全由后台判断。
func (s *Service) RequestIdentityForMessage(accountID, chatID string) {
	if s == nil || s.identities == nil || accountID == "" || chatID == "" || !s.identities.noteMessage(identityKey{accountID, chatID}) {
		return
	}
	s.identities.enqueue(accountID, identityItem{chatID: chatID, notBefore: time.Now().Add(s.identities.messageDelay), priority: true})
}

// cooling 判断会话是否仍在静默期。
func (l *identityLookup) cooling(key identityKey) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.coolingLocked(key)
}
