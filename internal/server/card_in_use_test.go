package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"xianyu-go/internal/db"
)

// TestDeleteCardInUseReturnsConflict 经 t 验证被规则引用的卡密删除返回 409、可读提示并保留卡密。
func TestDeleteCardInUseReturnsConflict(t *testing.T) {
	// srv、store、cleanup 是隔离的真实服务与数据库。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是本地夹具上下文。
	ctx := context.Background()
	// owner、err 是当前管理员用户。
	owner, err := store.Users.GetAdmin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// err 保存虚构账号写入错误。
	if err := store.Cookies.Save(ctx, "acc-in-use", "cv=fixture", owner.ID); err != nil {
		t.Fatal(err)
	}
	// cardID、err 是被引用的虚构卡密。
	cardID, err := store.Cards.Create(ctx, &db.CardFull{Name: "引用卡", Type: "text", TextContent: "x", Enabled: true, UserID: owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	// err 保存引用规则创建错误。
	if _, err := store.Automation.Create(ctx, db.AutomationRuleInput{UserID: owner.ID, CookieID: "acc-in-use", ItemID: "i1", Name: "r", TriggerType: "paid", Enabled: true,
		Actions: []db.AutomationActionInput{{ActionType: "send_card", CardID: cardID, Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	// handler 是包含鉴权的真实路由。
	handler := srv.Router()
	// request 删除仍被引用的卡密。
	request := httptest.NewRequest(http.MethodDelete, "/api/v1/cards/"+strconv.FormatInt(cardID, 10), nil)
	request.AddCookie(loginHelper(t, handler))
	// recorder 捕获冲突响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "仍被 1 条自动化规则引用") {
		t.Fatalf("code=%d body=%s", recorder.Code, recorder.Body.String())
	}
	assertOpenAPIResponse(t, request, recorder)
	// err 验证冲突后卡密仍存在。
	if _, err := store.Cards.GetForDelivery(ctx, cardID); err != nil {
		t.Fatal(err)
	}

	// rules、err 是用户当前可见规则。
	rules, err := store.Automation.ListForUser(ctx, owner.ID)
	if err != nil || len(rules) != 1 {
		t.Fatal(rules, err)
	}
	// runID、started、err 经真实入口创建运行。
	runID, started, err := store.Automation.TryStartRun(ctx, db.AutomationRun{RuleID: rules[0].ID, CookieID: "acc-in-use", OrderID: "o1", TriggerType: "paid", TriggerKey: "o1"})
	if err != nil || !started {
		t.Fatal(started, err)
	}
	// err 保存运行状态写入错误。
	if _, err := store.DB.ExecContext(ctx, `UPDATE automation_runs SET status='needs_review' WHERE id=?`, runID); err != nil {
		t.Fatal(err)
	}
	// err 保存商品删除错误。
	if err := store.Items.Delete(ctx, "acc-in-use", "i1"); err != nil {
		t.Fatal(err)
	}
	// session 复用同一管理员登录会话。
	session := loginHelper(t, handler)
	// perform 以登录会话调用版本化接口，校验状态码与 OpenAPI 契约并返回响应体。
	perform := func(method, path, body string, want int) string {
		// call 是本次请求。
		call := httptest.NewRequest(method, path, strings.NewReader(body))
		call.AddCookie(session)
		// response 捕获本次响应。
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, call)
		if response.Code != want {
			t.Fatalf("%s %s code=%d body=%s", method, path, response.Code, response.Body.String())
		}
		assertOpenAPIResponse(t, call, response)
		return response.Body.String()
	}
	// listed 是人工核对列表响应体。
	listed := perform(http.MethodGet, "/api/v1/automation-issues", "", http.StatusOK)
	if !strings.Contains(listed, `"rule_deleted":true`) || !strings.Contains(listed, `"allowed_resolutions":["cancel"]`) {
		t.Fatalf("issues=%s", listed)
	}
	// resolvePath 是该运行的人工处理入口。
	resolvePath := "/api/v1/automation-runs/" + strconv.FormatInt(runID, 10) + "/resolve"
	perform(http.MethodPost, resolvePath, `{"resolution":"retry"}`, http.StatusBadRequest)
	perform(http.MethodPost, resolvePath, `{"resolution":"cancel"}`, http.StatusOK)
	perform(http.MethodDelete, "/api/v1/cards/"+strconv.FormatInt(cardID, 10), "", http.StatusOK)
}
