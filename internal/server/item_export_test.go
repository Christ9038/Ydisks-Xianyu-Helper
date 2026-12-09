package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// getItemExport 通过完整 Router 请求商品导出；成功响应记录到 OpenAPI 成功契约覆盖。
func getItemExport(t *testing.T, handler http.Handler, session *http.Cookie, query string) *httptest.ResponseRecorder {
	t.Helper()
	// request 是商品导出请求。
	request := httptest.NewRequest(http.MethodGet, "/api/v1/items/export"+query, nil)
	if session != nil {
		request.AddCookie(session)
	}
	// recorder 捕获响应。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code == http.StatusOK {
		assertOpenAPISuccessResponse(t, request, recorder)
	} else if recorder.Code != http.StatusUnauthorized {
		assertOpenAPIResponse(t, request, recorder)
	}
	return recorder
}

// TestItemExportEndpoint 验证商品导出的 CSV 内容、账号筛选、软删除排除、公式注入防护、响应头与错误映射。
func TestItemExportEndpoint(t *testing.T) {
	// srv、store、cleanup 是测试服务、存储与清理函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是夹具写入上下文。
	ctx := context.Background()
	// statements 写入两件在售商品和一件已删除商品。
	statements := []string{
		`INSERT INTO item_info (cookie_id,item_id,item_title,item_price,item_category,item_description,is_multi_spec,multi_quantity_delivery) VALUES ('acc1','it-1','会员月卡','9.90','虚拟','说明,含逗号',1,0)`,
		`INSERT INTO item_info (cookie_id,item_id,item_title,item_price) VALUES ('acc1','it-2','=HYPERLINK("x")','1.00')`,
		`INSERT INTO item_info (cookie_id,item_id,item_title,item_price,deleted_at) VALUES ('acc1','it-gone','已删除','2.00',CURRENT_TIMESTAMP)`,
	}
	// statement 是当前夹具语句。
	for _, statement := range statements {
		// err 是夹具写入错误。
		if _, err := store.DB.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	// handler 是完整路由树。
	handler := srv.Router()
	// session 是管理员会话。
	session := loginHelper(t, handler)

	if // unauthenticated 是未登录请求的响应。
	unauthenticated := getItemExport(t, handler, nil, ""); unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401: %d", unauthenticated.Code)
	}
	// recorder 是全部账号导出的响应。
	recorder := getItemExport(t, handler, session, "")
	// body 是 CSV 正文。
	body := recorder.Body.String()
	if recorder.Code != http.StatusOK || !strings.HasPrefix(body, "\xEF\xBB\xBF账号,商品ID,标题,价格,类目,多规格,多数量发货,描述") ||
		!strings.Contains(body, `acc1,it-1,会员月卡,9.90,虚拟,是,否,"说明,含逗号"`) || !strings.Contains(body, `'=HYPERLINK`) ||
		strings.Contains(body, "it-gone") || !strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/csv") ||
		recorder.Header().Get("Cache-Control") != "no-store" || !strings.Contains(recorder.Header().Get("Content-Disposition"), ".csv") {
		t.Fatalf("导出内容或响应头错误: headers=%v body=%q", recorder.Header(), body)
	}
	if // filtered 是按账号筛选的导出响应。
	filtered := getItemExport(t, handler, session, "?cookie_id=acc1"); filtered.Code != http.StatusOK || !strings.Contains(filtered.Body.String(), "it-1") {
		t.Fatalf("按账号导出失败: %d %s", filtered.Code, filtered.Body.String())
	}
	if // forbidden 是越权账号的导出响应。
	forbidden := getItemExport(t, handler, session, "?cookie_id=missing"); forbidden.Code != http.StatusForbidden {
		t.Fatalf("越权账号应 403: %d", forbidden.Code)
	}
	srv.applications.itemCatalog = itemGapCatalog{err: errors.New("db down")}
	if // failed 是读取失败时的响应。
	failed := getItemExport(t, handler, session, ""); failed.Code != http.StatusInternalServerError || strings.Contains(failed.Body.String(), "db down") {
		t.Fatalf("读取失败应 500 且不泄露内部错误: %d %s", failed.Code, failed.Body.String())
	}
}
