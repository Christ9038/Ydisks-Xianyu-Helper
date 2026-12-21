package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	itemapp "xianyu-go/internal/application/items"
	libraryapp "xianyu-go/internal/application/library"
	"xianyu-go/internal/auth"
)

// productCloneFixture 替代平台只读详情与图片下载，保留真实资源库、文件和 SQLite 用例。
type productCloneFixture struct {
	// sourceErr 控制平台详情失败，不返回任何真实平台数据。
	sourceErr error
	// reads 记录授权源读取次数。
	reads int
}

// ReadCloneSource 校验固定测试身份，仅为用户 1 的 acc1/source 返回合法模板内容。
func (fixture *productCloneFixture) ReadCloneSource(_ context.Context, userID int64, accountID, itemID string) (libraryapp.ProductCloneSnapshot, error) {
	fixture.reads++
	if userID != 1 || accountID != "acc1" || itemID != "source" {
		return libraryapp.ProductCloneSnapshot{}, libraryapp.ErrCloneSourceNotFound
	}
	return libraryapp.ProductCloneSnapshot{Template: libraryapp.Template{Title: "源商品", Description: "完整描述", PriceCents: 1200, Quantity: 2, PostageMode: "free", Category: itemapp.BatchPreviewCategory{CatID: "1", CatName: "分类", ChannelCatID: "2"}}, ImageURLs: []string{"https://fixture.invalid/image.png"}}, fixture.sourceErr
}

// Fetch 不连接网络，只返回现有受支持 PNG 夹具供真实图片嗅探与文件存储消费。
func (*productCloneFixture) Fetch(context.Context, string) ([]byte, error) { return libraryPNG, nil }

// productCloneTestPort 只替换平台源读取依赖，其他 HTTP 用例继续使用真实资源库端口。
type productCloneTestPort struct {
	LibraryPort
	// clone 运行真实商品克隆应用服务。
	clone *libraryapp.ProductCloneService
}

// CloneProduct 将 ctx、userID 和源账号/商品/name 交给真实克隆服务，不直接拼装模板响应。
func (port productCloneTestPort) CloneProduct(ctx context.Context, userID int64, accountID, itemID, name string) (libraryapp.Template, error) {
	return port.clone.CloneProduct(ctx, userID, accountID, itemID, name)
}

// TestCloneProductHTTPContract 验证登录、具名请求、真实落库和模板发布预检复用，不连接任何真实平台或买家。
func TestCloneProductHTTPContract(t *testing.T) {
	t.Setenv("XIANYU_UPLOAD_DIR", t.TempDir())
	// srv、store、cleanup 是完整 HTTP 组合及隔离 SQLite。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// core 是组合根构造的真实资源库服务。
	core := srv.applications.library.(*libraryapp.Service)
	// fixture 是唯一替换的外部平台边界。
	fixture := &productCloneFixture{}
	// clone、constructErr 保留图片、模板校验与持久化的真实实现。
	clone, constructErr := libraryapp.NewProductCloneService(fixture, fixture, core.ImageService, core.TemplateService)
	if constructErr != nil {
		t.Fatal(constructErr)
	}
	srv.applications.library = productCloneTestPort{LibraryPort: core, clone: clone}
	// handler、session 是完整路由和管理员登录身份。
	handler := srv.Router()
	// session 是只用于本机 HTTP 夹具的管理登录。
	session := loginHelper(t, handler)
	// anonymous 验证 handler 自身不接受缺少用户身份的直接调用。
	anonymous := httptest.NewRecorder()
	srv.cloneLibraryProduct(anonymous, httptest.NewRequest(http.MethodPost, "/api/v1/library/product-templates/clone-product", nil))
	if anonymous.Code != http.StatusUnauthorized || fixture.reads != 0 {
		t.Fatal("匿名请求触达了商品源")
	}
	// bearer 是即使拥有资源库权限也不能调用源商品克隆的本地测试令牌。
	bearer := externalAPIBearer(t, store, "clone-source", "library:manage", "items:read")
	// tokenRequest、tokenResponse 通过真实路由证明访问令牌不能进入克隆用例。
	tokenRequest := httptest.NewRequest(http.MethodPost, "/api/v1/library/product-templates/clone-product", nil)
	// tokenResponse 保存实际路由的权限拒绝。
	tokenResponse := httptest.NewRecorder()
	tokenRequest.Header.Set("Authorization", "Bearer "+bearer)
	handler.ServeHTTP(tokenResponse, tokenRequest)
	if tokenResponse.Code != http.StatusForbidden || fixture.reads != 0 {
		t.Fatal("访问令牌绕过了源读取限制")
	}
	// directRequest、directResponse 验证 handler 的令牌拒绝边界，即便调用方已经注入用户身份也不能放行。
	directRequest := httptest.NewRequest(http.MethodPost, "/api/v1/library/product-templates/clone-product", nil)
	// directResponse 是单独执行认证中间件和 handler 时的响应。
	directResponse := httptest.NewRecorder()
	directRequest.AddCookie(session)
	srv.Auth.Middleware(http.HandlerFunc( /* writer、request 是已通过浏览器认证但带令牌上下文的测试请求。 */ func(writer http.ResponseWriter, request *http.Request) {
		srv.cloneLibraryProduct(writer, request.WithContext(auth.WithAPIKey(request.Context(), auth.APIKeyIdentity{ID: "fixture"})))
	})).ServeHTTP(directResponse, directRequest)
	if directResponse.Code != http.StatusForbidden || fixture.reads != 0 {
		t.Fatal("handler 接受了令牌上下文")
	}
	// seedErr 创建无真实凭证的测试账号，只用于预检归属查询。
	if _, seedErr := store.DB.ExecContext(t.Context(), `INSERT OR IGNORE INTO cookies (id,value,user_id) VALUES ('acc1','fixture-cookie',1)`); seedErr != nil {
		t.Fatal(seedErr)
	}
	// response 通过真实 handler 创建模板，libraryRequest 同时执行 OpenAPI 成功响应校验并登记覆盖。
	response := libraryRequest(t, handler, session, http.MethodPost, "/api/v1/library/product-templates/clone-product", "application/json", []byte(`{"account_id":"acc1","item_id":"source","name":"复制模板"}`))
	// created 保存实际 SQLite 返回的模板身份与字段。
	var created libraryTemplateResponse
	// decodeErr 检查真实 DTO 符合克隆内容，不输出不可信响应正文。
	if decodeErr := json.Unmarshal(response.Body.Bytes(), &created); decodeErr != nil || response.Code != http.StatusCreated || created.ID <= 0 || created.Description != "完整描述" || len(created.ImageIDs) != 1 || fixture.reads != 1 {
		t.Fatalf("创建模板失败，status=%d", response.Code)
	}
	// previewBody 只使用新模板 ID，证明原有发布预检能够直接复用克隆产物。
	previewBody := `{"template_ids":[` + itoa(created.ID) + `],"cookie_ids":["acc1"],"location":{"province":"浙江","city":"杭州","area":"西湖","division_id":"330106","longitude":120.1,"latitude":30.2,"poi_id":"B1","poi_name":"地点"},"publish_interval_seconds":5}`
	// preview 执行真实预检但不启动发布 worker。
	preview := libraryRequest(t, handler, session, http.MethodPost, "/api/v1/library/product-templates/publish-preview", "application/json", []byte(previewBody))
	if preview.Code != http.StatusOK {
		t.Fatalf("克隆模板无法复用，status=%d", preview.Code)
	}
	// cases 覆盖外部边界错误和统一 HTTP 状态，不允许任何错误变成成功模板。
	cases := []struct {
		// body 是当前请求载荷。
		body string
		// err 是源读取错误，格式错误不会到达源端口。
		err error
		// status 是统一错误信封对应的 HTTP 状态。
		status int
	}{{`{`, nil, 400}, {`{"account_id":"other","item_id":"source"}`, nil, 404}, {`{"account_id":"acc1","item_id":"source"}`, &libraryapp.ValidationError{Message: "详情不完整"}, 400}, {`{"account_id":"acc1","item_id":"source"}`, errors.New("fixture source failure"), 500},
		{`{"account_id":"acc1","item_id":"source"}`, itemapp.ErrStockCredentialChanged, 409},
		{`{"account_id":"acc1","item_id":"source"}`, itemapp.ErrStockRiskVerification, 502},
		{`{"account_id":"acc1","item_id":"source"}`, itemapp.ErrStockSessionExpired, 502},
		{`{"account_id":"acc1","item_id":"source"}`, &libraryapp.CloneSourceReadError{Cause: errors.New("fixture upstream")}, 502},
		{`{"account_id":"acc1","item_id":"source"}`, itemapp.ErrStockUnsupported, 422},
		{`{"account_id":"acc1","item_id":"source"}`, itemapp.ErrStockEditUnsupported, 422},
		{`{"account_id":"acc1","item_id":"source"}`, context.DeadlineExceeded, 504},
		{`{"account_id":"acc1","item_id":"source"}`, context.Canceled, 408}}
	// item 是当前错误边界夹具。
	for _, item := range cases {
		fixture.sourceErr = item.err
		// failed 保存完整路由下的失败响应。
		failed := libraryRequest(t, handler, session, http.MethodPost, "/api/v1/library/product-templates/clone-product", "application/json", []byte(item.body))
		if failed.Code != item.status {
			t.Fatalf("错误状态不符，got=%d want=%d", failed.Code, item.status)
		}
	}
}
