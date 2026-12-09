package items

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"strings"
	"time"
)

// CatalogExport 是商品列表导出文件。
type CatalogExport struct {
	// Filename 是建议的下载文件名，包含导出日期。
	Filename string
	// ContentType 固定为 UTF-8 CSV。
	ContentType string
	// Body 是带 UTF-8 BOM 的 CSV 内容，便于 Excel 正确识别中文。
	Body []byte
}

// catalogCSVHeader 是商品导出的中文列头；不导出商品原始详情 JSON。
var catalogCSVHeader = []string{"账号", "商品ID", "标题", "价格", "类目", "多规格", "多数量发货", "描述"}

// catalogExportZone 是导出文件名日期使用的固定 UTC+8 时区，避免容器默认 UTC 造成日期偏差。
var catalogExportZone = time.FixedZone("UTC+8", 8*3600)

// ExportCSV 导出 userID 可见的商品列表；cookieID 非空时只导出该账号（调用方须先校验账号归属），已软删除的商品不导出。
// now 决定文件名中的日期，为零值时使用当前时间。
func (service *CatalogService) ExportCSV(ctx context.Context, userID int64, cookieID string, now time.Time) (CatalogExport, error) {
	if service == nil || service.repository == nil {
		return CatalogExport{}, errors.New("商品读取服务未初始化")
	}
	// items、err 是用户范围内的商品列表。
	items, err := service.repository.ListForUser(ctx, userID, strings.TrimSpace(cookieID))
	if err != nil {
		return CatalogExport{}, err
	}
	// body、writeErr 是 CSV 内容及编码错误。
	body, writeErr := buildCatalogCSV(items)
	if writeErr != nil {
		return CatalogExport{}, writeErr
	}
	if now.IsZero() {
		now = time.Now()
	}
	return CatalogExport{Filename: "商品列表-" + now.In(catalogExportZone).Format("20060102") + ".csv", ContentType: "text/csv; charset=utf-8", Body: body}, nil
}

// buildCatalogCSV 生成带 UTF-8 BOM 的商品 CSV；所有文本单元格都做公式注入防护。
func buildCatalogCSV(items []CatalogItem) ([]byte, error) {
	// buffer 保存 BOM 与 CSV 正文。
	var buffer bytes.Buffer
	buffer.WriteString("\xEF\xBB\xBF")
	// writer 是 CSV 编码器，负责逗号、引号与换行转义。
	writer := csv.NewWriter(&buffer)
	// headerErr 是表头写入错误。
	if headerErr := writer.Write(catalogCSVHeader); headerErr != nil {
		return nil, headerErr
	}
	// item 是当前导出的商品。
	for _, item := range items {
		// rowErr 是当前行写入错误。
		if rowErr := writer.Write([]string{
			catalogCSVSafe(item.CookieID), catalogCSVSafe(item.ItemID), catalogCSVSafe(item.ItemTitle), catalogCSVSafe(item.ItemPrice),
			catalogCSVSafe(item.ItemCategory), yesNo(item.IsMultiSpec), yesNo(item.MultiQuantityDelivery), catalogCSVSafe(item.ItemDescription),
		}); rowErr != nil {
			return nil, rowErr
		}
	}
	writer.Flush()
	return buffer.Bytes(), writer.Error()
}

// yesNo 把布尔开关转换为导出中的“是/否”。
func yesNo(value bool) string {
	if value {
		return "是"
	}
	return "否"
}

// catalogCSVSafe 防止电子表格把以公式前缀开头的单元格当作公式执行：前缀 `'` 强制按文本显示。
func catalogCSVSafe(value string) string {
	if value != "" && strings.ContainsRune("=+-@\t\r", rune(value[0])) {
		return "'" + value
	}
	return value
}
