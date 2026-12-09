package items

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// TestCatalogExportCSV 覆盖商品导出的正文格式、公式防护、文件名日期、空列表、读取失败与未初始化分支。
func TestCatalogExportCSV(t *testing.T) {
	// ctx 是测试上下文。
	ctx := context.Background()
	// now 是固定的导出时间（UTC 16:30 即北京时间次日 00:30）。
	now := time.Date(2026, 12, 8, 16, 30, 0, 0, time.UTC)
	// service 是带两件商品的导出服务。
	service, _ := NewCatalogService(catalogRepositoryStub{items: []CatalogItem{
		{CookieID: "acc", ItemID: "i1", ItemTitle: "标题", ItemPrice: "9.90", ItemCategory: "c", ItemDescription: "多行\n描述", IsMultiSpec: true},
		{CookieID: "acc", ItemID: "i2", ItemTitle: "+SUM(1)", MultiQuantityDelivery: true},
	}})
	// export、err 是导出结果。
	export, err := service.ExportCSV(ctx, 1, " acc ", now)
	if err != nil {
		t.Fatal(err)
	}
	// body 是 CSV 正文。
	body := string(export.Body)
	if export.Filename != "商品列表-20261209.csv" || export.ContentType != "text/csv; charset=utf-8" ||
		!strings.HasPrefix(body, "\xEF\xBB\xBF账号,商品ID") || !strings.Contains(body, "acc,i1,标题,9.90,c,是,否,\"多行\n描述\"") ||
		!strings.Contains(body, "acc,i2,'+SUM(1),,,否,是,") {
		t.Fatalf("导出结果错误: %+v body=%q", export, body)
	}
	// emptyService 是没有商品的导出服务。
	emptyService, _ := NewCatalogService(catalogRepositoryStub{})
	// empty、emptyErr 是空列表导出结果；零值时间使用当前时间。
	empty, emptyErr := emptyService.ExportCSV(ctx, 1, "", time.Time{})
	if emptyErr != nil || strings.Count(string(empty.Body), "\n") != 1 || !strings.HasPrefix(empty.Filename, "商品列表-") {
		t.Fatalf("空列表应只有表头: %q err=%v", empty.Body, emptyErr)
	}
	// failing 是读取失败的导出服务。
	failing, _ := NewCatalogService(catalogRepositoryStub{err: errors.New("db down")})
	// _, failErr 是读取失败时的结果。
	if _, failErr := failing.ExportCSV(ctx, 1, "", now); failErr == nil {
		t.Fatal("读取失败应返回错误")
	}
	// _, nilErr 是未初始化服务的结果。
	if _, nilErr := (*CatalogService)(nil).ExportCSV(ctx, 1, "", now); nilErr == nil {
		t.Fatal("未初始化服务应返回错误")
	}
}
