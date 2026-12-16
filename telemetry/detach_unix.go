//go:build unix

package telemetry

import (
	"os/exec"
	"syscall"
)

// detachProcess 让后台上报子进程进入新会话，主命令退出或终端关闭时不受影响（与 desktop/platform_darwin.go 一致）。
func detachProcess(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
