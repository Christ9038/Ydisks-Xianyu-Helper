package renewal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLoginRenewReportsRiskAndIgnoresStaleVerdict 验证风控结果会要求停止批次；检查期间凭证已更新时忽略旧凭证的失败结论。
func TestLoginRenewReportsRiskAndIgnoresStaleVerdict(t *testing.T) {
	// ctx 是本用例的调用上下文。
	ctx := context.Background()
	// changed 表示检查期间是否写入新凭证。
	for _, changed := range []bool{false, true} {
		// body 是平台响应：第一轮返回风控，第二轮返回会话过期。
		body := `{"ret":["RGV587_ERROR::SM::哎哟喂,被挤爆啦"],"data":{"url":"https://h5api.m.goofish.com/punish"}}`
		if changed {
			body = `{"ret":["FAIL_SYS_SESSION_EXPIRED::Session过期"],"data":{}}`
		}
		// store、cleanup 是隔离数据库及清理函数。
		store, cleanup := newSchedulerTestStore(t)
		createSchedulerAccount(t, store, "acc", "unb=1; _m_h5_tk=old_1")
		// server 返回预置响应，并按需在响应前替换凭证。
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if changed {
				// err 是并发凭证写入错误。
				if err := store.Cookies.UpdateValueExisting(ctx, "acc", "unb=1; _m_h5_tk=new_2"); err != nil {
					t.Error(err)
				}
			}
			_, _ = w.Write([]byte(body))
		}))
		// accounts、err 是当前启用账号及读取错误。
		accounts, err := store.Cookies.ActiveRenewalRuntimeAccounts(ctx)
		if err != nil || len(accounts) != 1 {
			t.Fatalf("accounts=%d err=%v", len(accounts), err)
		}
		// scheduler 指向本地桩服务。
		scheduler := loginScheduler(store, server)
		// risk 表示是否要求停止批次。
		risk := scheduler.loginRenewOne(ctx, "batch", accounts[0])
		if risk == changed {
			t.Fatalf("changed=%v risk=%v", changed, risk)
		}
		if held := scheduler.cooldown.IsRiskHeld("acc", accounts[0].Value); held != risk { // held 表示是否登记了风控暂停。
			t.Fatalf("risk=%v held=%v", risk, held)
		}
		if changed {
			// status 是登录日志状态；旧结论被忽略时应为 skipped。
			var status string
			if scanErr := store.DB.QueryRowContext(ctx, `SELECT status FROM scheduled_login_renew_log ORDER BY id DESC LIMIT 1`).Scan(&status); scanErr != nil || status != "skipped" { // scanErr 是日志读取错误。
				t.Fatalf("status=%q err=%v", status, scanErr)
			}
		}
		server.Close()
		cleanup()
	}
}

// TestLoginRenewRiskHoldLetsOtherAccountsProgress 验证风控账号只中止当轮，后续轮次跳过它并检查其他账号。
func TestLoginRenewRiskHoldLetsOtherAccountsProgress(t *testing.T) {
	// store、cleanup 是隔离数据库及清理函数。
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	createSchedulerAccount(t, store, "a-risk", "unb=1; _m_h5_tk=old_1")
	createSchedulerAccount(t, store, "b-normal", "unb=2; _m_h5_tk=old_2")
	// seen 按顺序记录被检查的账号。
	var seen []string
	// server 对第一个账号返回风控，其余返回成功。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Cookie"), "unb=1") {
			seen = append(seen, "a-risk")
			_, _ = w.Write([]byte(`{"ret":["RGV587_ERROR::SM::哎哟喂,被挤爆啦"],"data":{"url":"https://h5api.m.goofish.com/punish"}}`))
			return
		}
		seen = append(seen, "b-normal")
		_, _ = w.Write([]byte(loginSuccessBody))
	}))
	defer server.Close()
	// scheduler 指向本地桩服务。
	scheduler := loginScheduler(store, server)
	scheduler.executeLoginRenew(context.Background())
	if strings.Join(seen, ",") != "a-risk" {
		t.Fatalf("风控必须中止本批次: %v", seen)
	}
	scheduler.executeLoginRenew(context.Background())
	if strings.Join(seen, ",") != "a-risk,b-normal" {
		t.Fatalf("下一轮应跳过风控账号: %v", seen)
	}
}

// TestRiskHoldRequiresNewCredentialAndMinimumTime 验证解除风控暂停须同时满足凭证变化与最短时长。
func TestRiskHoldRequiresNewCredentialAndMinimumTime(t *testing.T) {
	// manager 是独立冷却状态。
	manager := NewCooldownManager()
	if manager.IsRiskHeld("cid", "old") {
		t.Fatal("未登记的账号不应暂停")
	}
	manager.MarkRisk("cid", "old")
	if !manager.IsRiskHeld("cid", "new") {
		t.Fatal("时长不足时应保持暂停")
	}
	// hold 是把登记时刻提前后的暂停状态。
	hold := manager.riskByCookie["cid"]
	hold.at = time.Now().Add(-riskHoldMinimum)
	manager.riskByCookie["cid"] = hold
	if !manager.IsRiskHeld("cid", "old") || manager.IsRiskHeld("cid", "new") {
		t.Fatal("只有凭证变化才可解除")
	}
	manager.MarkRisk("cid", "old")
	manager.Reset("cid")
	if manager.IsRiskHeld("cid", "old") {
		t.Fatal("重置应清除暂停")
	}
	// empty 是空管理器，所有操作都应安全。
	var empty *CooldownManager
	empty.MarkRisk("cid", "old")
	if empty.IsRiskHeld("cid", "old") {
		t.Fatal("空管理器不应暂停账号")
	}
}

// TestLoginRenewRiskBaselineIgnoresConcurrentLogin 验证检查期间重新登录时，风控暂停以旧凭证登记，满最短时长后新登录可恢复检查。
func TestLoginRenewRiskBaselineIgnoresConcurrentLogin(t *testing.T) {
	// store、cleanup 是隔离数据库及清理函数。
	store, cleanup := newSchedulerTestStore(t)
	defer cleanup()
	// account 是检查开始时的账号。
	account := createSchedulerAccount(t, store, "acc", "unb=1; _m_h5_tk=old_1")
	// server 在返回风控前写入新登录凭证。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := store.Cookies.UpdateValueExisting(context.Background(), "acc", "unb=1; _m_h5_tk=new_2"); err != nil { // err 是新凭证写入错误。
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"ret":["RGV587_ERROR::SM::哎哟喂,被挤爆啦"],"data":{"url":"https://h5api.m.goofish.com/punish"}}`))
	}))
	defer server.Close()
	// scheduler 指向本地桩服务。
	scheduler := loginScheduler(store, server)
	if !scheduler.loginRenewOne(context.Background(), "batch", account) {
		t.Fatal("应报告风控")
	}
	// hold 是登记时刻提前后的暂停状态。
	hold := scheduler.cooldown.riskByCookie["acc"]
	hold.at = hold.at.Add(-riskHoldMinimum)
	scheduler.cooldown.riskByCookie["acc"] = hold
	if scheduler.cooldown.IsRiskHeld("acc", "unb=1; _m_h5_tk=new_2") {
		t.Fatal("新登录不应被当成风控凭证持续暂停")
	}
}
