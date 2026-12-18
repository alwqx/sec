// Package main 是 sec 桌面版（Desktop）的入口。
//
// 窗口用系统 WebView（macOS WKWebView / Windows WebView2 / Linux WebKitGTK）加载 desktop/app
// 提供的本地 HTTP 服务；接口和前端都在 desktop/app 与 desktop/ui，和 sec web 共用。main.go 带
// //go:build windows || darwin || (linux && webkitgtk) 构建标签：Linux 需要 GTK3／WebKitGTK
// 开发包，所以只在显式带 webkitgtk 标签时编译窗口（见 build-linux.sh），其余情况由 main_other.go 提示。
package main
