package textenc

import (
	"archive/zip"
	"testing"
)

// TestToUTF8 验证 GBK 内容会被转换，UTF-8 与无法识别的内容保持原样。
func TestToUTF8(t *testing.T) {
	// gbkTitle 是“标题”的 GBK 编码。
	gbkTitle := "\xb1\xea\xcc\xe2"
	// input、want 是输入字节与期望文本。
	for input, want := range map[string]string{gbkTitle: "标题", "标题,price": "标题,price", "": ""} {
		if got := string(ToUTF8([]byte(input))); got != want { // got 是转换结果。
			t.Fatalf("got=%q want=%q", got, want)
		}
	}
	if got := ZipEntryName(&zip.File{FileHeader: zip.FileHeader{Name: gbkTitle + ".jpg"}}); got != "标题.jpg" { // got 是条目文件名。
		t.Fatalf("got=%q", got)
	}
}
