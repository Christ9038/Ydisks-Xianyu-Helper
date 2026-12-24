package server

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	orderapp "xianyu-go/internal/application/orders"
)

// TestDecodeEscapedPath 验证被编码的账号标识按原值匹配，含编码斜杠的参数仍作为一段处理。
func TestDecodeEscapedPath(t *testing.T) {
	// router 是只挂载路径解码中间件的最小路由。
	router := chi.NewRouter()
	router.Use(decodeEscapedPath)
	router.Get("/cookies/{cid}/remark", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(chi.URLParam(r, "cid")))
	})
	// path、want 是请求路径与期望参数。
	for path, want := range map[string]string{"/cookies/acc%3A1/remark": "acc:1", "/cookies/plain/remark": "plain", "/cookies/a%2Fb/remark": "a%2Fb"} {
		// recorder 保存路由响应。
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK || recorder.Body.String() != want {
			t.Fatalf("path=%s code=%d body=%q", path, recorder.Code, recorder.Body.String())
		}
	}
}

// TestOrderRefreshRejectsChunkedBodyWithoutContentType 验证分块正文不会被当成“刷新全部”。
func TestOrderRefreshRejectsChunkedBodyWithoutContentType(t *testing.T) {
	// body、wantErr 是分块正文与是否应报错。
	for body, wantErr := range map[string]bool{`{"cookie_id":"a"}`: true, "": false} {
		// request 模拟没有长度声明的分块请求。
		request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		request.ContentLength = -1
		if _, err := parseOrderRefreshRequest(httptest.NewRecorder(), request); (err != nil) != wantErr { // err 是解析结果。
			t.Fatalf("body=%q err=%v", body, err)
		}
	}
}

// TestWriteOrderAccessError 验证数据库故障不会被报告为订单不存在。
func TestWriteOrderAccessError(t *testing.T) {
	// err、want 是应用错误与期望状态码。
	for err, want := range map[error]int{orderapp.ErrForbidden: 403, orderapp.ErrNotFound: 404, errors.New("db"): 500} {
		// recorder 保存错误响应。
		recorder := httptest.NewRecorder()
		writeOrderAccessError(recorder, httptest.NewRequest(http.MethodGet, "/", nil), err)
		if recorder.Code != want {
			t.Fatalf("err=%v code=%d want=%d", err, recorder.Code, want)
		}
	}
}

// TestParseMoneyCentsRejectsOverflow 验证超大价格被拒绝而不是溢出为错误金额。
func TestParseMoneyCentsRejectsOverflow(t *testing.T) {
	if cents, err := parseMoneyCents("92233720368547759"); err == nil { // cents、err 是解析结果。
		t.Fatalf("应拒绝溢出金额: %d", cents)
	}
	if cents, err := parseMoneyCents("¥12."); err != nil || cents != 1200 { // cents、err 是兼容写法的解析结果。
		t.Fatalf("cents=%d err=%v", cents, err)
	}
}

// buildReviewWorkbook 生成两个工作表的 xlsx：压缩包里先写入第二张表，用户看到的第一张表含带拼音注音的共享字符串。
func buildReviewWorkbook(t *testing.T) []byte {
	t.Helper()
	// buffer 保存压缩包内容。
	var buffer bytes.Buffer
	// writer 写入压缩包条目。
	writer := zip.NewWriter(&buffer)
	// part 是按写入顺序排列的条目名与内容。
	for _, part := range [][2]string{
		{"xl/worksheets/sheet1.xml", `<worksheet><sheetData><row><c r="A1" t="inlineStr"><is><t>说明</t></is></c></row><row><c r="A2" t="inlineStr"><is><t>错误</t></is></c></row></sheetData></worksheet>`},
		{"xl/worksheets/sheet2.xml", `<worksheet><sheetData><row><c r="A1" t="inlineStr"><is><t>order_id</t></is></c></row><row><c r="A2" t="s"><v>0</v></c></row></sheetData></worksheet>`},
		{"xl/workbook.xml", `<workbook xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="订单" r:id="rId2"/><sheet name="说明" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Target="worksheets/sheet2.xml"/></Relationships>`},
		{"xl/sharedStrings.xml", `<sst><si><t>订单一</t><rPh sb="0" eb="1"><t>dingdan</t></rPh></si></sst>`},
	} {
		// entry、err 是当前条目写入器。
		entry, err := writer.Create(part[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(part[1])); err != nil { // err 是条目写入错误。
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil { // err 是压缩包收尾错误。
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// TestImportUsesFirstVisibleSheetAndIgnoresPhonetics 验证订单与表格导入读取用户看到的第一张表，且不混入拼音注音。
func TestImportUsesFirstVisibleSheetAndIgnoresPhonetics(t *testing.T) {
	// workbook 是测试工作簿。
	workbook := buildReviewWorkbook(t)
	// orders、err 是订单导入结果。
	orders, err := parseXLSXOrders(workbook)
	if err != nil || len(orders) != 1 || orders[0]["order_id"] != "订单一" {
		t.Fatalf("orders=%v err=%v", orders, err)
	}
	// rows、rowsErr 是通用表格解析结果。
	rows, rowsErr := parseXLSXPublishSheet(workbook)
	if rowsErr != nil || len(rows) != 1 || rows[0]["order_id"] != "订单一" {
		t.Fatalf("rows=%v err=%v", rows, rowsErr)
	}
}

// TestImportReadsGBKFiles 验证 GBK 编码的 CSV 与图片包文件名可以正常识别。
func TestImportReadsGBKFiles(t *testing.T) {
	// orders、err 是 GBK 表头“订单号”的解析结果。
	orders, err := parseDelimitedOrders([]byte("\xb6\xa9\xb5\xa5\xba\xc5\nA1\n"), ',')
	if err != nil || len(orders) != 1 || orders[0]["order_id"] != "A1" {
		t.Fatalf("orders=%v err=%v", orders, err)
	}
	// buffer 保存文件名为 GBK 编码的图片包。
	var buffer bytes.Buffer
	// writer 写入压缩包条目。
	writer := zip.NewWriter(&buffer)
	// entry、entryErr 是图片条目写入器。
	entry, entryErr := writer.CreateHeader(&zip.FileHeader{Name: "\xb1\xea\xcc\xe2.png", NonUTF8: true})
	if entryErr != nil {
		t.Fatal(entryErr)
	}
	if _, err := entry.Write([]byte("\x89PNG\r\n\x1a\n")); err != nil { // err 是图片写入错误。
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil { // err 是压缩包收尾错误。
		t.Fatal(err)
	}
	// dest 是解压目录。
	dest := t.TempDir()
	if err := extractPublishImagesZip(buffer.Bytes(), dest); err != nil { // err 是解压错误。
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "标题.png")); err != nil { // err 表示图片名没有正确还原。
		t.Fatal(err)
	}
}

// TestMultipartTempFilesRemovedAfterRequest 验证请求结束后上传临时文件被删除。
func TestMultipartTempFilesRemovedAfterRequest(t *testing.T) {
	// dir 替换系统临时目录，便于观察落盘文件。
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	// ctx、finish 模拟服务器在处理函数返回后取消的请求上下文。
	ctx, finish := context.WithCancel(context.Background())
	defer finish()
	// body 是一个超过内存阈值的上传文件。
	body := "--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a\"\r\n\r\n" + strings.Repeat("x", 11<<20) + "\r\n--b--\r\n"
	// request 是上传请求。
	request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(ctx)
	request.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	if !parseMultipartRequest(httptest.NewRecorder(), request, 20<<20, 1, "过大") {
		t.Fatal("解析失败")
	}
	// files 返回当前临时文件数量。
	files := func() int {
		// matches 是临时目录内容；模式固定，不会出错。
		matches, _ := filepath.Glob(filepath.Join(dir, "*"))
		return len(matches)
	}
	if files() == 0 {
		t.Fatal("测试前提不成立：文件没有落盘")
	}
	finish()
	// deadline 是等待异步清理的截止时间。
	deadline := time.Now().Add(5 * time.Second)
	for files() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("临时文件没有清理")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRepeatedStopWaitsForInFlightRequest 验证重复停止会等在途请求完成，而不是在监听关闭后立刻返回。
func TestRepeatedStopWaitsForInFlightRequest(t *testing.T) {
	// srv 是已进入停止流程、但首次停止尚未完成的服务。
	srv := &Server{started: true, stopped: true, httpDone: make(chan struct{}), stopDone: make(chan struct{})}
	close(srv.httpDone)
	// ctx、cancel 限制第一次等待。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := srv.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) { // err 应表示仍在等待在途请求。
		t.Fatalf("不应提前返回: %v", err)
	}
	close(srv.stopDone)
	if err := srv.Stop(context.Background()); err != nil { // err 应为空。
		t.Fatal(err)
	}
}
