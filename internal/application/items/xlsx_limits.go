package items

import "fmt"

// XLSXMaxColumns 是导入表格允许的最大列数；业务表格只有几十列，上限远低于 Excel 的 16384 列，防止伪造列号放大内存。
const XLSXMaxColumns = 256

// XLSXMaxCells 是一张工作表按列展开后允许的单元格总数，限制解析时的峰值内存。
const XLSXMaxCells = 1_000_000

// XLSXMaxRows 是一张工作表允许的 XML 行数，在逐行展开前拒绝超大表格。
const XLSXMaxRows = 100_000

// XLSXColumnIndex 将单元格引用 reference（如 "C3"）转换为零基列号；引用缺省时使用 next（上一单元格的下一列）。
// 列字母超过 3 个或列号不小于 XLSXMaxColumns 时返回错误，避免 "ZZZZZZZ1" 这类引用触发巨量内存分配或整数溢出。
func XLSXColumnIndex(reference string, next int) (int, error) {
	// index 保存按 26 进制累加的一基列号；letters 保存已读取的列字母数。
	index, letters := 0, 0
	// char 表示单元格引用中的当前字符。
	for _, char := range reference {
		if char < 'A' || char > 'Z' {
			break
		}
		letters++
		if letters > 3 {
			return 0, fmt.Errorf("表格单元格引用 %q 的列号无效", truncateXLSXReference(reference))
		}
		index = index*26 + int(char-'A'+1)
	}
	if letters == 0 {
		index = next
	} else {
		index--
	}
	if index < 0 || index >= XLSXMaxColumns {
		return 0, fmt.Errorf("表格最多支持 %d 列，请删除多余的列后重试", XLSXMaxColumns)
	}
	return index, nil
}

// truncateXLSXReference 截断过长的单元格引用，只用于错误提示，避免把超长输入回显给调用方。
func truncateXLSXReference(reference string) string {
	if len(reference) > 16 {
		return reference[:16] + "..."
	}
	return reference
}

// ExpandXLSXRows 按列号把 rowCount 行单元格展开成文本行；cellsOf 返回第 row 行各单元格的引用和文本。
// 超过 XLSXMaxRows 行、XLSXMaxColumns 列或 XLSXMaxCells 个单元格时返回错误，保证恶意表格不能耗尽内存。
func ExpandXLSXRows(rowCount int, cellsOf func(row int) (refs []string, texts []string)) ([][]string, error) {
	if rowCount > XLSXMaxRows {
		return nil, fmt.Errorf("表格最多支持 %d 行，请拆分后重试", XLSXMaxRows)
	}
	// rows 保存展开后的文本行；total 保存已经分配的单元格总数。
	rows, total := make([][]string, 0, rowCount), 0
	for /* row 表示当前工作表行号。 */ row := 0; row < rowCount; row++ {
		// refs、texts 是当前行单元格的引用与文本，二者等长。
		refs, texts := cellsOf(row)
		// values 保存当前行按列展开的文本；next 是缺省引用时使用的下一列。
		values, next := []string{}, 0
		for /* cell 表示当前单元格下标。 */ cell := range refs {
			// index、err 保存当前单元格的零基列号及越界错误。
			index, err := XLSXColumnIndex(refs[cell], next)
			if err != nil {
				return nil, err
			}
			if /* grow 是为放下当前列需要补齐的单元格数。 */ grow := index + 1 - len(values); grow > 0 {
				total += grow
				if total > XLSXMaxCells {
					return nil, fmt.Errorf("表格单元格过多（最多 %d 个），请拆分后重试", XLSXMaxCells)
				}
				values = append(values, make([]string, grow)...)
			}
			values[index] = texts[cell]
			next = index + 1
		}
		rows = append(rows, values)
	}
	return rows, nil
}
