package server

import (
	"io/fs"
	"net/http"
	"path"
)

// noListingFS 包装静态文件系统：没有 index.html 的目录按不存在处理，避免返回构建产物清单。
type noListingFS struct {
	// base 是实际提供前端文件的只读文件系统。
	base http.FileSystem
}

// Open 打开 name 对应的文件；name 是目录且缺少 index.html 时返回 fs.ErrNotExist，由 http.FileServer 转换为 404。
func (f noListingFS) Open(name string) (http.File, error) {
	// file、err 是底层文件及打开错误。
	file, err := f.base.Open(name)
	if err != nil {
		return nil, err
	}
	// info、statErr 用于判断是否为目录。
	info, statErr := file.Stat()
	if statErr != nil {
		_ = file.Close()
		return nil, statErr
	}
	if !info.IsDir() {
		return file, nil
	}
	// index、indexErr 探测目录首页；存在时保持原有目录首页行为。
	index, indexErr := f.base.Open(path.Join(name, "index.html"))
	if indexErr != nil {
		_ = file.Close()
		return nil, fs.ErrNotExist
	}
	_ = index.Close()
	return file, nil
}
