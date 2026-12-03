// Package webview 是 github.com/webview/webview_go 的仓库内副本，供 Desktop 创建原生窗口。
//
// 上游 webview_go 自 2024-08-31（6173450d4dd6）起不再更新，新版 Clang 会对其 C++ 头文件的
// operator"" _cls 等字面量算子报 -Wdeprecated-literal-operator（C++23 CWG 2521）。
// 这里保留上游的 Go 绑定和 C/C++ 源码与许可证，只做以下修改：
//
//   - webview.h：operator"" _cls、_sel、_str 改为紧邻引号的 operator""_cls 等；
//     macOS Cocoa 后端创建应用菜单和编辑菜单，恢复 WKWebView 里 Cmd+C/V/X/A 等编辑快捷键。
//   - webview.go、webview.cc、glue.c：加上 windows || darwin 构建标签，去掉 Linux/BSD 的 GTK 编译参数
//     和仅用于 go mod vendor 的空导入包。
//   - 上游 libs/webview/include/webview.h、libs/mswebview2/include/WebView2.h 移到包目录：头文件不在包目录时，
//     Go 构建缓存不随头文件内容失效，只改头文件不会重新编译。
//
// 来源版本：webview_go 6173450d4dd6，内含 webview/webview fb6b17d826041411e6346cd9a785a5ceba7987c4、
// Microsoft WebView2 SDK 1.0.1150.38 头文件。许可证见同目录 LICENSE（webview_go）、LICENSE-webview（webview.h）和 LICENSE-WebView2（WebView2.h）。
package webview
