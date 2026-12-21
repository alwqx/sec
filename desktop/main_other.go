//go:build !windows && !darwin

package main

import (
	"fmt"
	"os"
)

// 本入口的窗口依赖 webview，只在 Windows 和 macOS 上编译；Linux 窗口版在独立模块 desktop/linux（Wails v3）。
// 其他平台保留这个入口，让 HTTP 接口和测试也能在 Linux CI 上编译运行。
func main() {
	fmt.Fprintln(os.Stderr, "sec Desktop 的 Linux 版在 desktop/linux 中构建，见 docs/desktop.md")
	os.Exit(1)
}
