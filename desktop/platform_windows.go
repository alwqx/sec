package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// webView2ClientState 是 WebView2 运行时（稳定版通道）的注册位置，webview_go 内置加载器在同一位置查找。
const webView2ClientState = `SOFTWARE\Microsoft\EdgeUpdate\ClientState\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`

// idOK 是 MessageBox 点击「确定」的返回值，x/sys/windows 没有导出。
const idOK = 1

// ensureWebViewRuntime 在创建窗口前检查 DLL 搜索路径和 WebView2 运行时，不满足时弹窗说明并返回 false 让程序退出。
func ensureWebViewRuntime() bool {
	if !guardLoaderDLL() {
		return false
	}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		key, err := registry.OpenKey(root, webView2ClientState, registry.QUERY_VALUE|registry.WOW64_32KEY)
		if err != nil {
			continue
		}
		value, _, err := key.GetStringValue("EBWebView")
		key.Close()
		if err == nil && webView2Usable(value) {
			return true
		}
	}
	// 运行时缺失或过旧时 webview_go 只会打开空白窗口，不报错。
	answer := messageBox("SEC Desktop 需要 Microsoft Edge WebView2 运行时，当前系统没有安装或版本过旧。\n\n点击「确定」打开微软官方下载页面，安装 Evergreen 版本后重新启动 SEC Desktop。", windows.MB_OKCANCEL|windows.MB_ICONWARNING)
	if answer == idOK {
		verb, _ := windows.UTF16PtrFromString("open")
		target, _ := windows.UTF16PtrFromString(webView2DownloadURL)
		_ = windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
	}
	return false
}

// guardLoaderDLL 防止加载被放在旁边的 WebView2Loader.dll。
// webview_go 创建窗口时总会先 LoadLibraryW("WebView2Loader.dll")，找不到才用内置实现；
// 发布包只有 exe，不带这个 DLL，所以 exe 目录（常是「下载」目录）里出现的同名文件不可信。
// 当前目录也会被搜索，先把它移出 DLL 搜索路径。不收紧系统目录的搜索，避免影响 WebView2 运行时自身的 DLL 加载。
func guardLoaderDLL() bool {
	_ = windows.SetDllDirectory("")
	exe, err := os.Executable()
	if err != nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exe), "WebView2Loader.dll")); err != nil {
		return true
	}
	messageBox("sec-desktop.exe 所在目录有 WebView2Loader.dll。SEC Desktop 不需要这个文件，它可能被恶意替换，为安全起见不会启动。\n\n请把 sec-desktop.exe 移到单独的目录（如 %LOCALAPPDATA%\\Programs\\sec\\）后再运行。", windows.MB_OK|windows.MB_ICONERROR)
	return false
}

func messageBox(text string, style uint32) int32 {
	titlePtr, _ := windows.UTF16PtrFromString("SEC Desktop")
	textPtr, _ := windows.UTF16PtrFromString(text)
	answer, _ := windows.MessageBox(0, textPtr, titlePtr, style)
	return answer
}

// detachProcess 让自动更新后启动的新版本脱离当前进程组和控制台，当前应用退出时不受影响。
func detachProcess(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
}
