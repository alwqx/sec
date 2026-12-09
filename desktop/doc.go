// Package main 是 sec 桌面版（Desktop）的入口。
//
// 窗口用系统 WebView（macOS WKWebView / Windows WebView2）加载 desktop/app 提供的本地 HTTP
// 服务；接口和前端都在 desktop/app 与 desktop/ui，和 sec web 共用。main.go 带
// //go:build windows || darwin 构建标签，其他平台由 main_other.go 提示不支持。
package main
