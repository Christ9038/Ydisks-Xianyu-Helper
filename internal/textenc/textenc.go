// Package textenc 识别用户上传内容里的非 UTF-8 中文编码。Windows 版 Excel 默认导出 GBK 编码的 CSV，
// 资源管理器压缩出的 zip 文件名同样是 GBK；按 UTF-8 读取会得到乱码表头和对不上的图片名。
package textenc

import (
	"archive/zip"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// ToUTF8 返回 raw 的 UTF-8 内容：已经是合法 UTF-8 时原样返回，否则按 GB18030（兼容 GBK、GB2312）解码；解码失败返回原文。
func ToUTF8(raw []byte) []byte {
	if utf8.Valid(raw) {
		return raw
	}
	// decoded、err 是按 GB18030 解码的结果。
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	if err != nil {
		return raw
	}
	return decoded
}

// ZipEntryName 返回压缩包条目 file 的 UTF-8 文件名。
func ZipEntryName(file *zip.File) string {
	return string(ToUTF8([]byte(file.Name)))
}

// TrimLine 去除一行文本首尾的空白与 BOM（U+FEFF）。浏览器的 trim 会去掉 BOM 而 strings.TrimSpace 不会，
// 需要与页面展示内容逐字比较的场景必须使用本函数，否则同一条内容会被判为不同。
func TrimLine(line string) string {
	return strings.TrimFunc(line /* r 是首尾待判断的字符。 */, func(r rune) bool { return r == '\uFEFF' || unicode.IsSpace(r) })
}
