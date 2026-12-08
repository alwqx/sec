package main

// ensureWebViewRuntime 在 macOS 上总是返回 true：WKWebView 随系统提供。
func ensureWebViewRuntime() bool { return true }
