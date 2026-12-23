package server

import (
	"archive/zip"
	"bytes"
	"testing"

	itemapp "xianyu-go/internal/application/items"
)

// TestServerParserHelpersCoverBoundaryInputs 验证导入解析器、XLSX 单元格取值、字节上限和容量计算边界。
func TestServerParserHelpersCoverBoundaryInputs(t *testing.T) {
	// headerCases 保存中英文订单导入表头及未知表头样例。
	headerCases := []struct {
		// raw 是用户上传文件中的原始表头。
		raw string
		// want 是归一化后的传输字段名。
		want string
	}{
		{raw: " 订单号 ", want: "order_id"},
		{raw: "item-title", want: "item_title"},
		{raw: "商品描述", want: "item_detail"},
		{raw: "未知字段", want: "未知字段"},
	}
	// headerCase 表示当前导入表头样例。
	for _, headerCase := range headerCases {
		// got 保存当前表头归一化结果。
		if got := normalizeImportHeader(headerCase.raw); got != headerCase.want {
			t.Errorf("表头=%q got=%q want=%q", headerCase.raw, got, headerCase.want)
		}
	}
	// normalizedHeaders 保存批量归一化结果，用于验证切片长度和字段顺序保持不变。
	normalizedHeaders := normalizeImportHeaders([]string{"订单号", "数量"})
	if len(normalizedHeaders) != 2 || normalizedHeaders[0] != "order_id" || normalizedHeaders[1] != "quantity" {
		t.Fatalf("批量表头归一化=%v", normalizedHeaders)
	}
	// cellCases 保存共享字符串、内联字符串、普通值和越界索引样例。
	cellCases := []struct {
		// cell 是待读取的 XLSX 单元格。
		cell xlsxCell
		// want 是单元格应解析出的文本值。
		want string
	}{
		{cell: xlsxCell{Type: "s", Value: "0"}, want: "shared"},
		{cell: xlsxCell{Type: "s", Value: "9"}, want: "9"},
		{cell: xlsxCell{Type: "inlineStr", InlineStr: " inline "}, want: "inline"},
		{cell: xlsxCell{Value: " 42 "}, want: "42"},
	}
	// cellCase 表示当前 XLSX 单元格解析样例。
	for _, cellCase := range cellCases {
		// got 保存当前单元格解析结果。
		if got := xlsxCellValue(cellCase.cell, []string{"shared"}); got != cellCase.want {
			t.Errorf("单元格=%+v got=%q want=%q", cellCase.cell, got, cellCase.want)
		}
	}
	// indexCases 保存 Excel 列引用的有效和无效样例。
	indexCases := []struct {
		// raw 是单元格引用文本。
		raw string
		// want 是零基列索引。
		want int
	}{
		{raw: "A1", want: 0},
		{raw: "C3", want: 2},
		{raw: "AA1", want: 26},
		{raw: "", want: 0},
	}
	// indexCase 表示当前 Excel 列引用样例。
	for _, indexCase := range indexCases {
		// got 保存当前单元格引用转换出的零基列索引。
		if got, err := itemapp.XLSXColumnIndex(indexCase.raw, 0); err != nil || got != indexCase.want {
			t.Errorf("列引用=%q got=%d want=%d", indexCase.raw, got, indexCase.want)
		}
	}
	// limitedData 保存未超过上限的原始请求体。
	limitedData, limited, limitedErr := readLimitedBytes(bytes.NewBufferString("abc"), 3)
	if limitedErr != nil || limited || string(limitedData) != "abc" {
		t.Fatalf("未超限读取 data=%q limited=%v err=%v", limitedData, limited, limitedErr)
	}
	// oversizedData 保存超过上限时的返回数据，函数应拒绝并标记超限。
	oversizedData, oversized, oversizedErr := readLimitedBytes(bytes.NewBufferString("abcd"), 3)
	if oversizedErr != nil || !oversized || oversizedData != nil {
		t.Fatalf("超限读取 data=%q limited=%v err=%v", oversizedData, oversized, oversizedErr)
	}
	if minInt(1, 2) != 1 || minInt(2, 1) != 1 || minInt(2, 2) != 2 {
		t.Fatal("minInt 边界结果错误")
	}
}

// hostileXLSX 用 t 构造只含一张工作表的 XLSX，工作表正文为 sheetXML，用于验证超大列号与单元格数量会被拒绝。
func hostileXLSX(t *testing.T, sheetXML string) []byte {
	t.Helper()
	// buffer 保存压缩包完整字节。
	var buffer bytes.Buffer
	// writer 负责创建测试压缩包条目。
	writer := zip.NewWriter(&buffer)
	// name、content 表示当前条目名称和内容。
	for name, content := range map[string]string{
		"xl/workbook.xml":            `<workbook><sheets><sheet name="Sheet1" id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/worksheets/sheet1.xml":   sheetXML,
	} {
		// file、createErr 保存当前条目写入器及创建错误。
		file, createErr := writer.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if /* writeErr 保存当前条目内容写入错误。 */ _, writeErr := file.Write([]byte(content)); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if /* closeErr 保存压缩包目录收尾错误。 */ closeErr := writer.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	return buffer.Bytes()
}

// TestServerXLSXParsersRejectHugeColumns 验证订单导入和卡密批量表格遇到伪造的超大列号时直接报错，而不是按列号分配内存。
func TestServerXLSXParsersRejectHugeColumns(t *testing.T) {
	// sheet 是约 1 KB 的恶意工作表：第二行引用一个约 84 亿列之外的单元格。
	sheet := `<worksheet><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>order_id</t></is></c></row>` +
		`<row r="2"><c r="ZZZZZZZ2" t="inlineStr"><is><t>x</t></is></c></row></sheetData></worksheet>`
	// raw 是恶意表格的压缩包字节。
	raw := hostileXLSX(t, sheet)
	if /* err 保存本次解析调用的错误。 */ _, err := parseXLSXOrders(raw); err == nil {
		t.Fatal("订单导入应拒绝超大列号")
	}
	if /* err 保存本次解析调用的错误。 */ _, err := parseXLSXPublishSheetWithLimit(raw, 0); err == nil {
		t.Fatal("卡密批量表格应拒绝超大列号")
	}
}
