package renewal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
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
