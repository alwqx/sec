package main

import (
	"strconv"
	"strings"
)

// webView2MinBuild 是 webview_go 内置 WebView2 加载器要求的运行时最低版本号第三段（api_version）。
const webView2MinBuild = 1150

// webView2DownloadURL 是微软 WebView2 运行时的官方下载页面。
const webView2DownloadURL = "https://developer.microsoft.com/microsoft-edge/webview2/"

// webView2Usable 判断注册表 EBWebView 值指向的 WebView2 运行时能否被 webview_go 加载。
// 值形如 C:\Program Files (x86)\Microsoft\EdgeWebView\Application\131.0.2903.70。
// 规则与 webview_go 内置加载器一致：取最后一个反斜杠之后的部分作为版本号，第三段不小于 webView2MinBuild。
// 运行时缺失或过旧时，webview_go 只会打开一个空白窗口，不报错，所以启动前先检查。
func webView2Usable(ebwebview string) bool {
	pos := strings.LastIndex(ebwebview, `\`)
	if pos < 0 {
		return false
	}
	parts := strings.Split(ebwebview[pos+1:], ".")
	if len(parts) < 3 {
		return false
	}
	// 和 C++ 的 std::stol 一样只取开头的数字。
	digits := parts[2]
	for i, r := range digits {
		if r < '0' || r > '9' {
			digits = digits[:i]
			break
		}
	}
	build, err := strconv.Atoi(digits)
	return err == nil && build >= webView2MinBuild
}
