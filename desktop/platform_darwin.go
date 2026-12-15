package main

import (
	"os/exec"
	"syscall"
)

// ensureWebViewRuntime 在 macOS 上总是返回 true：WKWebView 随系统提供。
func ensureWebViewRuntime() bool { return true }

// detachProcess 让自动更新后负责重启的子进程进入新会话，当前应用退出时不受影响。
func detachProcess(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
