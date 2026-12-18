package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// ensureWebViewRuntime 在 Linux 上只检查图形会话：WebKitGTK 是编译期链接的系统库，缺失时程序根本无法启动；
// 没有 DISPLAY／WAYLAND_DISPLAY 时 GTK 初始化失败，webview 拿不到窗口，先给出明确提示再退出。
func ensureWebViewRuntime() bool {
	if hasGraphicalSession(os.Getenv) {
		return true
	}
	fmt.Fprintln(os.Stderr, "SEC Desktop 需要图形桌面会话（X11 或 Wayland），当前没有 DISPLAY 或 WAYLAND_DISPLAY。无图形环境请改用 sec web。")
	return false
}

// hasGraphicalSession 判断是否有可连接的 X11 或 Wayland 显示。
func hasGraphicalSession(getenv func(string) string) bool {
	return getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
}

// detachProcess 让子进程进入新会话，当前应用退出时不受影响。
func detachProcess(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
