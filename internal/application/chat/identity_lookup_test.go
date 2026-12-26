package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

// fakeIdentityRepository 是带并发保护的内存会话资料仓储。
type fakeIdentityRepository struct {
	// fakeRepository 提供其余聊天仓储能力。
	fakeRepository
	// mu 保护 rows、reuse 和 updates。
	mu sync.Mutex
	// rows 按会话标识保存资料；不存在时返回缺少资料的会话。
	rows map[string]Session
	// reuse 是下一次复用返回的会话，返回后清空。
	reuse []Session
	// updates 是资料写入次数。
	updates int
	// identityUpdateErr 是资料写入错误。
	identityUpdateErr error
}

// AccountSession 返回预设会话，未预设时返回缺少昵称和头像的会话。
func (r *fakeIdentityRepository) AccountSession(_ context.Context, accountID, chatID string) (Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// row、exists 是预设会话及其是否存在。
	if row, exists := r.rows[chatID]; exists {
		return row, nil
	}
	return Session{AccountID: accountID, ChatID: chatID, PeerUserID: "peer"}, nil
}

// ReuseSiblingIdentities 返回一次预设的复用结果。
func (r *fakeIdentityRepository) ReuseSiblingIdentities(context.Context, string) ([]Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// reused 是本次返回的会话。
	reused := r.reuse
	r.reuse = nil
	return reused, nil
}

// UpdateSessionIdentity 保存资料，使后续读取视为已补全。
func (r *fakeIdentityRepository) UpdateSessionIdentity(_ context.Context, accountID, chatID, _, name, avatar string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updates++
	if r.identityUpdateErr != nil {
		return r.identityUpdateErr
	}
	if r.rows == nil {
		r.rows = map[string]Session{}
	}
	r.rows[chatID] = Session{AccountID: accountID, ChatID: chatID, PeerUserID: "peer", PeerName: name, PeerAvatar: avatar}
	return nil
}

// recordingResolver 记录平台查询顺序和同时进行的最大数量。
type recordingResolver struct {
	// mu 保护以下字段。
	mu sync.Mutex
	// chats 是按顺序查询的会话。
	chats []string
	// active、peak 是当前与最大并发查询数。
	active, peak int
	// identity、err 是预设结果。
	identity Identity
	// err 是预设错误。
	err error
	// gate 非空时每次查询等待其可读或上下文结束。
	gate chan struct{}
}

// Resolve 记录一次查询并返回预设结果。
func (r *recordingResolver) Resolve(ctx context.Context, _, chatID string) (Identity, error) {
	r.mu.Lock()
	r.chats = append(r.chats, chatID)
	r.active++
	r.peak = max(r.peak, r.active)
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.active--
		r.mu.Unlock()
	}()
	if r.gate != nil {
		select {
		case <-r.gate:
		case <-ctx.Done():
			return Identity{}, ctx.Err()
		}
	}
	return r.identity, r.err
}

// seen 返回已查询会话的副本。
func (r *recordingResolver) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.chats)
}

// fakeHold 是可控的账号阻断。
type fakeHold struct {
	// mu 保护 paused。
	mu sync.Mutex
	// paused 表示账号已阻断。
	paused bool
}

// Paused 返回当前阻断状态。
func (h *fakeHold) Paused(context.Context, string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.paused
}

// Baseline 返回固定摘要，本包测试不关心其内容。
func (h *fakeHold) Baseline(context.Context, string) string { return "v1" }

// Note 把 errRisk 视为账号级阻断。
func (h *fakeHold) Note(_ context.Context, _, _ string, err error) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.paused = errors.Is(err, errRisk)
	return h.paused
}

// errRisk 模拟平台风控错误。
var errRisk = errors.New("RGV587_ERROR")

// complete 是资料齐全的平台结果。
var complete = Identity{PeerName: "昵称", PeerAvatar: "头像"}

// newLookupService 创建不延后执行的已启动服务，测试结束时要求后台协程全部退出。
func newLookupService(t *testing.T, repository Repository, resolver IdentityResolver, runtime IdentityRuntime) *Service {
	t.Helper()
	// service 是被测服务。
	service := WithIdentityRuntime(NewWithIdentity(repository, resolver), runtime)
	service.identities.messageDelay, service.identities.pageDelay = 0, 0
	// err 保存启动错误。
	if err := service.StartIdentityLookups(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// ctx、cancel 限制等待退出的时长。
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// waitErr 保存等待退出的错误。
		if waitErr := service.WaitIdentityLookups(ctx); waitErr != nil {
			t.Errorf("后台协程未退出: %v", waitErr)
		}
	})
	return service
}

// eventually 在两秒内等待条件成立。
func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	// deadline 是最晚等待时间。
	deadline := time.Now().Add(2 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("等待超时: %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// idle 判断账号队列是否已处理完并退出协程。
func idle(service *Service) bool {
	service.identities.mu.Lock()
	defer service.identities.mu.Unlock()
	return len(service.identities.queues) == 0
}

// missingSessions 构造指定数量缺少资料的会话。
func missingSessions(count int) []Session {
	// sessions 是构造结果。
	sessions := make([]Session, count)
	// index 是会话序号。
	for index := range sessions {
		sessions[index] = Session{AccountID: "a", ChatID: fmt.Sprintf("c%02d", index), PeerUserID: "peer"}
	}
	return sessions
}

// TestRefreshQueuesLimitedLookupsInBackground 验证列表刷新立即返回、单次最多五个、同账号不并发、推送结果且只标记后台节流。
func TestRefreshQueuesLimitedLookupsInBackground(t *testing.T) {
	// resolver 在放行前阻塞，证明调用方没有等待。
	resolver := &recordingResolver{identity: complete, gate: make(chan struct{})}
	// mu 保护 published；published、marked 是推送的会话和后台标记次数。
	var mu sync.Mutex
	// published、marked 是推送的会话和后台标记次数。
	published, marked := []Session{}, 0
	// service 是被测服务。
	service := newLookupService(t, &fakeIdentityRepository{}, resolver, IdentityRuntime{
		Publish: func(_ context.Context, session Session) {
			mu.Lock()
			published = append(published, session)
			mu.Unlock()
		},
		Background: func(ctx context.Context) context.Context { mu.Lock(); marked++; mu.Unlock(); return ctx },
	})
	// sessions 含一个资料齐全的会话、一个官方会话和九个缺少资料的会话。
	sessions := append([]Session{{AccountID: "a", ChatID: "done", PeerUserID: "peer", PeerName: "甲", PeerAvatar: "头像"}, {AccountID: "a", ChatID: "official", PeerUserID: "1400"}}, missingSessions(9)...)
	service.RequestSessionIdentities("a", sessions)
	service.RequestSessionIdentities("", sessions)
	close(resolver.gate)
	eventually(t, "队列处理完", func() bool { return idle(service) })
	// seen 是已查询会话。
	if seen := resolver.seen(); !slices.Equal(seen, []string{"c00", "c01", "c02", "c03", "c04"}) || resolver.peak != 1 {
		t.Fatalf("seen=%v peak=%d", seen, resolver.peak)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(published) != 5 || published[0].PeerName != "昵称" || marked != 5 {
		t.Fatalf("published=%+v marked=%d", published, marked)
	}
}

// TestQueueKeepsPriorityAndBounds 验证新消息优先、重复会话合并、队列满时挤掉低优先级且不超过上限。
func TestQueueKeepsPriorityAndBounds(t *testing.T) {
	// resolver 逐次放行。
	resolver := &recordingResolver{identity: complete, gate: make(chan struct{})}
	// service 是被测服务。
	service := newLookupService(t, &fakeIdentityRepository{}, resolver, IdentityRuntime{})
	// sessions 是缺少资料的会话。
	sessions := missingSessions(40)
	service.RequestSessionIdentities("a", sessions[:1])
	eventually(t, "首个查询开始", func() bool { return len(resolver.seen()) == 1 })
	// start 每次取五个会话，直到超过队列上限。
	for start := 1; start < 31; start += 5 {
		service.RequestSessionIdentities("a", sessions[start:start+5])
	}
	service.RequestSessionIdentity(sessions[39])
	service.RequestSessionIdentity(sessions[39])
	service.RequestSessionIdentity(sessions[2])
	service.identities.mu.Lock()
	// size 是排队数量。
	size := len(service.identities.queues["a"].items)
	service.identities.mu.Unlock()
	if size != maxIdentityQueue {
		t.Fatalf("size=%d", size)
	}
	close(resolver.gate)
	eventually(t, "队列处理完", func() bool { return idle(service) })
	// seen 是查询顺序。
	seen := resolver.seen()
	if len(seen) != maxIdentityQueue+1 || !slices.Contains(seen[1:3], "c39") || !slices.Contains(seen[1:3], "c02") {
		t.Fatalf("优先级或去重错误: %v", seen)
	}
}

// TestRiskStopsAccountQueue 验证风控立即放弃其余会话，阻断期间不再请求平台。
func TestRiskStopsAccountQueue(t *testing.T) {
	// resolver 每次返回风控错误；hold 记录阻断。
	resolver, hold := &recordingResolver{err: errRisk}, &fakeHold{}
	// service 是被测服务。
	service := newLookupService(t, &fakeIdentityRepository{}, resolver, IdentityRuntime{Hold: hold})
	service.RequestSessionIdentities("a", missingSessions(5))
	eventually(t, "队列清空", func() bool { return idle(service) })
	if len(resolver.seen()) != 1 {
		t.Fatalf("风控后仍继续查询: %v", resolver.seen())
	}
	// err 保存阻断期间的主动查询错误。
	if _, err := service.ResolvePeerIdentity(context.Background(), "a", "other"); !errors.Is(err, ErrIdentityPaused) || len(resolver.seen()) != 1 {
		t.Fatalf("阻断期间 err=%v seen=%v", err, resolver.seen())
	}
}

// TestFailureCoolsDownSession 验证失败、资料不全和写入失败都会进入静默期，到期后恢复。
func TestFailureCoolsDownSession(t *testing.T) {
	// testCase 是一种没有得到完整资料的情况。
	for name, testCase := range map[string]struct {
		// identity、err 是平台结果。
		identity Identity
		// err 是平台错误；updateErr 是本地写入错误。
		err, updateErr error
	}{
		"平台错误":  {err: errors.New("network")},
		"资料不全":  {identity: Identity{PeerName: "只有昵称"}},
		"写入失败":  {identity: complete, updateErr: errors.New("db")},
		"资料全为空": {},
	} {
		t.Run(name, func(t *testing.T) {
			// resolver 返回预设结果。
			resolver := &recordingResolver{identity: testCase.identity, err: testCase.err}
			// service 是被测服务。
			service := newLookupService(t, &fakeIdentityRepository{identityUpdateErr: testCase.updateErr}, resolver, IdentityRuntime{})
			// session、err 是首次查询结果。
			session, err := service.ResolvePeerIdentity(context.Background(), " a ", "c")
			if !errors.Is(err, testCase.err) || session.PeerName != testCase.identity.PeerName {
				t.Fatalf("session=%+v err=%v", session, err)
			}
			_, _ = service.ResolvePeerIdentity(context.Background(), "a", "c")
			service.RequestSessionIdentities("a", []Session{{AccountID: "a", ChatID: "c", PeerUserID: "peer"}})
			service.RequestSessionIdentity(Session{AccountID: "a", ChatID: "c", PeerUserID: "peer"})
			if len(resolver.seen()) != 1 {
				t.Fatalf("静默期内重复查询: %v", resolver.seen())
			}
			service.identities.mu.Lock()
			service.identities.failures[identityKey{"a", "c"}] = time.Now().Add(-identityFailureCooldown)
			service.identities.mu.Unlock()
			_, _ = service.ResolvePeerIdentity(context.Background(), "a", "c")
			if len(resolver.seen()) != 2 {
				t.Fatalf("静默期结束后应恢复: %v", resolver.seen())
			}
		})
	}
}

// TestLocalIdentityAvoidsPlatform 验证资料齐全或可从同一对方的其他会话复用时不请求平台，并推送被复用的会话。
func TestLocalIdentityAvoidsPlatform(t *testing.T) {
	// resolver 不应被调用。
	resolver := &recordingResolver{}
	// reused 是由其他会话补齐的两个会话。
	reused := []Session{{AccountID: "a", ChatID: "c", PeerUserID: "peer", PeerName: "复用", PeerAvatar: "头像"}, {AccountID: "a", ChatID: "d", PeerUserID: "peer", PeerName: "复用", PeerAvatar: "头像"}}
	// published 是推送的会话标识。
	published := []string{}
	// service 是被测服务。
	service := newLookupService(t, &fakeIdentityRepository{reuse: reused, rows: map[string]Session{"done": {AccountID: "a", ChatID: "done", PeerUserID: "peer", PeerName: "甲", PeerAvatar: "头像"}}}, resolver,
		IdentityRuntime{Publish: func(_ context.Context, session Session) { published = append(published, session.ChatID) }})
	// session、err 是资料齐全会话的结果。
	if session, err := service.ResolvePeerIdentity(context.Background(), "a", "done"); err != nil || session.PeerName != "甲" || len(published) != 0 {
		t.Fatalf("session=%+v err=%v", session, err)
	}
	// session、err 是复用结果。
	if session, err := service.ResolvePeerIdentity(context.Background(), "a", "c"); err != nil || session.PeerName != "复用" {
		t.Fatalf("session=%+v err=%v", session, err)
	}
	if len(resolver.seen()) != 0 || !slices.Equal(published, []string{"c", "d"}) {
		t.Fatalf("seen=%v published=%v", resolver.seen(), published)
	}
}

// TestConcurrentLookupsShareOneRequest 验证发货与后台同时查询同一会话时只请求一次，等待方可独立超时。
func TestConcurrentLookupsShareOneRequest(t *testing.T) {
	// resolver 在放行前阻塞。
	resolver := &recordingResolver{identity: complete, gate: make(chan struct{})}
	// service 是被测服务。
	service := newLookupService(t, &fakeIdentityRepository{}, resolver, IdentityRuntime{})
	service.RequestSessionIdentity(Session{AccountID: "a", ChatID: "c", PeerUserID: "peer"})
	eventually(t, "后台查询开始", func() bool { return len(resolver.seen()) == 1 })
	// shortCtx、cancel 模拟等待方先超时。
	shortCtx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	// err 保存等待方超时错误。
	if _, err := service.ResolvePeerIdentity(shortCtx, "a", "c"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v", err)
	}
	// result 传回合并后的昵称。
	result := make(chan string, 1)
	go func() {
		// session 是与后台共享的结果。
		session, _ := service.ResolvePeerIdentity(context.Background(), "a", "c")
		result <- session.PeerName
	}()
	close(resolver.gate)
	// name 是合并查询得到的昵称。
	if name := <-result; name != "昵称" || len(resolver.seen()) != 1 {
		t.Fatalf("name=%q seen=%v", name, resolver.seen())
	}
}

// TestMessageTriggersOncePerSession 验证新消息每个会话只触发一次，记录表达到上限后不会无限增长。
func TestMessageTriggersOncePerSession(t *testing.T) {
	// resolver 每次返回空资料，使会话始终缺少昵称。
	resolver := &recordingResolver{}
	// service 是被测服务。
	service := newLookupService(t, &fakeIdentityRepository{}, resolver, IdentityRuntime{})
	// range 模拟同一会话连续三条消息。
	for range 3 {
		service.RequestIdentityForMessage("a", "c")
	}
	service.RequestIdentityForMessage("", "c")
	eventually(t, "查询完成", func() bool { return len(resolver.seen()) == 1 && idle(service) })
	service.identities.mu.Lock()
	clear(service.identities.failures)
	service.identities.mu.Unlock()
	service.RequestIdentityForMessage("a", "c")
	if !idle(service) || len(resolver.seen()) != 1 {
		t.Fatalf("同一会话再次触发: %v", resolver.seen())
	}
	// index 填满记录表。
	for index := range maxIdentityMessageTried {
		service.identities.noteMessage(identityKey{"b", fmt.Sprint(index)})
	}
	if len(service.identities.messageTried) > maxIdentityMessageTried {
		t.Fatalf("记录表超过上限: %d", len(service.identities.messageTried))
	}
}

// TestLookupLifecycleAndBoundaries 验证启动前与关闭后忽略排队、关闭会取消等待中的任务，以及空接收者和非法输入。
func TestLookupLifecycleAndBoundaries(t *testing.T) {
	// resolver 不应在启动前或关闭后被调用。
	resolver := &recordingResolver{identity: complete}
	// service 尚未启动。
	service := NewWithIdentity(&fakeIdentityRepository{}, resolver)
	// missing 是缺少资料的会话。
	missing := Session{AccountID: "a", ChatID: "c", PeerUserID: "peer"}
	service.RequestSessionIdentity(missing)
	service.RequestIdentityForMessage("a", "c")
	if !idle(service) {
		t.Fatal("启动前不应创建协程")
	}
	// ctx 是进程根上下文。
	ctx := context.Background()
	_ = service.StartIdentityLookups(ctx)
	_ = service.StartIdentityLookups(ctx)
	service.RequestIdentityForMessage("a", "c")
	if idle(service) {
		t.Fatal("延后任务应保留在队列中")
	}
	// canceled、cancel 是已取消的等待上下文。
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	// err 保存首次等待结果；协程可能已退出，因此只允许成功或取消。
	if err := service.WaitIdentityLookups(canceled); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	// err 保存重复关闭结果。
	if err := service.WaitIdentityLookups(ctx); err != nil {
		t.Fatal(err)
	}
	service.RequestSessionIdentity(missing)
	if !idle(service) || len(resolver.seen()) != 0 {
		t.Fatalf("关闭后仍在查询: %v", resolver.seen())
	}
	// empty 是空接收者；history 没有资料补全能力。
	var empty *Service
	// history 没有资料补全能力。
	history := New(historyOnlyRepository{})
	// target 逐个验证安全忽略。
	for _, target := range []*Service{empty, history} {
		target.RequestSessionIdentity(missing)
		target.RequestSessionIdentities("a", []Session{missing})
		target.RequestIdentityForMessage("a", "c")
		if target.StartIdentityLookups(ctx) != nil || target.WaitIdentityLookups(ctx) != nil {
			t.Fatal("缺少补全能力时生命周期应为空操作")
		}
	}
	// err 保存空服务查询错误。
	if _, err := empty.ResolvePeerIdentity(ctx, "a", "c"); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}
	// err 保存未装配时的查询错误。
	if _, err := history.ResolvePeerIdentity(ctx, "a", "c"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	// err 保存缺少会话标识时的错误。
	if _, err := service.ResolvePeerIdentity(ctx, "a", " "); !errors.Is(err, ErrInvalidInput) {
		t.Fatal(err)
	}
}
