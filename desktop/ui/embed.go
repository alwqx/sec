// Package ui 内嵌 Desktop 与 Web 共用的 React 前端构建产物。
package ui

import (
	"embed"
	"io/fs"
)

// dist 内嵌前端构建产物。正式构建前需在 desktop/ui 下执行 npm run build，
// 否则只会内嵌占位文件。
//
//go:embed dist
var dist embed.FS

// FS 返回剥离 dist 前缀后的前端文件系统。
func FS() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
