package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	orderapp "xianyu-go/internal/application/orders"
	"xianyu-go/internal/db"
)

// waitOrderRefreshJob 等待订单刷新后台任务完成并返回具名刷新结果。
func waitOrderRefreshJob(t *testing.T, handler http.Handler, cookie *http.Cookie, jobID string) orderRefreshResponse {
	t.Helper()
	// deadline 保存测试任务允许的最长等待时间。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		// req 保存当前任务状态查询请求。
		req := httptest.NewRequest(http.MethodGet, "/api/orders/refresh/"+jobID, nil)
		req.AddCookie(cookie)
		// rec 保存当前任务状态响应。
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("refresh job status=%d body=%s", rec.Code, rec.Body.String())
		}
		// status 保存任务状态响应。
		var status orderRefreshJobStatusResponse
		// err 表示任务状态 JSON 解析错误。
		if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
			t.Fatalf("decode refresh job status: %v", err)
		}
		if status.Status == "succeeded" {
			if status.Result == nil {
				t.Fatalf("succeeded refresh job has no result: %+v", status)
			}
			return *status.Result
		}
		if status.Status == "failed" {
			t.Fatalf("refresh job failed: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("refresh job %s did not complete", jobID)
	return orderRefreshResponse{}
}

// TestCancelOrderRefreshJob 验证用户可取消排队任务且任务终态不会被旧 worker 覆盖。
func TestCancelOrderRefreshJob(t *testing.T) {
	// srv、store、cleanup 保存测试服务、数据库和清理函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler 保存订单刷新路由处理器。
	handler := srv.Router()
	// cookie 保存管理员会话 Cookie。
	cookie := loginHelper(t, handler)
	// admin、err 保存任务所属用户及查询错误。
	admin, err := store.Users.GetByUsername(context.Background(), "admin")
	if err != nil {
		t.Fatalf("get admin: %v", err)
	}
	// job 保存待取消的排队任务。
	job := &db.OrderRefreshJob{ID: "cancel-http-job", UserID: admin.ID, Status: "queued"}
	// err 保存任务创建错误。
	if err := store.OrderRefreshJobs.Create(context.Background(), job); err != nil {
		t.Fatalf("create refresh job: %v", err)
	}
	// req、rec 保存取消请求及响应记录器。
	req := httptest.NewRequest(http.MethodDelete, "/api/orders/refresh/"+job.ID, nil)
	req.AddCookie(cookie)
	// rec 保存取消请求响应记录器。
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel status=%d body=%s", rec.Code, rec.Body.String())
	}
	// cancelled、err 保存取消后任务及查询错误。
	cancelled, err := store.OrderRefreshJobs.Get(context.Background(), admin.ID, job.ID)
	if err != nil || cancelled.Status != "cancelled" {
		t.Fatalf("cancelled job=%+v err=%v", cancelled, err)
	}
	// repeatRec 保存重复取消请求的响应记录器。
	repeatReq := httptest.NewRequest(http.MethodDelete, "/api/orders/refresh/"+job.ID, nil)
	repeatReq.AddCookie(cookie)
	// repeatRec 保存重复取消响应记录器。
	repeatRec := httptest.NewRecorder()
	handler.ServeHTTP(repeatRec, repeatReq)
	if repeatRec.Code != http.StatusOK {
		t.Fatalf("repeat cancel status=%d body=%s", repeatRec.Code, repeatRec.Body.String())
	}
	// versionedJob 保存用于验证版本化路由的任务。
	versionedJob := &db.OrderRefreshJob{ID: "cancel-versioned-job", UserID: admin.ID, Status: "queued"}
	// err 保存版本化任务创建错误。
	if err := store.OrderRefreshJobs.Create(context.Background(), versionedJob); err != nil {
		t.Fatalf("create versioned cancel job: %v", err)
	}
	// versionedReq、versionedRec 保存版本化取消请求及响应记录器。
	versionedReq := httptest.NewRequest(http.MethodDelete, "/api/v1/orders/refresh/"+versionedJob.ID, nil)
	versionedReq.AddCookie(cookie)
	// versionedRec 保存版本化取消响应记录器。
	versionedRec := httptest.NewRecorder()
	handler.ServeHTTP(versionedRec, versionedReq)
	if versionedRec.Code != http.StatusOK {
		t.Fatalf("versioned cancel status=%d body=%s", versionedRec.Code, versionedRec.Body.String())
	}
}

// TestRefreshOrdersNoBrowser 验证 t 中未启用浏览器时，合法的空订单分页仍能完成列表发现。
func TestRefreshOrdersNoBrowser(t *testing.T) {
	// srv、cleanup 提供隔离服务及释放后台任务和测试数据库的回调。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// 明确注入合法的空订单分页，不能把通用账号资料响应中的 items 缺失误判为空列表。
	setTestMTop(srv, newMockMTop(t, mtopResp{body: `{"ret":["SUCCESS::调用成功"],"data":{"module":{"nextPage":"false","totalCount":"0","items":[]}}}`}))
	// h 保存会创建真实后台刷新任务的路由树。
	h := srv.Router()
	// cookie 仅用于本地管理员请求认证，不写入日志。
	cookie := loginHelper(t, h)

	// req 请求兼容同步入口，空筛选代表当前用户全部账号。
	req := httptest.NewRequest(http.MethodPost, "/api/orders/refresh", strings.NewReader(""))
	req.AddCookie(cookie)
	// rec 捕获后台刷新任务创建响应。
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("无浏览器仍应同步列表，got %d body=%s", rec.Code, rec.Body.String())
	}
	// start 保存后台任务创建响应。
	var start orderRefreshJobStartResponse
	// err 表示任务创建响应 JSON 解析错误。
	if err := json.Unmarshal(rec.Body.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	// result 保存完成后的订单刷新结果。
	result := waitOrderRefreshJob(t, h, cookie, start.JobID)
	if !strings.Contains(result.Message, "订单列表同步完成") {
		t.Fatalf("refresh result=%+v", result)
	}
}

// TestRefreshOrdersDiscoversNewOrdersWithoutBrowser 封装TestRefresh订单列表DiscoversNew订单列表Without浏览器业务协调。
func TestRefreshOrdersDiscoversNewOrdersWithoutBrowser(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	setTestMTop(srv, withMTopTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Query().Get("api"), "order.detail") {
			// body 用于本次流程后续判断的请求体
			body := `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"待发货"},"components":[{"render":"orderInfoVO","data":{"itemInfo":{"buyAmount":"2"},"priceInfo":{"amount":{"value":"19.90"}}}}]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		}
		// body 用于本次流程后续判断的请求体
		body := `{"ret":["SUCCESS::调用成功"],"data":{"module":{"nextPage":"false","totalCount":"1","items":[{` +
			`"commonData":{"orderId":"sold-new-1","itemId":"item-new","orderStatus":"待发货","inRefund":"false"},` +
			`"buyerInfoVO":{"buyerId":"buyer-1","name":"张三","phone":"13800000000","address":"上海市"},` +
			`"priceVO":{"totalPrice":"19.90","buyNum":"2"},` +
			`"rightVO":{"btnList":[{"tradeAction":"SKIP_PIN"}]}}]}}}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})))
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/refresh", nil)
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// start 保存后台任务创建响应。
	var start orderRefreshJobStartResponse
	// err 表示任务创建响应 JSON 解析错误。
	if err := json.Unmarshal(rec.Body.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	// result 保存完成后的订单刷新结果。
	result := waitOrderRefreshJob(t, h, cookie, start.JobID)
	if result.Summary.Discovered != 1 {
		t.Fatalf("refresh result=%+v", result)
	}
	// order、err 用于本次流程后续判断的order、err
	order, err := store.Orders.Get(context.Background(), "sold-new-1")
	if err != nil {
		t.Fatal(err)
	}
	if order.CookieID != "acc1" || order.ItemID != "item-new" || order.OrderStatus != "pending_ship" ||
		order.Amount != "19.90" || order.Quantity != "2" || order.IsBargain != 1 || order.ReceiverName != "张三" {
		t.Fatalf("discovered order=%+v", order)
	}
}

// TestRefreshOrdersReleasesCredentialLockDuringDiscovery 验证订单发现远端请求期间不会占用账号凭证锁。
func TestRefreshOrdersReleasesCredentialLockDuringDiscovery(t *testing.T) {
	// srv、store、cleanup 保存srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// started 表示订单发现请求已经进入阻塞点。
	started := make(chan struct{})
	// release 允许测试释放阻塞的订单发现请求。
	release := make(chan struct{})
	// once 保证 started 只关闭一次。
	var once sync.Once
	setTestMTop(srv, withMTopTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		once.Do(func() { close(started) })
		<-release
		// body 是空订单列表的成功响应。
		body := `{"ret":["SUCCESS::调用成功"],"data":{"module":{"nextPage":"false","totalCount":"0","items":[]}}}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})))
	// h 保存 HTTP 路由处理器。
	h := srv.Router()
	// cookie 保存登录凭证。
	cookie := loginHelper(t, h)
	// requestDone 表示订单刷新请求已经返回。
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		// req 是触发订单刷新的测试请求。
		req := httptest.NewRequest(http.MethodPost, "/api/orders/refresh", nil)
		req.AddCookie(cookie)
		// rec 保存订单刷新请求的测试响应。
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("订单发现请求未进入阻塞点")
	}
	// lockAcquired 表示另一个操作已成功取得同账号凭证锁。
	lockAcquired := make(chan struct{})
	go func() {
		// unlock 释放测试 goroutine 取得的账号凭证锁。
		unlock := store.LockAccountCredentials("acc1")
		close(lockAcquired)
		unlock()
	}()
	select {
	case <-lockAcquired:
	case <-time.After(time.Second):
		t.Fatal("订单发现期间凭证锁仍被占用")
	}
	close(release)
	select {
	case <-requestDone:
	case <-time.After(3 * time.Second):
		t.Fatal("订单刷新请求未收束")
	}
}

// TestRefreshOrdersSoftDeletesOrdersMissingFromSellerList 封装TestRefresh订单列表SoftDeletes订单列表MissingFromSellerList业务协调。
func TestRefreshOrdersSoftDeletesOrdersMissingFromSellerList(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,buyer_id,cookie_id,order_status,created_at) VALUES ('buyer-order','buy-item','seller-account','acc1','pending_ship',?)`, time.Now().UTC().Add(-time.Hour).Format(time.DateTime))
	setTestMTop(srv, withMTopTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Query().Get("api"), "order.detail") {
			// body 用于本次流程后续判断的请求体
			body := `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"待发货"},"components":[{"render":"orderInfoVO","data":{"itemInfo":{"buyAmount":"1"},"priceInfo":{"amount":{"value":"10.00"}}}}]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		}
		// body 用于本次流程后续判断的请求体
		body := `{"ret":["SUCCESS::调用成功"],"data":{"module":{"nextPage":"false","totalCount":"1","items":[{` +
			`"commonData":{"orderId":"seller-order","itemId":"seller-item","orderStatus":"待发货"},` +
			`"buyerInfoVO":{"buyerId":"buyer-1"},"priceVO":{"totalPrice":"10.00","buyNum":"1"}}]}}}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})))
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/refresh", nil)
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// start 保存后台任务创建响应。
	var start orderRefreshJobStartResponse
	// err 表示任务创建响应 JSON 解析错误。
	if err := json.Unmarshal(rec.Body.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	// result 保存完成后的订单刷新结果。
	result := waitOrderRefreshJob(t, h, cookie, start.JobID)
	if result.Summary.SoftDeleted != 1 {
		t.Fatalf("refresh result=%+v", result)
	}
	// deletedAt 用于本次流程后续判断的deletedAt
	var deletedAt string
	if // err 用于本次流程后续判断的err
	err := store.DB.QueryRowContext(ctx, `SELECT COALESCE(deleted_at,'') FROM orders WHERE order_id=?`, "buyer-order").Scan(&deletedAt); err != nil || deletedAt == "" {
		t.Fatalf("缺失订单应逻辑删除，deleted_at=%q err=%v", deletedAt, err)
	}
	if // err 用于本次流程后续判断的err
	_, err := store.Orders.Get(ctx, "buyer-order"); err == nil {
		t.Fatal("逻辑删除的购买订单不应再出现在活动订单查询中")
	}
}

// TestMissingRefreshResultsAreCounted 封装TestMissingRefreshResultsAreCounted业务协调。
func TestMissingRefreshResultsAreCounted(t *testing.T) {
	// targets 用于本次流程后续判断的targets
	targets := []refreshTarget{{OrderID: "a"}, {OrderID: "b"}, {OrderID: "c"}}
	// missing 用于本次流程后续判断的missing
	missing := missingRefreshTargetIDs(targets, map[string]struct{}{"b": {}})
	if len(missing) != 2 || missing[0] != "a" || missing[1] != "c" {
		t.Fatalf("missing=%v", missing)
	}
}

// TestRefreshSingleOrderUsesGoMTop 单订单刷新不依赖浏览器。
func TestRefreshSingleOrderUsesGoMTop(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	setTestMTop(srv, withMTopTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		// body 用于本次流程后续判断的请求体
		body := `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"待发货"},"components":[{"render":"orderInfoVO","data":{"itemInfo":{"buyAmount":"2","specName":"套餐","specValue":"30天"},"priceInfo":{"amount":{"value":"19.90"}}}}]}}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})))
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	store.DB.ExecContext(ctx, `INSERT INTO orders (order_id, item_id, cookie_id, order_status) VALUES ('ord-x','item1','acc1','2')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/ord-x/refresh", nil)
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Go MTOP 刷新应成功，got %d body=%s", rec.Code, rec.Body.String())
	}
}

// TestRefreshCompletedOrderWithRefund 用 t 验证单笔同步保留平台的退款提示，同时仍按交易成功落库。
func TestRefreshCompletedOrderWithRefund(t *testing.T) {
	// srv、store、cleanup 分别提供本地路由、隔离订单库和测试资源回收。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// transport 用模拟详情响应请求 req，不调用交易平台。
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		// body 模拟主标题带退款、数字状态和普通状态说明仍表示交易成功的详情。
		body := `{"ret":["SUCCESS::调用成功"],"data":{"utArgs":{"orderStatus":"4","orderStatusName":"买家已确认收货，交易成功","orderMainTitle":"交易成功，有退款"}}}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	setTestMTop(srv, withMTopTransport(transport))
	// ctx 只用于读写当前测试的虚构订单。
	ctx := context.Background()
	// insertErr 表示本地手工标为已取消的订单夹具写入失败。
	_, insertErr := store.DB.ExecContext(ctx, `INSERT INTO orders (order_id, item_id, cookie_id, order_status) VALUES ('refund-note','item1','acc1','cancelled')`)
	if insertErr != nil {
		t.Fatal(insertErr)
	}
	// handler 是测试服务的完整订单路由。
	handler := srv.Router()
	// req 走订单管理页的单笔同步接口。
	req := httptest.NewRequest(http.MethodPost, "/api/v1/orders/refund-note/refresh", nil)
	req.AddCookie(loginHelper(t, handler))
	// rec 接收刷新结果，额外提示只对本次响应有效。
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assertOpenAPIExpectedStatusResponse(t, req, rec, http.StatusOK)
	// savedStatus 核对真实入库状态，退款提示不等于整单取消。
	var savedStatus string
	// err 表示读取同步后数据库状态失败。
	if err := store.DB.QueryRowContext(ctx, `SELECT order_status FROM orders WHERE order_id='refund-note'`).Scan(&savedStatus); err != nil || savedStatus != "completed" {
		t.Fatalf("应保持平台交易成功状态，got %q, err=%v", savedStatus, err)
	}
	if !strings.Contains(rec.Body.String(), `"completed_with_refund":true`) || !strings.Contains(rec.Body.String(), `"order_status":"completed"`) {
		t.Fatal("单笔同步响应应同时保留已完成状态和退款提示")
	}
}

// TestRefreshSingleOrderNotFound 单订单刷新不存在订单 404。
func TestRefreshSingleOrderNotFound(t *testing.T) {
	// srv、cleanup 用于本次流程后续判断的srv、cleanup
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// 注入非 nil Browser 但内部 playwright 不可用，订单查询先行 404。
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/no-such/refresh", nil)
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	// Browser==nil → 503；先校验此路径不 panic。
	if rec.Code != http.StatusServiceUnavailable && rec.Code != http.StatusNotFound {
		t.Fatalf("expected 503/404, got %d body=%s", rec.Code, rec.Body.String())
	}
}

// TestUpdateOrder 更新订单字段（status 归一）。
func TestUpdateOrder(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	store.DB.ExecContext(ctx, `INSERT INTO orders (order_id, item_id, buyer_id, order_status, cookie_id) VALUES ('ord-u','item1','b1','2','acc1')`)
	store.DB.ExecContext(ctx, `INSERT INTO item_info (cookie_id,item_id,item_title) VALUES ('acc1','item1','旧标题')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// body 用于本次流程后续判断的请求体
	body := `{"status":"shipped","receiver_name":"张三","receiver_phone":"13800000000","receiver_address":"北京","item_title":"新标题"}`
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPut, "/api/orders/ord-u", strings.NewReader(body))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("update status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 验证已写入。
	req2 := httptest.NewRequest(http.MethodGet, "/api/orders/ord-u", nil)
	req2.AddCookie(cookie)
	// rec2 用于本次流程后续判断的rec2
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	// got 用于本次流程后续判断的got
	var got map[string]any
	json.Unmarshal(rec2.Body.Bytes(), &got)
	if got["order_status"] != "shipped" || got["receiver_name"] != "张三" {
		t.Fatalf("更新未生效: %+v", got)
	}
	// item、err 用于本次流程后续判断的item、err
	item, err := store.Items.Get(ctx, "acc1", "item1")
	if err != nil || item.ItemTitle != "新标题" {
		t.Fatalf("商品标题未保存: item=%+v err=%v", item, err)
	}
}

// TestUpdateOrderUsesNewItemIDForTitle 封装TestUpdate订单UsesNew商品IDFor标题业务协调。
func TestUpdateOrderUsesNewItemIDForTitle(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,order_status,cookie_id) VALUES ('ord-new-item','old-item','2','acc1')`)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO item_info (cookie_id,item_id,item_title) VALUES ('acc1','old-item','旧商品')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPut, "/api/orders/ord-new-item", strings.NewReader(`{"item_id":" new-item ","item_title":"新商品"}`))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// order 用于本次流程后续判断的订单
	order, _ := store.Orders.Get(ctx, "ord-new-item")
	if order.ItemID != "new-item" {
		t.Fatalf("order item_id=%q", order.ItemID)
	}
	// newItem、err 用于本次流程后续判断的newItem、err
	newItem, err := store.Items.Get(ctx, "acc1", "new-item")
	if err != nil || newItem.ItemTitle != "新商品" {
		t.Fatalf("new item=%+v err=%v", newItem, err)
	}
	// oldItem 用于本次流程后续判断的old商品
	oldItem, _ := store.Items.Get(ctx, "acc1", "old-item")
	if oldItem.ItemTitle != "旧商品" {
		t.Fatalf("old item title changed: %+v", oldItem)
	}
}

// TestImportOrdersRejectsInvalidAmountWithoutWritingOrder 封装TestImport订单列表RejectsInvalidAmountWithoutWriting订单业务协调。
func TestImportOrdersRejectsInvalidAmountWithoutWritingOrder(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/import", strings.NewReader(
		`[{"order_id":"bad-import-amount","cookie_id":"acc1","amount":"1e3"}]`,
	))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "人工插入订单功能已移除") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if // err 用于本次流程后续判断的err
	_, err := store.Orders.Get(context.Background(), "bad-import-amount"); err == nil {
		t.Fatal("invalid imported amount must not create an order")
	}
}

// TestImportOrdersRejectsUnknownStatusWithoutWritingOrder 封装TestImport订单列表RejectsUnknown状态WithoutWriting订单业务协调。
func TestImportOrdersRejectsUnknownStatusWithoutWritingOrder(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/import", strings.NewReader(
		`[{"order_id":"bad-import-status","cookie_id":"acc1","status":"anything","amount":"10"}]`,
	))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "人工插入订单功能已移除") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if // err 用于本次流程后续判断的err
	_, err := store.Orders.Get(context.Background(), "bad-import-status"); err == nil {
		t.Fatal("unknown imported status must not create an order")
	}
}

// TestImportOrdersRollsBackOrderWhenItemWriteFails 封装TestImport订单列表RollsBack订单When商品WriteFails业务协调。
func TestImportOrdersRollsBackOrderWhenItemWriteFails(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `CREATE TRIGGER reject_import_item BEFORE INSERT ON item_info
		WHEN NEW.item_id='reject-import-item' BEGIN SELECT RAISE(ABORT,'forced item failure'); END`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/import", strings.NewReader(
		`[{"order_id":"import-tx","cookie_id":"acc1","item_id":"reject-import-item","item_title":"商品","amount":"¥1,200.50"}]`,
	))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "人工插入订单功能已移除") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if // err 用于本次流程后续判断的err
	_, err := store.Orders.Get(ctx, "import-tx"); err == nil {
		t.Fatal("order must roll back when imported item write fails")
	}
}

// TestUpdateOrderRejectsInvalidAmount 封装TestUpdate订单RejectsInvalidAmount业务协调。
func TestUpdateOrderRejectsInvalidAmount(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,amount,order_status,cookie_id) VALUES ('ord-amount','item1','9.9','2','acc1')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPut, "/api/orders/ord-amount", strings.NewReader(`{"amount":"abc"}`))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// order 用于本次流程后续判断的订单
	order, _ := store.Orders.Get(ctx, "ord-amount")
	if order.Amount != "9.9" {
		t.Fatalf("invalid amount was stored: %q", order.Amount)
	}
}

// TestUpdateOrderRejectsAbsurdAmount 验证经真实路由把订单金额改成 1 亿元会得到 400，且库内金额不变（#129 写入端防线）。
func TestUpdateOrderRejectsAbsurdAmount(t *testing.T) {
	// srv、store、cleanup 是测试服务器、存储和清理函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,amount,order_status,cookie_id) VALUES ('ord-absurd','item1','9.9','2','acc1')`)
	// h 是真实路由；cookie 是管理员会话。
	h := srv.Router()
	// cookie 是管理员登录会话。
	cookie := loginHelper(t, h)
	// body 是各种越界金额请求体。
	for _, body := range []string{`{"amount":"100000000"}`, `{"amount":"10000000.01"}`, `{"amount":"¥100,000,092.50"}`} {
		// req 是携带越界金额的订单更新请求。
		req := httptest.NewRequest(http.MethodPut, "/api/v1/orders/ord-absurd", strings.NewReader(body))
		req.AddCookie(cookie)
		// rec 是捕获响应的记录器。
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d body=%s", body, rec.Code, rec.Body.String())
		}
	}
	// order 是被拒绝后的订单，金额应保持原值。
	order, _ := store.Orders.Get(ctx, "ord-absurd")
	if order.Amount != "9.9" {
		t.Fatalf("越界金额被写入: %q", order.Amount)
	}
	// 上限内的金额仍可正常保存。
	// req 是金额恰为上限的合法更新请求。
	req := httptest.NewRequest(http.MethodPut, "/api/v1/orders/ord-absurd", strings.NewReader(`{"amount":"10000000"}`))
	req.AddCookie(cookie)
	// rec 是捕获响应的记录器。
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("上限金额应允许 status=%d body=%s", rec.Code, rec.Body.String())
	}
}

// TestSalesStatsEndpointExcludesLegacyAbsurdAmounts 功能测试：库里遗留的 1 亿元异常订单（绕过写入校验直接入库）经真实 HTTP 销售统计接口不得进入任何合计，正常订单按整数分精确汇总（#129）。
func TestSalesStatsEndpointExcludesLegacyAbsurdAmounts(t *testing.T) {
	// srv、store、cleanup 是测试服务器、存储和清理函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// rows 是直接 SQL 写入的订单：含 1 亿元已取消、1 亿元已完成的历史脏数据，以及正常已发货/已完成/已取消订单。
	rows := []struct{ id, amount, status string }{
		{"s-dirty-cancel", "100000000", "cancelled"},
		{"s-dirty-done", "100000000", "completed"},
		{"s-refund-a", "0.10", "cancelled"},
		{"s-refund-b", "0.20", "cancelled"},
		{"s-refund-c", "92.50", "6"},
		{"s-ship", "10.50", "shipped"},
		{"s-done", "8.00", "completed"},
		{"s-pending", "99.00", "pending_ship"},
	}
	// row 是当前待写入订单。
	for _, row := range rows {
		// err 是直接 SQL 写入历史脏数据时的错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,amount,order_status,cookie_id,created_at) VALUES (?,?,?,?,?,?)`,
			row.id, "item1", row.amount, row.status, "acc1", "2026-08-14 04:00:00"); err != nil {
			t.Fatal(err)
		}
	}
	// h 是真实路由；cookie 是管理员会话。
	h := srv.Router()
	// cookie 是管理员登录会话。
	cookie := loginHelper(t, h)
	// req 是显式使用 UTC 偏移的销售统计请求，避免依赖机器时区。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/analytics/sales?start_date=2026-08-14&end_date=2026-08-14&timezone_offset_minutes=0", nil)
	req.AddCookie(cookie)
	// rec 是捕获响应的记录器。
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// got 是销售统计响应 DTO。
	var got salesStatsResponse
	// err 是响应 JSON 反序列化错误。
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.RefundedAmount != 92.8 || got.RefundedOrders != 3 {
		t.Fatalf("退货货款应为 0.10+0.20+92.50=92.80（3 单）: %+v", got)
	}
	if got.SalesAmount != 18.5 || got.SalesOrders != 2 || got.ReceivedAmount != 8 || got.ReceivedOrders != 1 {
		t.Fatalf("销售额/已收货款应排除 1 亿元脏数据与待发货订单: %+v", got)
	}
	if len(got.Daily) != 1 || got.Daily[0].RefundedAmount != 92.8 || got.Daily[0].SalesAmount != 18.5 || got.Daily[0].OrderCount != 5 {
		t.Fatalf("按日明细应与总计一致: %+v", got.Daily)
	}
}

// TestValidOrderAmountMatchesAnalyticsDecimalFormat 封装Test有效订单AmountMatchesAnalyticsDecimalFormat业务协调。
func TestValidOrderAmountMatchesAnalyticsDecimalFormat(t *testing.T) {
	// invalid 表示当前遍历过程中的invalid
	for _, invalid := range []string{"abc", "1e3", "+Inf", "NaN", "-1", "1.", "1,2", "12,34", "1,,000"} {
		if validOrderAmount(invalid) {
			t.Fatalf("%q must be rejected", invalid)
		}
	}
	// input、want 表示当前遍历过程中的input、want
	for input, want := range map[string]string{"": "", "0": "0", "12.50": "12.50", "¥1,200.50": "1200.50", "￥12.50": "12.50"} {
		// got、ok 用于本次流程后续判断的got、ok
		got, ok := normalizeOrderAmount(input)
		if !ok || got != want {
			t.Fatalf("normalize(%q)=%q,%v want %q,true", input, got, ok, want)
		}
	}
}

// TestChunkRefreshTargetsBoundsBrowserBatchSize 封装TestChunkRefreshTargetsBounds浏览器批次数量业务协调。
func TestChunkRefreshTargetsBoundsBrowserBatchSize(t *testing.T) {
	// targets 用于本次流程后续判断的targets
	targets := make([]refreshTarget, 205)
	// i 表示当前遍历过程中的i
	for i := range targets {
		targets[i].OrderID = fmt.Sprintf("o-%d", i)
	}
	// chunks 用于本次流程后续判断的chunks
	chunks := chunkRefreshTargets(targets, 100)
	if len(chunks) != 3 || len(chunks[0]) != 100 || len(chunks[1]) != 100 || len(chunks[2]) != 5 {
		t.Fatalf("unexpected chunk sizes: %d/%d/%d total=%d", len(chunks[0]), len(chunks[1]), len(chunks[2]), len(chunks))
	}
}

// TestUpdateOrderAndItemTitleRollBackTogether 封装TestUpdate订单And商品标题RollBackTogether业务协调。
func TestUpdateOrderAndItemTitleRollBackTogether(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,amount,order_status,cookie_id) VALUES ('ord-tx','old-item','9.9','2','acc1')`)
	_, _ = store.DB.ExecContext(ctx, `CREATE TRIGGER reject_tx_item BEFORE INSERT ON item_info
		WHEN NEW.item_id='tx-fail' BEGIN SELECT RAISE(ABORT,'forced item failure'); END`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPut, "/api/orders/ord-tx", strings.NewReader(`{"item_id":"tx-fail","item_title":"new","amount":"20"}`))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// order 用于本次流程后续判断的订单
	order, _ := store.Orders.Get(ctx, "ord-tx")
	if order.ItemID != "old-item" || order.Amount != "9.9" {
		t.Fatalf("order must roll back with item failure: %+v", order)
	}
}

// TestUpdateOrderRejectsUnknownStatus 封装TestUpdate订单RejectsUnknown状态业务协调。
func TestUpdateOrderRejectsUnknownStatus(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,order_status,cookie_id) VALUES ('ord-status','item1','2','acc1')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPut, "/api/orders/ord-status", strings.NewReader(`{"status":"anything"}`))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// order 用于本次流程后续判断的订单
	order, _ := store.Orders.Get(ctx, "ord-status")
	if order.OrderStatus != "2" {
		t.Fatalf("invalid status changed order: %+v", order)
	}
}

// TestUpdateOrderCanExplicitlyClearFields 封装TestUpdate订单CanExplicitlyClear字段列表业务协调。
func TestUpdateOrderCanExplicitlyClearFields(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders
		(order_id,item_id,buyer_id,order_status,cookie_id,amount,receiver_phone)
		VALUES ('ord-clear','item1','b1','2','acc1','99.9','13800000000')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPut, "/api/orders/ord-clear", strings.NewReader(`{"amount":"","receiver_phone":""}`))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear status=%d body=%s", rec.Code, rec.Body.String())
	}
	// order、err 用于本次流程后续判断的order、err
	order, err := store.Orders.Get(ctx, "ord-clear")
	if err != nil {
		t.Fatal(err)
	}
	if order.Amount != "" || order.ReceiverPhone != "" || order.ItemID != "item1" {
		t.Fatalf("explicit clear mismatch: %+v", order)
	}
}

// TestListOrdersSearchUsesBackendPaginationScope 封装TestList订单列表搜索UsesBackendPaginationScope业务协调。
func TestListOrdersSearchUsesBackendPaginationScope(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,buyer_id,order_status,cookie_id) VALUES
		('ord-search-1','item-search','buyer-a','2','acc1'),
		('ord-search-2','item-other','buyer-b','2','acc1')`)
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO item_info (cookie_id,item_id,item_title) VALUES ('acc1','item-search','Unique Product Name')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodGet, "/api/orders?search=unique&page=1&page_size=1", nil)
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("search status=%d body=%s", rec.Code, rec.Body.String())
	}
	// response 用于本次流程后续判断的响应
	var response struct {
		Total int              `json:"total"`
		Data  []map[string]any `json:"data"`
	}
	if // err 用于本次流程后续判断的err
	err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Total != 1 || len(response.Data) != 1 || response.Data[0]["order_id"] != "ord-search-1" {
		t.Fatalf("backend search response=%+v", response)
	}
}

// TestUpdateOrderBadJSON 非法 JSON 应 400。
func TestUpdateOrderBadJSON(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	store.DB.ExecContext(ctx, `INSERT INTO orders (order_id, item_id, cookie_id) VALUES ('ord-bad','item1','acc1')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPut, "/api/orders/ord-bad", strings.NewReader("not-json"))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 应 400，got %d", rec.Code)
	}
}

// TestManualShipOrdersStatusOnlySuccess mtop ConsignContext 成功路径。
func TestManualShipOrdersStatusOnlySuccess(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	store.DB.ExecContext(ctx, `INSERT INTO orders (order_id, item_id, buyer_id, order_status, cookie_id, chat_id) VALUES ('ord-m','item1','b1','2','acc1','chat1')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// body 用于本次流程后续判断的请求体
	body := `{"order_ids":["ord-m"],"ship_mode":"status_only"}`
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/manual-ship", strings.NewReader(body))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("manual ship status=%d body=%s", rec.Code, rec.Body.String())
	}
	// res 用于本次流程后续判断的响应
	var res map[string]any
	json.Unmarshal(rec.Body.Bytes(), &res)
	if res["partial_failure"] != false {
		t.Fatalf("应成功: %+v", res)
	}
	// results 用于本次流程后续判断的results
	results, _ := res["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("应1条结果，got %d", len(results))
	}
	// 订单状态应已变为 shipped。
	var ord map[string]any
	// req2 用于本次流程后续判断的req2
	req2 := httptest.NewRequest(http.MethodGet, "/api/orders/ord-m", nil)
	req2.AddCookie(cookie)
	// rec2 用于本次流程后续判断的rec2
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	json.Unmarshal(rec2.Body.Bytes(), &ord)
	if ord["order_status"] != "shipped" {
		t.Errorf("订单状态应为 shipped，got %v", ord["order_status"])
	}
}

// TestManualShipOrdersRejectsNonPendingStatus 封装TestManualShip订单列表RejectsNonPending状态业务协调。
func TestManualShipOrdersRejectsNonPendingStatus(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	_, _ = store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,buyer_id,order_status,cookie_id,chat_id) VALUES ('ord-cancelled','item1','b1','cancelled','acc1','chat1')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/manual-ship", strings.NewReader(`{"order_ids":["ord-cancelled"],"ship_mode":"status_only"}`))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "仅待发货订单") {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// order 用于本次流程后续判断的订单
	order, _ := store.Orders.Get(ctx, "ord-cancelled")
	if order.OrderStatus != "cancelled" {
		t.Fatalf("status changed: %+v", order)
	}
}

// TestManualShipOrdersConsignFail mtop ConsignContext 失败（非 success ret）。
func TestManualShipOrdersConsignFail(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	store.DB.ExecContext(ctx, `INSERT INTO orders (order_id, item_id, buyer_id, order_status, cookie_id, chat_id) VALUES ('ord-f','item1','b1','2','acc1','chat1')`)

	// 覆盖 mtop client：返回非 success ret。
	prev := testMTop(srv)
	setTestMTop(srv, newMockMTop(t, mtopResp{ret: []string{"FAIL_BIZ_ORDER_NOT_FOUND::订单不存在"}}))
	defer func() { setTestMTop(srv, prev) }()

	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)
	// body 用于本次流程后续判断的请求体
	body := `{"order_ids":["ord-f"],"ship_mode":"status_only"}`
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/manual-ship", strings.NewReader(body))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// res 用于本次流程后续判断的响应
	var res map[string]any
	json.Unmarshal(rec.Body.Bytes(), &res)
	if res["partial_failure"] != true {
		t.Fatalf("整体应失败: %+v", res)
	}
}

// TestManualShipOrdersOrderNotFound 订单不存在 → failed。
func TestManualShipOrdersOrderNotFound(t *testing.T) {
	// srv、cleanup 用于本次流程后续判断的srv、cleanup
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// body 用于本次流程后续判断的请求体
	body := `{"order_ids":["no-such-ord"],"ship_mode":"status_only"}`
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/manual-ship", strings.NewReader(body))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d", rec.Code)
	}
	// res 用于本次流程后续判断的响应
	var res map[string]any
	json.Unmarshal(rec.Body.Bytes(), &res)
	if res["failed_count"] != float64(1) {
		t.Fatalf("应1失败，got %+v", res)
	}
}

// TestManualShipOrdersBadMode 非法发货模式 400。
func TestManualShipOrdersBadMode(t *testing.T) {
	// srv、cleanup 用于本次流程后续判断的srv、cleanup
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// body 用于本次流程后续判断的请求体
	body := `{"order_ids":["ord-x"],"ship_mode":"bogus"}`
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/manual-ship", strings.NewReader(body))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法模式应 400，got %d", rec.Code)
	}
}

// TestManualShipOrdersEmpty 缺少订单 ID 400。
func TestManualShipOrdersEmpty(t *testing.T) {
	// srv、cleanup 用于本次流程后续判断的srv、cleanup
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// body 用于本次流程后续判断的请求体
	body := `{"order_ids":[],"ship_mode":"status_only"}`
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/manual-ship", strings.NewReader(body))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("空订单应 400，got %d", rec.Code)
	}
}

// TestManualShipOrdersBadJSON 非法 JSON 400。
func TestManualShipOrdersBadJSON(t *testing.T) {
	// srv、cleanup 用于本次流程后续判断的srv、cleanup
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/manual-ship", strings.NewReader("not-json"))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 应 400，got %d", rec.Code)
	}
}

// TestManualShipOrdersFullDeliveryNoAutomation full_delivery 但自动化未初始化 → failed。
func TestManualShipOrdersFullDeliveryNoAutomation(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	store.DB.ExecContext(ctx, `INSERT INTO orders (order_id, item_id, buyer_id, order_status, cookie_id, chat_id) VALUES ('ord-full','item1','b1','2','acc1','chat1')`)
	// h 用于本次流程后续判断的h
	h := srv.Router()
	// cookie 用于本次流程后续判断的登录凭证
	cookie := loginHelper(t, h)

	// body 用于本次流程后续判断的请求体
	body := `{"order_ids":["ord-full"],"ship_mode":"full_delivery"}`
	// req 用于本次流程后续判断的req
	req := httptest.NewRequest(http.MethodPost, "/api/orders/manual-ship", strings.NewReader(body))
	req.AddCookie(cookie)
	// rec 用于本次流程后续判断的rec
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// res 用于本次流程后续判断的响应
	var res map[string]any
	json.Unmarshal(rec.Body.Bytes(), &res)
	if res["failed_count"] != float64(1) {
		t.Fatalf("应1失败，got %+v", res)
	}
	// results 用于本次流程后续判断的results
	results, _ := res["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("结果数异常: %d", len(results))
	}
	// r0 用于本次流程后续判断的r0
	r0, _ := results[0].(map[string]any)
	if !strings.Contains(r0["message"].(string), "自动化") {
		t.Fatalf("应提示自动化未初始化，got %v", r0["message"])
	}
}

// TestIsStableOrderStatus 稳定状态判定。
func TestIsStableOrderStatus(t *testing.T) {
	// stable 用于本次流程后续判断的stable
	stable := map[string]bool{"shipped": true, "completed": true, "cancelled": true}
	// unstable 用于本次流程后续判断的unstable
	unstable := map[string]bool{"pending_ship": false, "processing": false, "": false, "unknown": false}
	// s、want 表示当前遍历过程中的s、want
	for s, want := range stable {
		if // got 用于本次流程后续判断的got
		got := isStableOrderStatus(s); got != want {
			t.Errorf("isStableOrderStatus(%q)=%v want %v", s, got, want)
		}
	}
	// s、want 表示当前遍历过程中的s、want
	for s, want := range unstable {
		if // got 用于本次流程后续判断的got
		got := isStableOrderStatus(s); got != want {
			t.Errorf("isStableOrderStatus(%q)=%v want %v", s, got, want)
		}
	}
}

// TestOrderApplicationServiceUsesTypedBusinessInputs 验证订单应用服务可脱离 HTTP 适配直接执行核心用例。
func TestOrderApplicationServiceUsesTypedBusinessInputs(t *testing.T) {
	// srv、store、cleanup 用于本次流程后续判断的srv、store、cleanup
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 用于本次流程后续判断的ctx
	ctx := context.Background()
	// service 用于本次流程后续判断的service
	service := srv.orders()
	// list、err 用于本次流程后续判断的list、err
	list, err := service.List(ctx, orderListQuery{UserID: 1, Page: 0, PageSize: 999})
	if err != nil {
		t.Fatalf("订单服务列表查询失败: %v", err)
	}
	if list.Page != 1 || list.PageSize != 200 {
		t.Fatalf("订单服务分页规范化异常: %+v", list)
	}
	if // err 用于本次流程后续判断的err
	_, err := service.Import(ctx, 1, []map[string]any{{"order_id": "service-order", "cookie_id": "acc1", "status": "pending_ship", "amount": "12.50"}}); err != nil {
		t.Fatalf("订单服务导入失败: %v", err)
	}
	if // err 用于本次流程后续判断的err
	err := service.Update(ctx, 1, "service-order", orderUpdateRequest{Amount: stringPtrForOrderTest("13.00")}); err != nil {
		t.Fatalf("订单服务更新失败: %v", err)
	}
	// order、err 用于本次流程后续判断的order、err
	order, err := store.Orders.Get(ctx, "service-order")
	if err != nil || order.Amount != "13.00" {
		t.Fatalf("订单服务更新结果异常: order=%+v err=%v", order, err)
	}
	if // err 用于本次流程后续判断的err
	err := service.Delete(ctx, 1, "service-order"); err != nil {
		t.Fatalf("订单服务删除失败: %v", err)
	}
	if // err 用于本次流程后续判断的err
	_, err := store.Orders.Get(ctx, "service-order"); err == nil {
		t.Fatal("订单服务删除后仍可查询活动订单")
	}
}

// stringPtrForOrderTest 返回订单服务测试使用的字符串指针。
func stringPtrForOrderTest(value string) *string {
	return &value
}

// TestOrderResponseMappingAndErrorClassification 验证订单响应映射和业务错误分类不依赖 HTTP。
func TestOrderResponseMappingAndErrorClassification(t *testing.T) {
	// row 用于本次流程后续判断的row
	// row 保存应用层订单列表模型，模拟适配器已经完成数据库转换。
	row := orderapp.OrderRow{OrderID: "mapped-order", ItemID: "mapped-item", ItemTitle: "测试商品", ItemDetail: `{"pic_info":{"picUrl":"https://img.example/mapped.png"}}`, OrderStatus: "2", CreatedAt: "2026-08-25 16:00:00"}
	// view 用于本次流程后续判断的view
	view := orderDTOFromRow(row)
	if view.OrderStatus != "pending_ship" || view.Status != "pending_ship" || view.ItemImage != "https://img.example/mapped.png" || view.CreatedAt != "2026-08-25T16:00:00Z" {
		t.Fatalf("订单响应映射异常: %+v", view)
	}
	// validationErr 用于本次流程后续判断的validationErr
	validationErr := newOrderBadRequest("不支持的订单状态")
	if // kind、ok 用于本次流程后续判断的kind、ok
	kind, ok := orderErrorKindOf(validationErr); !ok || kind != orderErrorBadRequest {
		t.Fatalf("订单错误分类异常: kind=%v ok=%v", kind, ok)
	}
}

// TestAtoiDefault atoiDefault 表驱动。
func TestAtoiDefault(t *testing.T) {
	// cases 用于本次流程后续判断的cases
	cases := map[string]int{"": 5, "abc": 5, "3": 3, "12": 12}
	// in、want 表示当前遍历过程中的in、want
	for in, want := range cases {
		if // got 用于本次流程后续判断的got
		got := atoiDefault(in, 5); got != want {
			t.Errorf("atoiDefault(%q)=%d want %d", in, got, want)
		}
	}
}

// TestSalesStatsEmptyDatesCoverAllHistory 验证销售统计“全部”范围：起止日期为空时不设边界，跨年份的订单都计入。
func TestSalesStatsEmptyDatesCoverAllHistory(t *testing.T) {
	// srv、store、cleanup 是测试服务器、存储和清理函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// ctx 是测试上下文。
	ctx := context.Background()
	// rows 是分布在不同年份的已完成订单。
	rows := []struct{ id, createdAt string }{{"all-old", "2024-01-02 04:00:00"}, {"all-new", "2026-12-08 04:00:00"}}
	// row 是当前待写入订单。
	for _, row := range rows {
		// err 是订单写入错误。
		if _, err := store.DB.ExecContext(ctx, `INSERT INTO orders (order_id,item_id,amount,order_status,cookie_id,created_at) VALUES (?,?,?,?,?,?)`,
			row.id, "item1", "5.00", "completed", "acc1", row.createdAt); err != nil {
			t.Fatal(err)
		}
	}
	// h 是真实路由。
	h := srv.Router()
	// cookie 是管理员登录会话。
	cookie := loginHelper(t, h)
	// req 是前端“全部”范围发出的空日期请求。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/analytics/sales?start_date=&end_date=&timezone_offset_minutes=0", nil)
	req.AddCookie(cookie)
	// rec 是捕获响应的记录器。
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// got 是销售统计响应 DTO。
	var got salesStatsResponse
	// err 是响应 JSON 反序列化错误。
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SalesOrders != 2 || got.SalesAmount != 10 || len(got.Daily) != 2 {
		t.Fatalf("空日期应统计全部历史订单: %+v", got)
	}
}
