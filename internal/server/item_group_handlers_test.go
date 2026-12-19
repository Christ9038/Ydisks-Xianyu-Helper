package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestItemGroupHandlersContract 覆盖商品分组列表、创建、更新、成员替换、删除与越权的真实契约，
// 并断言令牌永不出现在响应中。
func TestItemGroupHandlersContract(t *testing.T) {
	// srv、store、cleanup 是被测 HTTP 服务、测试数据库聚合和资源释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 是被测服务的完整路由树。
	handler := srv.Router()
	// session 是管理员登录后的认证会话 Cookie。
	session := loginHelper(t, handler)
	// ctx 是本用例共用的请求上下文。
	ctx := context.Background()
	// err 保存插入测试账号的错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO cookies (id,value,user_id) VALUES ('acc1','cookie-value',1)`); err != nil {
		t.Fatal(err)
	}
	// 其他用户的账号用于越权断言。
	if _, err := store.Users.Create(ctx, "group-other", "group-other@example.com", "pw"); err != nil {
		t.Fatal(err)
	}
	// otherUser、err 是另一个本地用户及其查询错误，持有越权断言使用的账号。
	otherUser, err := store.Users.GetByUsername(ctx, "group-other")
	if err != nil {
		t.Fatal(err)
	}
	// err 保存插入他人账号的错误。
	if _, err := store.DB.ExecContext(ctx, `INSERT INTO cookies (id,value,user_id) VALUES ('other','cookie-value',?)`, otherUser.ID); err != nil {
		t.Fatal(err)
	}

	// 无分组时列表为空数组。
	// empty 保存空列表响应。
	empty := greetingRequest(t, handler, session, http.MethodGet, "/api/v1/item-groups/acc1", "")
	if empty.Code != http.StatusOK || strings.TrimSpace(empty.Body.String()) != "[]" {
		t.Fatalf("空列表 status=%d body=%s", empty.Code, empty.Body.String())
	}
	// 创建分组并替换令牌；响应只含 token_configured，不含令牌明文。
	// created 保存创建分组的响应。
	created := greetingRequest(t, handler, session, http.MethodPost, "/api/v1/item-groups/acc1",
		`{"name":"领克组","enabled":true,"endpoint_url":"https://group.example.com/v1","protocol":"fastgpt","token_action":"replace","token":"group-secret-token"}`)
	// group 保存响应中的分组摘要。
	var group itemGroupResponse
	// err 保存解析创建响应的错误。
	if err := json.Unmarshal(created.Body.Bytes(), &group); err != nil || created.Code != http.StatusCreated ||
		group.ID == "" || group.Name != "领克组" || !group.Enabled || !group.TokenConfigured ||
		group.Protocol != "fastgpt" || group.RequestTimeoutSeconds != 15 || group.MaxSessionSeconds != 120 ||
		group.ItemIDs == nil || len(group.ItemIDs) != 0 {
		t.Fatalf("创建 status=%d body=%s err=%v", created.Code, created.Body.String(), err)
	}
	if strings.Contains(created.Body.String(), "group-secret-token") {
		t.Fatal("响应泄漏了令牌")
	}
	// groupPath 是该分组的资源路径。
	groupPath := "/api/v1/item-groups/acc1/" + group.ID
	// 设置成员后摘要包含排序后的商品标识。
	// withItems 保存成员替换响应。
	withItems := greetingRequest(t, handler, session, http.MethodPut, groupPath+"/items", `{"item_ids":["item-2","item-1","item-1"]}`)
	// err 保存解析成员替换响应的错误。
	if err := json.Unmarshal(withItems.Body.Bytes(), &group); err != nil || withItems.Code != http.StatusOK ||
		len(group.ItemIDs) != 2 || group.ItemIDs[0] != "item-1" || group.ItemIDs[1] != "item-2" {
		t.Fatalf("设置成员 status=%d body=%s err=%v", withItems.Code, withItems.Body.String(), err)
	}
	// 列表包含该分组及成员。
	// listed 保存列表响应。
	listed := greetingRequest(t, handler, session, http.MethodGet, "/api/v1/item-groups/acc1", "")
	// groups 保存列表响应中的分组摘要。
	var groups []itemGroupResponse
	// err 保存解析列表响应的错误。
	if err := json.Unmarshal(listed.Body.Bytes(), &groups); err != nil || listed.Code != http.StatusOK ||
		len(groups) != 1 || len(groups[0].ItemIDs) != 2 || strings.Contains(listed.Body.String(), "group-secret-token") {
		t.Fatalf("列表 status=%d body=%s err=%v", listed.Code, listed.Body.String(), err)
	}
	// 更换地址来源且 retain 令牌必须被拒绝。
	// foreign 保存换来源 retain 令牌的更新响应，期望 400。
	foreign := greetingRequest(t, handler, session, http.MethodPut, groupPath,
		`{"name":"领克组","enabled":true,"endpoint_url":"https://evil.example.com"}`)
	if foreign.Code != http.StatusBadRequest || !strings.Contains(foreign.Body.String(), "重新输入访问令牌") {
		t.Fatalf("换来源 retain 令牌应被拒绝 status=%d body=%s", foreign.Code, foreign.Body.String())
	}
	// 同来源更新并保留令牌成功。
	// updated 保存同来源更新响应。
	updated := greetingRequest(t, handler, session, http.MethodPut, groupPath,
		`{"name":"领克组改名","enabled":false,"endpoint_url":"https://group.example.com/v2","protocol":"fastgpt"}`)
	// err 保存解析更新响应的错误。
	if err := json.Unmarshal(updated.Body.Bytes(), &group); err != nil || updated.Code != http.StatusOK ||
		group.Name != "领克组改名" || group.Enabled || !group.TokenConfigured || len(group.ItemIDs) != 2 {
		t.Fatalf("更新 status=%d body=%s err=%v", updated.Code, updated.Body.String(), err)
	}
	// 参数错误：名称为空、启用无地址、坏 JSON、成员含空标识。
	for name, call := range map[string]struct{ method, path, body string }{
		"empty-name":    {http.MethodPost, "/api/v1/item-groups/acc1", `{"name":"","enabled":false,"endpoint_url":""}`},
		"enable-no-url": {http.MethodPost, "/api/v1/item-groups/acc1", `{"name":"组","enabled":true,"endpoint_url":""}`},
		"bad-json":      {http.MethodPost, "/api/v1/item-groups/acc1", `not-json`},
		"empty-item":    {http.MethodPut, groupPath + "/items", `{"item_ids":[""]}`},
	} {
		// got 保存当前非法参数场景的响应，期望 400。
		if got := greetingRequest(t, handler, session, call.method, call.path, call.body); got.Code != http.StatusBadRequest {
			t.Errorf("%s status=%d body=%s", name, got.Code, got.Body.String())
		}
	}
	// 不存在的分组：更新、成员替换、删除都返回 404。
	for _, call := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/item-groups/acc1/missing", `{"name":"组","enabled":false,"endpoint_url":""}`},
		{http.MethodPut, "/api/v1/item-groups/acc1/missing/items", `{"item_ids":[]}`},
		{http.MethodDelete, "/api/v1/item-groups/acc1/missing", ""},
	} {
		// got 保存操作不存在分组的响应，期望 404。
		if got := greetingRequest(t, handler, session, call.method, call.path, call.body); got.Code != http.StatusNotFound {
			t.Errorf("%s %s 不存在分组 status=%d body=%s", call.method, call.path, got.Code, got.Body.String())
		}
	}
	// 越权：他人账号的全部操作都返回 403。
	for _, call := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/item-groups/other", ""},
		{http.MethodPost, "/api/v1/item-groups/other", `{"name":"组","enabled":false,"endpoint_url":""}`},
		{http.MethodPut, "/api/v1/item-groups/other/" + group.ID, `{"name":"组","enabled":false,"endpoint_url":""}`},
		{http.MethodDelete, "/api/v1/item-groups/other/" + group.ID, ""},
		{http.MethodPut, "/api/v1/item-groups/other/" + group.ID + "/items", `{"item_ids":[]}`},
	} {
		// got 保存对他人账号发起请求的响应，期望 403。
		if got := greetingRequest(t, handler, session, call.method, call.path, call.body); got.Code != http.StatusForbidden {
			t.Errorf("%s %s 越权 status=%d body=%s", call.method, call.path, got.Code, got.Body.String())
		}
	}
	// 单商品改组：item-1 已在组内，移出后只剩 item-2，再移回恢复。
	// assigned 保存移出分组的响应。
	assigned := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/acc1/item-1/group", `{"group_id":""}`)
	if assigned.Code != http.StatusOK || !strings.Contains(assigned.Body.String(), `"group_id":""`) {
		t.Fatalf("移出分组 status=%d body=%s", assigned.Code, assigned.Body.String())
	}
	// listed 保存移出后的列表响应。
	listed = greetingRequest(t, handler, session, http.MethodGet, "/api/v1/item-groups/acc1", "")
	// err 保存解析移出后列表响应的错误。
	if err := json.Unmarshal(listed.Body.Bytes(), &groups); err != nil || len(groups) != 1 ||
		len(groups[0].ItemIDs) != 1 || groups[0].ItemIDs[0] != "item-2" {
		t.Fatalf("移出后成员异常 body=%s err=%v", listed.Body.String(), err)
	}
	// assigned 保存移回分组的响应。
	assigned = greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/acc1/item-1/group", `{"group_id":"`+group.ID+`"}`)
	if assigned.Code != http.StatusOK || !strings.Contains(assigned.Body.String(), `"group_id":"`+group.ID+`"`) {
		t.Fatalf("移入分组 status=%d body=%s", assigned.Code, assigned.Body.String())
	}
	// 改组到不存在的分组返回 404，他人账号改组返回 403，坏 JSON 返回 400。
	if got := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/acc1/item-1/group", `{"group_id":"missing"}`); got.Code != http.StatusNotFound {
		t.Errorf("改组到不存在分组 status=%d body=%s", got.Code, got.Body.String())
	}
	// got 保存他人账号改组的响应，期望 403。
	if got := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/other/item-1/group", `{"group_id":"`+group.ID+`"}`); got.Code != http.StatusForbidden {
		t.Errorf("他人账号改组 status=%d body=%s", got.Code, got.Body.String())
	}
	// got 保存改组坏 JSON 的响应，期望 400。
	if got := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/acc1/item-1/group", `not-json`); got.Code != http.StatusBadRequest {
		t.Errorf("改组坏 JSON status=%d body=%s", got.Code, got.Body.String())
	}
	// 批量改组：两件一起移出再移回，响应报告去重后的数量。
	// batchOut 保存批量移出的响应。
	batchOut := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/acc1/group/batch",
		`{"item_ids":["item-1","item-2","item-2"],"group_id":""}`)
	if batchOut.Code != http.StatusOK || !strings.Contains(batchOut.Body.String(), `"item_count":2`) {
		t.Fatalf("批量移出 status=%d body=%s", batchOut.Code, batchOut.Body.String())
	}
	// batchIn 保存批量移回的响应。
	batchIn := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/acc1/group/batch",
		`{"item_ids":["item-1","item-2"],"group_id":"`+group.ID+`"}`)
	if batchIn.Code != http.StatusOK || !strings.Contains(batchIn.Body.String(), `"group_id":"`+group.ID+`"`) {
		t.Fatalf("批量移入 status=%d body=%s", batchIn.Code, batchIn.Body.String())
	}
	// 批量改组到不存在的分组返回 404 且成员不变；空列表 400；他人账号 403。
	if got := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/acc1/group/batch",
		`{"item_ids":["item-1"],"group_id":"missing"}`); got.Code != http.StatusNotFound {
		t.Errorf("批量改组到不存在分组 status=%d body=%s", got.Code, got.Body.String())
	}
	// got 保存批量改组空列表的响应，期望 400。
	if got := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/acc1/group/batch",
		`{"item_ids":[],"group_id":""}`); got.Code != http.StatusBadRequest {
		t.Errorf("批量改组空列表 status=%d body=%s", got.Code, got.Body.String())
	}
	// got 保存他人账号批量改组的响应，期望 403。
	if got := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/items/other/group/batch",
		`{"item_ids":["item-1"],"group_id":""}`); got.Code != http.StatusForbidden {
		t.Errorf("他人账号批量改组 status=%d body=%s", got.Code, got.Body.String())
	}
	// 只改名：名称更新，成员与令牌配置保持不变；空名 400、不存在 404、他人账号 403。
	// renamed 保存改名的响应。
	renamed := greetingRequest(t, handler, session, http.MethodPut, groupPath+"/name", `{"name":"标签名"}`)
	if renamed.Code != http.StatusOK || !strings.Contains(renamed.Body.String(), `"success":true`) {
		t.Fatalf("改名 status=%d body=%s", renamed.Code, renamed.Body.String())
	}
	// listed 保存改名后的列表响应。
	listed = greetingRequest(t, handler, session, http.MethodGet, "/api/v1/item-groups/acc1", "")
	// err 保存解析改名后列表响应的错误。
	if err := json.Unmarshal(listed.Body.Bytes(), &groups); err != nil || len(groups) != 1 ||
		groups[0].Name != "标签名" || !groups[0].TokenConfigured || len(groups[0].ItemIDs) != 2 {
		t.Fatalf("改名后摘要异常 body=%s err=%v", listed.Body.String(), err)
	}
	// got 保存空名称改名的响应，期望 400。
	if got := greetingRequest(t, handler, session, http.MethodPut, groupPath+"/name", `{"name":" "}`); got.Code != http.StatusBadRequest {
		t.Errorf("空名称改名 status=%d body=%s", got.Code, got.Body.String())
	}
	// got 保存改不存在分组的响应，期望 404。
	if got := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/item-groups/acc1/missing/name", `{"name":"x"}`); got.Code != http.StatusNotFound {
		t.Errorf("改不存在分组 status=%d body=%s", got.Code, got.Body.String())
	}
	// got 保存他人账号改名的响应，期望 403。
	if got := greetingRequest(t, handler, session, http.MethodPut, "/api/v1/item-groups/other/"+group.ID+"/name", `{"name":"x"}`); got.Code != http.StatusForbidden {
		t.Errorf("他人账号改名 status=%d body=%s", got.Code, got.Body.String())
	}
	// 删除分组后列表回到空数组，成员关系一并清理。
	// deleted 保存删除分组的响应。
	deleted := greetingRequest(t, handler, session, http.MethodDelete, groupPath, "")
	if deleted.Code != http.StatusOK || !strings.Contains(deleted.Body.String(), `"success":true`) {
		t.Fatalf("删除 status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	// after 保存删除后的列表响应，期望为空数组。
	after := greetingRequest(t, handler, session, http.MethodGet, "/api/v1/item-groups/acc1", "")
	if after.Code != http.StatusOK || strings.TrimSpace(after.Body.String()) != "[]" {
		t.Fatalf("删除后列表 status=%d body=%s", after.Code, after.Body.String())
	}
}
