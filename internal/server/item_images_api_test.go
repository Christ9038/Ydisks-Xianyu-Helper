package server

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"reflect"
	"testing"

	itemapp "xianyu-go/internal/application/items"
)

// itemImagesPortStub 记录 HTTP 层交给商品图片用例的身份和图片顺序。
type itemImagesPortStub struct {
	// userID、cookieID 与 itemID 标识实际获准提交的账号和商品。
	userID           int64
	cookieID, itemID string
	// files 仅保存合成图片的文件名，便于比较表单顺序。
	files []string
	// err 是测试注入的用例失败结果。
	err error
}

// ReplaceImages 收集经过传输层验证的调用参数。
func (port *itemImagesPortStub) ReplaceImages(_ context.Context, userID int64, cookieID, itemID string, images []itemapp.Image) error {
	port.userID, port.cookieID, port.itemID = userID, cookieID, itemID
	// image 是按顺序从表单解析出来的一张合成图片。
	for _, image := range images {
		port.files = append(port.files, image.Filename)
	}
	return port.err
}

// imageReplaceRequest 创建两张合成 PNG 的换图请求，可通过改变账号验证归属。
func imageReplaceRequest(t *testing.T, account string, names ...string) *http.Request {
	t.Helper()
	// body 与 form 保存请求体及产生正确 boundary 的 multipart 编码器。
	var body bytes.Buffer
	// form 与请求 Content-Type 复用同一个随机 boundary。
	form := multipart.NewWriter(&body)
	// name 是当前图片在表单中的名称。
	for _, name := range names {
		// headers 声明真实 PNG 媒体类型和当前安全的合成文件名。
		headers := textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="images"; filename="` + name + `"`},
			"Content-Type":        {"image/png"},
		}
		// part 与 createErr 对应要写入合成 PNG 的表单内容。
		part, createErr := form.CreatePart(headers)
		if createErr != nil {
			t.Fatal(createErr)
		}
		// writeErr 表示 PNG 数据无法写入内存表单。
		if writeErr := png.Encode(part, image.NewRGBA(image.Rect(0, 0, 1, 1))); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	// closeErr 表示尾部 boundary 无法写入请求体。
	if closeErr := form.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	// req 是送进真实路由树的换图请求。
	req := httptest.NewRequest(http.MethodPut, "/api/v1/items/"+account+"/item-1/images", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

// TestItemImagesHandlerContract 验证换图接口的归属、图片顺序及 OpenAPI 响应。
func TestItemImagesHandlerContract(t *testing.T) {
	// srv 与 cleanup 是基于隔离 SQLite 的真实服务和关闭方法。
	srv, _, cleanup := newTestServer(t)
	defer cleanup()
	// port 接收真正通过身份校验的请求。
	port := &itemImagesPortStub{}
	srv.applications.itemImages = port
	// handler 与 session 分别是真实路由树和该账号所有者的登录会话。
	handler := srv.Router()
	// session 是 acc1 所有者通过真实登录路由取得的测试会话。
	session := loginHelper(t, handler)
	// req 与 recorder 用于核对真实成功响应及输入转换。
	req := imageReplaceRequest(t, "acc1", "cover.png", "catalog.png")
	req.AddCookie(session)
	// recorder 捕获实际路由生成的状态码、响应头和 JSON。
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	assertOpenAPISuccessResponse(t, req, recorder)
	if port.userID <= 0 || port.cookieID != "acc1" || port.itemID != "item-1" ||
		!reflect.DeepEqual(port.files, []string{"cover.png", "catalog.png"}) {
		t.Fatalf("商品范围或图片顺序错误: %v", port.files)
	}
	port.files = nil
	// foreign 是尝试编辑无权访问账号的请求。
	foreign := imageReplaceRequest(t, "foreign-account", "cover.png")
	foreign.AddCookie(session)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, foreign)
	if recorder.Code != http.StatusNotFound || len(port.files) != 0 {
		t.Fatalf("跨账号请求应在调用端口前被拒绝: %d", recorder.Code)
	}
	// empty 是缺少必需图片的请求。
	empty := imageReplaceRequest(t, "acc1")
	empty.AddCookie(session)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, empty)
	if recorder.Code != http.StatusBadRequest || len(port.files) != 0 {
		t.Fatalf("空图片请求应在调用端口前被拒绝: %d", recorder.Code)
	}
}
