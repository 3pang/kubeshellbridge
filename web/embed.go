// Package web 在编译时嵌入网页文件。
// 运行中的进程读取 web/static，不读取 web/src。
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:static
var files embed.FS

// Static 返回浏览器可访问的文件，根目录包含 index.html、app.js 和 app.css。
func Static() (fs.FS, error) {
	return fs.Sub(files, "static")
}
