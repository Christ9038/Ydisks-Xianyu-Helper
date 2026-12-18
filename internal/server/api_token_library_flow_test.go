package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"xianyu-go/internal/application/apikey"
)

// TestBearerTokenCreatesCardAndTemplate 验证访问令牌逐个创建文本卡密、资源库模板和发布预检，
// 并确认令牌不能创建或改写 API 类型卡密组、不能读取 API 请求编辑器。
func TestBearerTokenCreatesCardAndTemplate(t *testing.T) {
	t.Setenv("XIANYU_UPLOAD_DIR", t.TempDir())
	// srv、store、cleanup 是被测 HTTP 服务、测试数据库和释放函数。
	srv, store, cleanup := newTestServer(t)
	defer cleanup()
	// handler、session 是完整路由树和管理员浏览器会话。
	handler := srv.Router()
	// session 用于签发令牌和预置 API 类型卡密组。
	session := loginHelper(t, handler)
	// err 是预置账号的数据库错误。
	if _, err := store.DB.ExecContext(t.Context(), `INSERT OR IGNORE INTO cookies (id,value,user_id) VALUES ('acc1','cookie-value',1)`); err != nil {
		t.Fatal(err)
	}
	// issued 是带卡密与资源库管理权限的令牌签发响应。
	issued := libraryRequest(t, handler, session, http.MethodPost, "/api/v1/access-tokens", "application/json",
		[]byte(`{"name":"网盘导入","scopes":["cards:manage","cards:read","library:manage","library:read"],"expires_in_days":1}`))
	// token 保存一次性令牌明文。
	var token apiAccessTokenCreatedResponse
	// err 是签发响应解析错误。
	if err := json.Unmarshal(issued.Body.Bytes(), &token); err != nil || !strings.HasPrefix(token.Token, apikey.TokenPrefix) {
		t.Fatalf("issue token status=%d", issued.Code)
	}
	// bearer 以令牌身份执行一次请求；2xx 响应同时校验 OpenAPI 契约。
	bearer := func(method, path, contentType string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		// request 是当前令牌请求。
		request := httptest.NewRequest(method, path, bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token.Token)
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		// recorder 捕获响应。
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code >= http.StatusOK && recorder.Code < http.StatusMultipleChoices {
			assertOpenAPIRecordedSuccessResponse(t, request, recorder)
		}
		return recorder
	}

	// cardRecorder 是创建文本卡密组的响应。
	cardRecorder := bearer(http.MethodPost, "/api/v1/cards", "application/json",
		[]byte(`{"name":"资源A","type":"text","text_content":"链接：https://pan.example.com/s/1 提取码：abcd","enabled":true}`))
	// card 保存新卡密组主键。
	var card mutationIDResponse
	// err 是卡密组响应解析错误。
	if err := json.Unmarshal(cardRecorder.Body.Bytes(), &card); err != nil || card.ID == 0 {
		t.Fatalf("create card status=%d body=%s", cardRecorder.Code, cardRecorder.Body.String())
	}
	// path 是依次访问的卡密组只读路径。
	for _, path := range []string{"/api/v1/cards", "/api/v1/cards/" + itoa(card.ID), "/api/v1/cards/" + itoa(card.ID) + "/details"} {
		// recorder 是当前读取响应。
		if recorder := bearer(http.MethodGet, path, "", nil); recorder.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d", path, recorder.Code)
		}
	}

	// imageBody、imageType 是单图上传的 multipart 请求。
	imageBody, imageType := libraryUploadBody(t, map[string][]byte{"a.png": libraryPNG})
	// uploadRecorder 是图片上传响应。
	uploadRecorder := bearer(http.MethodPost, "/api/v1/library/images", imageType, imageBody)
	// upload 保存上传结果。
	var upload libraryImageUploadResponse
	// err 是上传响应解析错误。
	if err := json.Unmarshal(uploadRecorder.Body.Bytes(), &upload); err != nil || len(upload.Results) != 1 || upload.Results[0].Image == nil {
		t.Fatalf("upload status=%d body=%s", uploadRecorder.Code, uploadRecorder.Body.String())
	}

	// templateBody 是付款发货动作引用新卡密组的模板请求。
	templateBody := `{"name":"资源A","title":"资源A","description":"描述","price":"9.90","quantity":3,"postage_mode":"free","postage":"0",` +
		`"category":{"cat_id":"1","cat_name":"测试","channel_cat_id":"2"},"image_ids":[` + itoa(upload.Results[0].Image.ID) + `],` +
		`"specs":{"specs":[],"skus":[],"spec_image_ids":[]},"automation":{"paid_delivery":{"enabled":true,"actions":[{"card_id":` + itoa(card.ID) + `,"delivery_count":1,"delay_seconds":0}]},` +
		`"review_gift":{"enabled":false,"actions":[]},"review_request":{"enabled":false,"after_shipped_hours":0,"message":"","max_attempts":0,"delay_seconds":0}}}`
	// templateRecorder 是模板创建响应。
	templateRecorder := bearer(http.MethodPost, "/api/v1/library/product-templates", "application/json", []byte(templateBody))
	// template 保存新模板。
	var template libraryTemplateResponse
	// err 是模板响应解析错误。
	if err := json.Unmarshal(templateRecorder.Body.Bytes(), &template); err != nil || template.ID == 0 {
		t.Fatalf("create template status=%d body=%s", templateRecorder.Code, templateRecorder.Body.String())
	}
	// templatePath 是新模板路径。
	templatePath := "/api/v1/library/product-templates/" + itoa(template.ID)
	// previewBody 是按模板和账号生成预检的请求。
	previewBody := `{"template_ids":[` + itoa(template.ID) + `],"cookie_ids":["acc1"],"location":{"province":"浙江","city":"杭州","area":"西湖","division_id":"330106","longitude":120.1,"latitude":30.2,"poi_id":"B1","poi_name":"地点"},"publish_interval_seconds":5}`
	// recorder 是发布预检响应。
	if recorder := bearer(http.MethodPost, "/api/v1/library/product-templates/publish-preview", "application/json", []byte(previewBody)); recorder.Code != http.StatusOK {
		t.Fatalf("preview status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	// apiCard 是浏览器会话预置的 API 类型卡密组，携带不得外发的请求头密钥。
	apiCard := libraryRequest(t, handler, session, http.MethodPost, "/api/v1/cards", "application/json",
		[]byte(`{"name":"接口卡","type":"api","api_config":{"url":"https://api.example.com/card","headers":{"Authorization":"secret-value"}},"enabled":true}`))
	// existing 保存 API 卡密组主键。
	var existing mutationIDResponse
	// err 是 API 卡密组响应解析错误。
	if err := json.Unmarshal(apiCard.Body.Bytes(), &existing); err != nil || existing.ID == 0 {
		t.Fatalf("create api card status=%d body=%s", apiCard.Code, apiCard.Body.String())
	}
	// apiPath 是 API 卡密组路径。
	apiPath := "/api/v1/cards/" + itoa(existing.ID)
	// denied 列出令牌必须被拒绝的请求。
	denied := []struct {
		// method、path、body 是请求要素。
		method, path, body string
	}{
		{http.MethodPost, "/api/v1/cards", `{"name":"x","type":"api","api_config":{"url":"https://evil.example.com"}}`},
		{http.MethodPut, apiPath, `{"name":"接口卡","type":"api","api_config":{"url":"https://evil.example.com"}}`},
		{http.MethodPut, apiPath, `{"name":"接口卡","type":"text","text_content":"x"}`},
		{http.MethodPut, "/api/v1/cards/" + itoa(card.ID), `{"name":"资源A","type":"api","api_config":{"url":"https://evil.example.com"}}`},
		{http.MethodGet, apiPath + "/api-editor", ""},
		{http.MethodDelete, apiPath, ""},
		{http.MethodPost, "/api/v1/cards/batch", ""},
		{http.MethodPost, "/api/v1/library/product-template-imports", ""},
	}
	// item 是当前拒绝样本。
	for _, item := range denied {
		// recorder 是被拒绝请求的响应。
		recorder := bearer(item.method, item.path, "application/json", []byte(item.body))
		if recorder.Code != http.StatusForbidden || strings.Contains(recorder.Body.String(), "secret-value") {
			t.Fatalf("%s %s status=%d body=%s", item.method, item.path, recorder.Code, recorder.Body.String())
		}
	}
	// path 是令牌读取时不得带出请求地址的接口。
	for _, path := range []string{"/api/v1/cards", apiPath} {
		// recorder 是当前脱敏读取响应。
		if recorder := bearer(http.MethodGet, path, "", nil); recorder.Code != http.StatusOK || strings.Contains(recorder.Body.String(), "api.example.com") {
			t.Fatalf("GET %s status=%d body=%s", path, recorder.Code, recorder.Body.String())
		}
	}
	// stock 是浏览器会话同款语义的库存卡密组创建响应。
	stock := bearer(http.MethodPost, "/api/v1/cards", "application/json", []byte(`{"name":"库存","type":"data","data_content":"A\nB","enabled":true}`))
	// stockCard 保存库存卡密组主键。
	var stockCard mutationIDResponse
	// err 是库存卡密组响应解析错误。
	if err := json.Unmarshal(stock.Body.Bytes(), &stockCard); err != nil || stockCard.ID == 0 {
		t.Fatalf("create data card status=%d body=%s", stock.Code, stock.Body.String())
	}
	// guarded 列出库存与启用状态守卫的请求和期望状态码。
	guarded := []struct {
		// method、path、body 是请求要素。
		method, path, body string
		// status 是期望状态码。
		status int
	}{
		{http.MethodPost, "/api/v1/cards", `{"name":"x","type":"text","text_content":"x"}`, http.StatusBadRequest},
		{http.MethodPut, "/api/v1/cards/" + itoa(card.ID), `{"name":"资源A","type":"text","text_content":"x"}`, http.StatusBadRequest},
		{http.MethodPut, "/api/v1/cards/" + itoa(stockCard.ID), `{"name":"库存","type":"data","data_content":"A\nB\nC","enabled":true}`, http.StatusBadRequest},
		{http.MethodPut, "/api/v1/cards/" + itoa(stockCard.ID), `{"name":"库存","type":"data","data_content":"C","expected_data_content":"过期","enabled":true}`, http.StatusConflict},
		{http.MethodPut, "/api/v1/cards/" + itoa(stockCard.ID), `{"name":"库存","type":"data","data_content":"A\nB\nC","expected_data_content":"A\nB","enabled":true}`, http.StatusOK},
		{http.MethodPut, "/api/v1/cards/" + itoa(stockCard.ID), `{"name":"库存","type":"text","text_content":"链接","enabled":true}`, http.StatusForbidden},
		{http.MethodPut, "/api/v1/cards/" + itoa(stockCard.ID), `{"name":"库存","type":"data","enabled":false}`, http.StatusOK},
		{http.MethodDelete, "/api/v1/cards/999999", "", http.StatusNotFound},
	}
	// item 是当前守卫样本。
	for _, item := range guarded {
		// recorder 是当前守卫响应。
		if recorder := bearer(item.method, item.path, "application/json", []byte(item.body)); recorder.Code != item.status {
			t.Fatalf("%s %s status=%d want=%d body=%s", item.method, item.path, recorder.Code, item.status, recorder.Body.String())
		}
	}
	// recorder 是不存在卡密组的更新响应。
	if recorder := bearer(http.MethodPut, "/api/v1/cards/999999", "application/json", []byte(`{"name":"x","type":"text","text_content":"x"}`)); recorder.Code != http.StatusNotFound {
		t.Fatalf("missing card update status=%d", recorder.Code)
	}

	// recorder 是文本卡密组更新响应。
	if recorder := bearer(http.MethodPut, "/api/v1/cards/"+itoa(card.ID), "application/json", []byte(`{"name":"资源A","type":"text","text_content":"新链接","enabled":true}`)); recorder.Code != http.StatusOK {
		t.Fatalf("update text card status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	// recorder 是模板读取、修改和删除的响应。
	if recorder := bearer(http.MethodGet, templatePath, "", nil); recorder.Code != http.StatusOK {
		t.Fatalf("get template status=%d", recorder.Code)
	}
	// recorder 是当前模板或卡密组操作的响应。
	if recorder := bearer(http.MethodPut, templatePath, "application/json", []byte(templateBody)); recorder.Code != http.StatusOK {
		t.Fatalf("update template status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	// recorder 是当前模板或卡密组操作的响应。
	// partial 列出缺少自动化配置项的模板请求体。
	for _, partial := range []string{
		strings.Replace(templateBody, `"automation":`, `"ignored":`, 1),
		strings.Replace(templateBody, `"review_gift":`, `"ignored":`, 1),
	} {
		// recorder 是缺少配置项的更新响应。
		if recorder := bearer(http.MethodPut, templatePath, "application/json", []byte(partial)); recorder.Code != http.StatusBadRequest {
			t.Fatalf("partial automation status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	}
	// recorder 是非法 JSON 的响应，仍按格式错误处理。
	if recorder := bearer(http.MethodPost, "/api/v1/library/product-templates", "application/json", []byte(`{`)); recorder.Code != http.StatusBadRequest {
		t.Fatalf("bad json status=%d", recorder.Code)
	}
	// recorder 是模板删除响应。
	if recorder := bearer(http.MethodDelete, templatePath, "", nil); recorder.Code != http.StatusOK {
		t.Fatalf("delete template status=%d", recorder.Code)
	}
	// recorder 是当前模板或卡密组操作的响应。
	if recorder := bearer(http.MethodDelete, "/api/v1/cards/"+itoa(card.ID), "", nil); recorder.Code != http.StatusOK {
		t.Fatalf("delete card status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
