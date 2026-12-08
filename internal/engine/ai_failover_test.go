// ai_failover_test.go 覆盖主模型故障切换状态机、错误分类与备用模型全链路切换/回切。
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sashabaranov/go-openai"
)

// fakeAIFailoverNotifierCall 记录单次故障切换通知的参数快照。
type fakeAIFailoverNotifierCall struct {
	triggerType    string
	accountID      string
	action         string
	reason         string
	idempotencyKey string
}

// fakeAIFailoverNotifier 是故障切换告警单测使用的内存通知桩。
type fakeAIFailoverNotifier struct {
	mu    sync.Mutex
	calls []fakeAIFailoverNotifierCall
}

// NotifyManualIntervention 记录一次切换或回切告警调用。
func (f *fakeAIFailoverNotifier) NotifyManualIntervention(_ context.Context, triggerType, accountID, _, _, _, action, reason, _, idempotencyKey string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fakeAIFailoverNotifierCall{
		triggerType:    triggerType,
		accountID:      accountID,
		action:         action,
		reason:         reason,
		idempotencyKey: idempotencyKey,
	})
}

// count 统计指定 triggerType 的告警触发次数。
func (f *fakeAIFailoverNotifier) count(triggerType string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	// n 累计命中指定事件类别的告警条数。
	n := 0
	// call 是已记录的通知调用样本。
	for _, call := range f.calls {
		if call.triggerType == triggerType {
			n++
		}
	}
	return n
}

// TestAIFailoverStateMachine 覆盖计数切换、探测间隔与回切的纯状态机行为。
func TestAIFailoverStateMachine(t *testing.T) {
	// primary 是测试用主端点三元组。
	primary := aiEndpoint{APIKey: "k1", BaseURL: "http://primary", Model: "m1"}
	// backup 是测试用备用端点三元组。
	backup := aiEndpoint{APIKey: "k2", BaseURL: "http://backup", Model: "m2"}
	// f 是被测状态机。
	var f aiFailoverState
	// now 是测试统一使用的基准时刻。
	now := time.Now()

	// 正常模式走主模型。
	if // ep、probe 分别为本次选中端点与回切探测标记。
	ep, probe := f.selectEndpoint(primary, backup, now); ep != primary || probe {
		t.Fatalf("正常模式应选主模型: %+v probe=%v", ep, probe)
	}
	// 两次失败未达阈值不切换。
	if f.recordPrimaryFailure(backup, now) {
		t.Fatal("第 1 次失败不应切换")
	}
	if f.recordPrimaryFailure(backup, now) {
		t.Fatal("第 2 次失败不应切换")
	}
	if // ep 是阈值前仍选中的主模型端点。
	ep, _ := f.selectEndpoint(primary, backup, now); ep != primary {
		t.Fatal("阈值前仍应走主模型")
	}
	// 第三次失败切换到备用。
	if !f.recordPrimaryFailure(backup, now) {
		t.Fatal("第 3 次失败应切换备用")
	}
	// 切换后 30 分钟内继续走备用。
	if // ep、probe 分别为冷却期间选中端点与探测标记。
	ep, probe := f.selectEndpoint(primary, backup, now.Add(10*time.Minute)); ep != backup || probe {
		t.Fatalf("间隔内应走备用: %+v probe=%v", ep, probe)
	}
	// 满 30 分钟后下一次请求变为主模型探测。
	if // ep、probe 分别为间隔期满后选中端点与探测标记。
	ep, probe := f.selectEndpoint(primary, backup, now.Add(31*time.Minute)); ep != primary || !probe {
		t.Fatalf("间隔期满应探测主模型: %+v probe=%v", ep, probe)
	}
	// 探测失败不退出备用模式，且需再等一个完整间隔。
	if f.recordPrimaryFailure(backup, now.Add(31*time.Minute)) {
		t.Fatal("备用模式下的探测失败不应再次触发切换告警")
	}
	if // ep、probe 分别为探测失败后继续保持的备用端点与探测标记。
	ep, probe := f.selectEndpoint(primary, backup, now.Add(45*time.Minute)); ep != backup || probe {
		t.Fatalf("探测失败后应回到备用并重新计时: %+v probe=%v", ep, probe)
	}
	// 下一个间隔的探测成功后退出备用模式。
	if _, probe := f.selectEndpoint(primary, backup, now.Add(62*time.Minute)); !probe {
		t.Fatal("第二间隔应再次探测主模型")
	}
	if !f.recordPrimarySuccess(true) {
		t.Fatal("探测成功应回切")
	}
	if // ep、probe 分别为回切后恢复的主模型端点与探测标记。
	ep, probe := f.selectEndpoint(primary, backup, now.Add(63*time.Minute)); ep != primary || probe {
		t.Fatalf("回切后应恢复正常主模型模式: %+v probe=%v", ep, probe)
	}
}

// TestAIFailoverNoBackupUnchanged 未配置备用三元组时失败计数不产生任何切换。
func TestAIFailoverNoBackupUnchanged(t *testing.T) {
	// primary 是唯一可用端点；backup 保持零值。
	primary := aiEndpoint{APIKey: "k1", BaseURL: "http://primary", Model: "m1"}
	// f 是未配置备用端点时的状态机实例。
	var f aiFailoverState
	// now 是固定测试基准时间。
	now := time.Now()
	for // i 模拟多次连续主模型请求失败轮次。
	i := 0; i < 6; i++ {
		if f.recordPrimaryFailure(aiEndpoint{}, now) {
			t.Fatalf("未配置备用时第 %d 次失败不应切换", i+1)
		}
	}
	if // ep、probe 分别为无备用端点时选中结果与探测标记。
	ep, probe := f.selectEndpoint(primary, aiEndpoint{}, now); ep != primary || probe {
		t.Fatalf("未配置备用应始终走主模型: %+v probe=%v", ep, probe)
	}
}

// TestFailoverCountableError 验证错误分类：网络/超时与 5xx 计入，429/4xx/取消不计。
func TestFailoverCountableError(t *testing.T) {
	// cases 保存各类型调用错误的预期分类结果。
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil 不计", nil, false},
		{"主动取消不计", context.Canceled, false},
		{"网络错误计入", errors.New("connection refused"), true},
		{"超时计入", context.DeadlineExceeded, true},
		{"HTTP 500 计入", &openai.APIError{HTTPStatusCode: 500}, true},
		{"HTTP 503 计入", &openai.RequestError{HTTPStatusCode: 503}, true},
		{"HTTP 429 不计", &openai.APIError{HTTPStatusCode: 429}, false},
		{"HTTP 401 不计", &openai.RequestError{HTTPStatusCode: 401}, false},
	}
	// c 是当前验证的错误分类样本。
	for _, c := range cases {
		if // got 是实际计算的可计入标记。
		got := failoverCountableError(c.err); got != c.want {
			t.Errorf("%s: failoverCountableError=%v want %v", c.name, got, c.want)
		}
	}
}

// countingCompletionServer 返回可切换状态码的 chat completion mock，并统计各 URL 命中次数。
func countingCompletionServer(t *testing.T, status func(hit int) int, content string) (*httptest.Server, func() int) {
	t.Helper()
	// mu 保护 hits 计数；hits 保存服务收到的请求数。
	var mu sync.Mutex
	// hits 记录 mock 服务端累计命中的请求次数。
	hits := 0
	// srv 是本地模拟模型 HTTP 服务。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		// current 保存当前请求序号对应的预设 HTTP 状态码。
		current := status(hits)
		mu.Unlock()
		if current != 0 {
			http.Error(w, "upstream error", current)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, func() int {
		mu.Lock()
		defer mu.Unlock()
		return hits
	}
}

// TestAIFailoverFullFlow 主模型 3 次失败切换备用、探测成功回切并两次告警的全链路。
func TestAIFailoverFullFlow(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newAIStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()

	// primarySrv 前 3 次请求返回 500，之后恢复成功。
	primarySrv, primaryHits := countingCompletionServer(t, func(hit int) int {
		if hit <= 3 {
			return http.StatusInternalServerError
		}
		return 0
	}, "主模型回复")
	// backupSrv 始终成功。
	backupSrv, backupHits := countingCompletionServer(t, func(int) int { return 0 }, "备用模型回复")

	s.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings (cookie_id, ai_enabled, custom_prompts) VALUES ('cid', 1, '')`)
	s.Settings.Set(ctx, "ai_api_key", "sk-primary")
	s.Settings.Set(ctx, "ai_api_url", primarySrv.URL)
	s.Settings.Set(ctx, "ai_model", "primary-model")
	s.Settings.Set(ctx, "ai_backup_url", backupSrv.URL)
	s.Settings.Set(ctx, "ai_backup_model", "backup-model")
	s.Settings.Set(ctx, "ai_backup_api_key", "sk-backup")

	// notifier 用于本次流程后续判断的通知记录器
	notifier := &fakeAIFailoverNotifier{}
	// a 用于本次流程后续判断的a
	a := newAIReplierWithNotifier("cid", s, nil, notifier)

	// 前三条消息主模型连续 500：每次立即降级到备用模型兜底返回（买家无感知），且第 3 次触发一次切换告警。
	for i := 0; i < 3; i++ {
		// res、err 保存本轮实时降级后的模型回复结果及错误。
		res, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1"))
		if err != nil || res == nil || res.Text != "备用模型回复" {
			t.Fatalf("第 %d 次主模型失败应实时降级到备用模型: res=%+v err=%v", i+1, res, err)
		}
	}
	if notifier.count("ai_failover") != 1 {
		t.Fatalf("三次失败应发送一次切换告警，got %d", notifier.count("ai_failover"))
	}
	// switchKey 保存切换告警的幂等键快照。
	switchKey := notifier.calls[0].idempotencyKey
	if !strings.HasPrefix(switchKey, "ai_failover:20") {
		t.Fatalf("切换告警幂等键应为当天日期桶: %q", switchKey)
	}
	if backupHits() != 3 {
		t.Fatalf("前三次实时降级应各命中备用模型一次，got %d", backupHits())
	}

	// 第四条消息直接走备用模型并成功（不再打主模型）。
	res, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1"))
	if err != nil || res == nil || res.Text != "备用模型回复" {
		t.Fatalf("切换后应由备用模型回复: res=%+v err=%v", res, err)
	}
	if backupHits() != 4 || primaryHits() != 3 {
		t.Fatalf("切入备用稳态后应只命中备用模型: primary=%d backup=%d", primaryHits(), backupHits())
	}

	// 未满 30 分钟继续走备用（不探测主模型）。
	if _, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1")); err != nil {
		t.Fatalf("备用模型应持续可用: %v", err)
	}
	if primaryHits() != 3 {
		t.Fatalf("间隔内不应探测主模型，got %d", primaryHits())
	}

	// 将探测时刻拨回 31 分钟前，下一条消息探测主模型并回切成功。
	a.failover.mu.Lock()
	a.failover.lastPrimaryProbe = time.Now().Add(-31 * time.Minute)
	a.failover.mu.Unlock()
	res, err = a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1"))
	if err != nil || res == nil || res.Text != "主模型回复" {
		t.Fatalf("探测成功应回切主模型: res=%+v err=%v", res, err)
	}
	// switchCount 保存幂等键以 ai_failover: 开头的切换告警条数（回切告警使用不同前缀）。
	switchCount := 0
	// call 是已发出的通知记录样本。
	for _, call := range notifier.calls {
		if strings.HasPrefix(call.idempotencyKey, "ai_failover:") {
			switchCount++
		}
	}
	if switchCount != 1 {
		t.Fatalf("回切不重复发送切换告警，got %d", switchCount)
	}
	// recovered 保存回切告警次数（triggerType 同为 ai_failover，通过幂等键前缀区分）。
	recovered := 0
	// call 是已发出的通知记录样本。
	for _, call := range notifier.calls {
		if strings.HasPrefix(call.idempotencyKey, "ai_failover_recovered:") {
			recovered++
		}
	}
	if recovered != 1 {
		t.Fatalf("回切应发送一次已回切告警，got %d", recovered)
	}

	// 回切后恢复主模型常态。
	if _, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1")); err != nil {
		t.Fatalf("回切后主模型应正常服务: %v", err)
	}
	if backupHits() != 5 {
		t.Fatalf("备用命中应停留在切换期间五次，got %d", backupHits())
	}
}

// TestAIFailoverWorksWithoutNotifier 验证即使未装配通知器，主模型失败仍正常实时降级并切换备用稳态。
func TestAIFailoverWorksWithoutNotifier(t *testing.T) {
	// s、cleanup 用于隔离测试的存储与清理函数。
	s, cleanup := newAIStore(t)
	defer cleanup()
	// ctx 是单测上下文。
	ctx := context.Background()

	// primarySrv、primaryHits 模拟始终返回 500 的不可用主模型。
	primarySrv, primaryHits := countingCompletionServer(t, func(int) int { return http.StatusInternalServerError }, "")
	// backupSrv、backupHits 模拟始终可用的备用模型。
	backupSrv, backupHits := countingCompletionServer(t, func(int) int { return 0 }, "备用兜底回复")

	s.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings (cookie_id, ai_enabled, custom_prompts) VALUES ('cid', 1, '')`)
	s.Settings.Set(ctx, "ai_api_key", "sk-primary")
	s.Settings.Set(ctx, "ai_api_url", primarySrv.URL)
	s.Settings.Set(ctx, "ai_model", "primary-model")
	s.Settings.Set(ctx, "ai_backup_url", backupSrv.URL)
	s.Settings.Set(ctx, "ai_backup_model", "backup-model")
	s.Settings.Set(ctx, "ai_backup_api_key", "sk-backup")

	// a 是未装配 notifier 的 AI 回复实例。
	a := NewAIReplier("cid", s, nil)
	for // i 控制连续主模型故障的请求轮次。
	i := 0; i < 4; i++ {
		// res、err 是单轮 AI 回复结果与错误。
		res, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1"))
		if err != nil || res == nil || res.Text != "备用兜底回复" {
			t.Fatalf("第 %d 次应在无通知器时降级到备用模型: res=%+v err=%v", i+1, res, err)
		}
	}
	if primaryHits() != 3 || backupHits() != 4 {
		t.Fatalf("前三次失败后应切入备用稳态不再打主模型: primary=%d backup=%d", primaryHits(), backupHits())
	}
}

// TestAIFailoverProbeFailureFallsBackImmediately 验证备用稳态满 30 分钟探测主模型失败时，当次立刻降级备用且继续留守备用态。
func TestAIFailoverProbeFailureFallsBackImmediately(t *testing.T) {
	// s、cleanup 用于隔离测试的存储与清理函数。
	s, cleanup := newAIStore(t)
	defer cleanup()
	// ctx 是单测上下文。
	ctx := context.Background()

	// primarySrv、primaryHits 模拟主模型持续 502。
	primarySrv, primaryHits := countingCompletionServer(t, func(int) int { return http.StatusBadGateway }, "")
	// backupSrv、backupHits 模拟备用模型持续可用。
	backupSrv, backupHits := countingCompletionServer(t, func(int) int { return 0 }, "备用模型回复")

	s.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings (cookie_id, ai_enabled, custom_prompts) VALUES ('cid', 1, '')`)
	s.Settings.Set(ctx, "ai_api_key", "sk-primary")
	s.Settings.Set(ctx, "ai_api_url", primarySrv.URL)
	s.Settings.Set(ctx, "ai_model", "primary-model")
	s.Settings.Set(ctx, "ai_backup_url", backupSrv.URL)
	s.Settings.Set(ctx, "ai_backup_model", "backup-model")
	s.Settings.Set(ctx, "ai_backup_api_key", "sk-backup")

	// notifier 用于捕获切换通知，验证探测失败不重复触发切换告警。
	notifier := &fakeAIFailoverNotifier{}
	// a 是被测 AI 回复实例。
	a := newAIReplierWithNotifier("cid", s, nil, notifier)
	for // i 触发前 3 次主模型 502 以进入备用稳态。
	i := 0; i < 3; i++ {
		if // err 保存本轮实时降级失败原因。
		_, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1")); err != nil {
			t.Fatalf("第 %d 次应实时降级: %v", i+1, err)
		}
	}

	// 拨回 31 分钟前，触发一次主模型回切探测（仍返回 502）。
	a.failover.mu.Lock()
	a.failover.lastPrimaryProbe = time.Now().Add(-31 * time.Minute)
	a.failover.mu.Unlock()
	// res、err 是探测失败当次的降级回复结果。
	res, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1"))
	if err != nil || res == nil || res.Text != "备用模型回复" {
		t.Fatalf("探测失败当次应立刻降级备用: res=%+v err=%v", res, err)
	}
	if primaryHits() != 4 || backupHits() != 4 {
		t.Fatalf("探测应打主模型 1 次并降级备用 1 次: primary=%d backup=%d", primaryHits(), backupHits())
	}

	// 探测失败后继续走备用，不打主模型，且告警只发过 1 次。
	if _, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1")); err != nil {
		t.Fatalf("探测失败后下一次应走备用: %v", err)
	}
	if primaryHits() != 4 || backupHits() != 5 || notifier.count("ai_failover") != 1 {
		t.Fatalf("探测失败后应保持备用稳态: primary=%d backup=%d alerts=%d", primaryHits(), backupHits(), notifier.count("ai_failover"))
	}
}

// TestAIFailoverWithoutBackupConfig 未配置备用时连续失败行为与旧版一致且零通知。
func TestAIFailoverWithoutBackupConfig(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newAIStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()

	// primarySrv 永远 500。
	primarySrv, primaryHits := countingCompletionServer(t, func(int) int { return http.StatusInternalServerError }, "")
	s.DB.ExecContext(ctx, `INSERT INTO ai_reply_settings (cookie_id, ai_enabled, custom_prompts) VALUES ('cid', 1, '')`)
	s.Settings.Set(ctx, "ai_api_key", "sk-primary")
	s.Settings.Set(ctx, "ai_api_url", primarySrv.URL)

	// notifier 用于本次流程后续判断的通知记录器
	notifier := &fakeAIFailoverNotifier{}
	// a 用于本次流程后续判断的a
	a := newAIReplierWithNotifier("cid", s, nil, notifier)
	for // i 连续发送主模型失败请求，验证无备用时不切换。
	i := 0; i < 4; i++ {
		if // err 保存无备用配置时预期返回的主模型错误。
		_, err := a.Reply(ctx, chatMsg("还能优惠吗", "item1", "chat1")); err == nil {
			t.Fatalf("第 %d 次失败应返回错误", i+1)
		}
	}
	if primaryHits() != 4 {
		t.Fatalf("未配置备用应每次都打主模型，got %d", primaryHits())
	}
	if notifier.count("ai_failover") != 0 {
		t.Fatalf("未配置备用不应发送切换告警，got %d", notifier.count("ai_failover"))
	}
}

// TestBackupEndpointReadsSettings 验证备用三元组读取与未配置时零值返回。
func TestBackupEndpointReadsSettings(t *testing.T) {
	// s、cleanup 用于本次流程后续判断的s、cleanup
	s, cleanup := newAIStore(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// a 用于本次流程后续判断的a
	a := NewAIReplier("cid", s, nil)

	// 未配置时返回不可用端点。
	if // ep 是未配置备用三元组时的读取结果。
	ep := a.backupEndpoint(ctx); aiEndpointAvailable(ep) {
		t.Fatalf("未配置备用应不可用: %+v", ep)
	}
	// 只配地址和模型、不配密钥仍不可用。
	s.Settings.Set(ctx, "ai_backup_url", "http://backup.example/v1 ")
	s.Settings.Set(ctx, "ai_backup_model", " backup-model ")
	if // ep 是缺密钥时读取到的备用端点。
	ep := a.backupEndpoint(ctx); aiEndpointAvailable(ep) {
		t.Fatalf("缺密钥备用应不可用: %+v", ep)
	}
	// 三元组齐全时读回规范化端点。
	s.Settings.Set(ctx, "ai_backup_api_key", "sk-backup")
	// ep 是三元组齐全时读回并规范化后的备用端点。
	ep := a.backupEndpoint(ctx)
	if !aiEndpointAvailable(ep) || ep.BaseURL != "http://backup.example/v1" || ep.Model != "backup-model" || ep.APIKey != "sk-backup" {
		t.Fatalf("备用三元组应完整读回: %+v", ep)
	}
}
