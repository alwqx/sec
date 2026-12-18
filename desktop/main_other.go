//go:build !windows && !darwin && !(linux && webkitgtk)

package main

import (
	"fmt"
	"os"
)

// 窗口依赖 webview（cgo）。Linux 需要安装 GTK3／WebKitGTK 开发包并带 webkitgtk 构建标签编译（见 desktop/build-linux.sh）；
// 不带标签时保留这个入口，让 HTTP 接口和测试在没有 GTK 的 Linux CI 上也能编译运行。
func main() {
	fmt.Fprintln(os.Stderr, "sec Desktop 窗口需要 macOS、Windows，或在 Linux 上用 bash desktop/build-linux.sh 编译（webkitgtk 构建标签）")
	os.Exit(1)
}
